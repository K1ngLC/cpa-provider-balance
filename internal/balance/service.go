package balance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const manualCooldown = 5 * time.Second

type ProviderView struct {
	Provider
	Config                ProviderConfig `json:"config"`
	NewAPITokenConfigured bool           `json:"newApiTokenConfigured,omitempty"`
	State                 State          `json:"state"`
	NotificationError     string         `json:"notificationError,omitempty"`
}

type Snapshot struct {
	Providers []ProviderView `json:"providers"`
	General   General        `json:"general"`
	SyncedAt  *time.Time     `json:"syncedAt,omitempty"`
}

type providerEntry struct {
	provider Provider
	state    State
	job      *job
	manualAt time.Time
	notice   notificationState
}

type job struct {
	provider Provider
	config   ProviderConfig
	ctx      context.Context
	cancel   context.CancelFunc
	running  bool
}

type providerSync struct {
	cancel context.CancelFunc
}

type Service struct {
	mu          sync.Mutex
	rows        map[string]*providerEntry
	config      Settings
	syncedAt    *time.Time
	stop        context.CancelFunc
	ctx         context.Context
	wg          sync.WaitGroup
	client      *http.Client
	syncing     *providerSync
	syncAt      time.Time
	running     int
	closed      bool
	mailSlots   chan struct{}
	mailTesting bool
	mailTestAt  time.Time
	sendMail    func(context.Context, EmailSettings, string, string) error
	notices     notificationStore
}

func NewService(config Settings) *Service {
	return newService(config, ".")
}

func newService(config Settings, storageRoot string) *Service {
	config.General = defaults(config.General)
	config.Notifications = defaultNotifications(config.Notifications)
	config.Email = defaultEmail(config.Email)
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		rows: make(map[string]*providerEntry), config: config,
		ctx: ctx, stop: cancel, client: buildClient(20 * time.Second),
		mailSlots: make(chan struct{}, 3), sendMail: sendSMTP,
		notices: openNotificationStore(storageRoot, config.managementOrigin),
	}
	s.reconcileNotificationsLocked()
	s.wg.Add(1)
	go s.run()
	return s
}

func (s *Service) run() {
	defer s.wg.Done()
	ticker := time.NewTicker(15 * time.Second)
	cleanup := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	defer cleanup.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.refreshDue()
		case now := <-cleanup.C:
			s.Prune(now.UTC())
			if err := pruneCacheFiles(".", now.UTC()); err != nil {
				log.Print("cpa-provider-balance 旧缓存清理未完成，请检查插件缓存目录权限")
			}
		}
	}
}

func (s *Service) Reconfigure(config Settings) {
	config.General = defaults(config.General)
	config.Notifications = defaultNotifications(config.Notifications)
	config.Email = defaultEmail(config.Email)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	oldAddress, _ := managementEndpoint(s.config.managementOrigin)
	newAddress, _ := managementEndpoint(config.managementOrigin)
	if oldAddress != newAddress || mergeSameBaseURL(s.config.General) != mergeSameBaseURL(config.General) {
		if oldAddress != newAddress {
			s.notices.flush()
			s.notices = openNotificationStore(s.notices.root, config.managementOrigin)
		}
		if s.syncing != nil {
			s.syncing.cancel()
			s.syncing = nil
		}
		for _, entry := range s.rows {
			clearJob(entry)
		}
		clear(s.rows)
		s.syncedAt = nil
		s.syncAt = time.Time{}
	}
	now := time.Now().UTC()
	for id, entry := range s.rows {
		prev, next := s.config.Providers[id], config.Providers[id]
		if s.config.Notifications != config.Notifications || s.config.Email != config.Email {
			entry.notice.stop()
		}
		if !equalQuery(prev, next) {
			clearJob(entry)
			entry.state = State{}
			entry.manualAt = time.Time{}
		} else if config.General.IntervalMinutes != s.config.General.IntervalMinutes ||
			prev.IntervalMinutes != next.IntervalMinutes {
			if entry.state.CheckedAt != nil {
				entry.state.NextAt = nextRefresh(*entry.state.CheckedAt, next, config.General)
				if entry.state.NextAt.Before(now) {
					s.queueLocked(entry, next)
				}
			}
		}
	}
	s.config = config
	s.reconcileNotificationsLocked()
	s.scheduleDueLocked(now)
	s.startLocked()
}

func equalQuery(a, b ProviderConfig) bool {
	a.Alias, b.Alias = "", ""
	a.IntervalMinutes, b.IntervalMinutes = 0, 0
	return reflect.DeepEqual(a, b)
}

func clearJob(entry *providerEntry) {
	entry.notice.stop()
	if entry.job != nil {
		entry.job.cancel()
		entry.job = nil
	}
}

func (s *Service) ReplaceRows(rows []Provider) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.replaceRowsLocked(rows)
}

func (s *Service) replaceRowsLocked(rows []Provider) error {
	if s.closed {
		return ErrClosed
	}
	if len(rows) > MaxProviders {
		return errors.New("CPA API Key 分组超过数量限制")
	}
	now := time.Now().UTC()
	next := make(map[string]*providerEntry, len(rows))
	for _, row := range rows {
		entry := s.rows[row.ID]
		if entry == nil {
			entry = &providerEntry{}
		} else {
			cfg := s.config.Providers[row.ID]
			oldKey, oldErr := selectKey(entry.provider, cfg)
			newKey, newErr := selectKey(row, cfg)
			if oldKey != newKey || (oldErr != nil) != (newErr != nil) {
				clearJob(entry)
				entry.state = State{}
			}
		}
		entry.provider = row
		next[row.ID] = entry
	}
	for id, entry := range s.rows {
		if next[id] == nil {
			clearJob(entry)
		}
	}
	s.rows, s.syncedAt = next, &now
	s.reconcileNotificationsLocked()
	s.scheduleDueLocked(now)
	s.startLocked()
	return nil
}

func (s *Service) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Snapshot{General: defaults(s.config.General), SyncedAt: s.syncedAt, Providers: make([]ProviderView, 0, len(s.rows))}
	now := time.Now().UTC()
	for id, entry := range s.rows {
		cfg := s.config.Providers[id]
		state := entry.state
		discardExpired(&state, now)
		switch {
		case entry.job != nil && entry.job.running:
			state.Status = "refreshing"
		case entry.job != nil:
			state.Status = "queued"
		case !cfg.Enabled:
			state.Status = "unconfigured"
			if cfg.Adapter != "" {
				state.Status = "disabled"
			}
		case state.Status == "":
			state.Status = "pending"
		}
		p := entry.provider
		p.Keys = slices.Clone(p.Keys)
		p.Groups = slices.Clone(p.Groups)
		for i := range p.Keys {
			p.Keys[i].secret = ""
		}
		tokenConfigured := cfg.Adapter == AdapterNewAPI && cfg.NewAPIToken != ""
		cfg.NewAPIToken = ""
		out.Providers = append(out.Providers, ProviderView{
			Provider: p, Config: cfg, State: state, NotificationError: entry.notice.lastError,
			NewAPITokenConfigured: tokenConfigured,
		})
	}
	slices.SortFunc(out.Providers, func(a, b ProviderView) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		if c := strings.Compare(a.BaseURL, b.BaseURL); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func sameNewAPIEndpoint(provider Provider, old, next ProviderConfig) bool {
	oldSite, oldErr := endpointFor(provider, old)
	nextSite, nextErr := endpointFor(provider, next)
	return oldErr == nil && nextErr == nil && oldSite.String() == nextSite.String()
}

// 省略令牌仅允许复用同一供应商、站点和用户的配置。显式空串表示清除。
func (s *Service) resolveProviderLocked(provider Provider, input ProviderInput) (ProviderConfig, error) {
	cfg := input.ProviderConfig
	switch {
	case cfg.Adapter != AdapterNewAPI:
		if input.NewAPIToken != nil {
			return ProviderConfig{}, errors.New("只有 NewAPI 可以设置安全令牌")
		}
		cfg.NewAPIToken = ""
	case input.NewAPIToken != nil:
		cfg.NewAPIToken = *input.NewAPIToken
	default:
		saved := s.config.Providers[provider.ID]
		if saved.Adapter != AdapterNewAPI || saved.NewAPIToken == "" {
			return ProviderConfig{}, errors.New("请填写 NewAPI 安全令牌")
		}
		if saved.NewAPIUserID != cfg.NewAPIUserID || !sameNewAPIEndpoint(provider, saved, cfg) {
			return ProviderConfig{}, errors.New("更换 NewAPI 用户 ID 或站点地址后，请重新填写安全令牌")
		}
		cfg.NewAPIToken = saved.NewAPIToken
	}
	return cfg, ValidateProvider(provider, cfg)
}

func (s *Service) Validate(id string, input ProviderInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	entry := s.rows[id]
	if entry == nil {
		return ErrMissingProvider
	}
	_, err := s.resolveProviderLocked(entry.provider, input)
	return err
}

func (s *Service) Test(ctx context.Context, id string, input ProviderInput) (*Result, error) {
	s.mu.Lock()
	entry := s.rows[id]
	switch {
	case s.closed:
		s.mu.Unlock()
		return nil, ErrClosed
	case entry == nil:
		s.mu.Unlock()
		return nil, ErrMissingProvider
	case entry.job != nil || s.running >= s.config.General.Concurrency:
		s.mu.Unlock()
		return nil, ErrBusy
	case time.Since(entry.manualAt) < manualCooldown:
		s.mu.Unlock()
		return nil, ErrCooldown
	}
	input.Enabled = true
	provider := entry.provider
	cfg, err := s.resolveProviderLocked(provider, input)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	timeout := time.Duration(s.config.General.TimeoutSeconds) * time.Second
	entry.manualAt = time.Now()
	s.running++
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	defer s.finishSlot()
	key, err := selectKey(provider, cfg)
	if err != nil {
		return nil, err
	}
	queryCtx, cancel := context.WithTimeout(s.ctx, timeout)
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	defer cancel()
	return Query(queryCtx, s.client, provider, cfg, key)
}

func (s *Service) RefreshOne(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	entry := s.rows[id]
	if entry == nil {
		return ErrMissingProvider
	}
	cfg := s.config.Providers[id]
	if !cfg.Enabled {
		return ErrNotConfigured
	}
	if entry.job != nil {
		return ErrBusy
	}
	if time.Since(entry.manualAt) < manualCooldown {
		return ErrCooldown
	}
	entry.manualAt = time.Now()
	s.queueLocked(entry, cfg)
	s.startLocked()
	return nil
}

func (s *Service) RefreshAll() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, ErrClosed
	}
	now := time.Now()
	count := 0
	for id, entry := range s.rows {
		cfg := s.config.Providers[id]
		if cfg.Enabled && entry.job == nil && now.Sub(entry.manualAt) >= manualCooldown {
			entry.manualAt = now
			s.queueLocked(entry, cfg)
			count++
		}
	}
	s.startLocked()
	return count, nil
}

func (s *Service) refreshDue() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scheduleDueLocked(time.Now().UTC())
	s.startLocked()
}

func (s *Service) scheduleDueLocked(now time.Time) {
	if s.closed {
		return
	}
	for id, entry := range s.rows {
		cfg := s.config.Providers[id]
		if cfg.Enabled && entry.job == nil && (entry.state.NextAt == nil || !entry.state.NextAt.After(now)) {
			s.queueLocked(entry, cfg)
		}
	}
}

func (s *Service) queueLocked(entry *providerEntry, config ProviderConfig) {
	if s.closed || entry.job != nil || !config.Enabled {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	entry.job = &job{provider: entry.provider, config: config, ctx: ctx, cancel: cancel}
}

func (s *Service) startLocked() {
	if s.closed || s.running >= s.config.General.Concurrency {
		return
	}
	for _, entry := range s.rows {
		j := entry.job
		if j == nil || j.running {
			continue
		}
		j.running = true
		s.running++
		s.wg.Add(1)
		go s.query(j, time.Duration(s.config.General.TimeoutSeconds)*time.Second)
		if s.running >= s.config.General.Concurrency {
			return
		}
	}
}

func (s *Service) query(j *job, timeout time.Duration) {
	defer s.wg.Done()
	defer s.finishSlot()
	defer j.cancel()
	ctx, cancel := context.WithTimeout(j.ctx, timeout)
	defer cancel()
	key, queryErr := selectKey(j.provider, j.config)
	var result *Result
	if queryErr == nil {
		result, queryErr = Query(ctx, s.client, j.provider, j.config, key)
	}

	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.rows[j.provider.ID]
	// 只接收当前版本的任务结果，避免卸载、改配置或换 Key 后展示旧余额。
	if s.closed || entry == nil || entry.job != j {
		return
	}
	entry.job = nil
	entry.state.CheckedAt = &now
	entry.state.NextAt = nextRefresh(now, s.config.Providers[j.provider.ID], s.config.General)
	discardExpired(&entry.state, now)
	if queryErr != nil {
		entry.state.Status, entry.state.Error = "error", queryErr.Error()
	} else {
		entry.state.Status, entry.state.Error = "ok", ""
		entry.state.Result, entry.state.UpdatedAt = result, &now
		s.checkNotificationLocked(entry, result, key)
	}
}

func (s *Service) finishSlot() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running--
	s.startLocked()
}

func nextRefresh(now time.Time, cfg ProviderConfig, general General) *time.Time {
	interval := cfg.IntervalMinutes
	if interval == 0 {
		interval = general.IntervalMinutes
	}
	next := now.Add(time.Duration(interval) * time.Minute)
	return &next
}

func (s *Service) Sync(ctx context.Context, credential string) error {
	if credential == "" || len(credential) > 4096 || strings.ContainsAny(credential, "\x00\r\n") {
		return errors.New("此请求没有可用于同步的 CPA 管理密钥")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if s.syncing != nil {
		s.mu.Unlock()
		return ErrBusy
	}
	address, err := managementEndpoint(s.config.managementOrigin)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if time.Since(s.syncAt) < manualCooldown {
		s.mu.Unlock()
		return ErrCooldown
	}
	merge := mergeSameBaseURL(s.config.General)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	stop := context.AfterFunc(s.ctx, cancel)
	current := &providerSync{cancel: cancel}
	s.syncing = current
	s.syncAt = time.Now()
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	defer stop()
	defer cancel()
	rows, err := s.fetchProviders(ctx, address, credential, merge)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	// 地址或合并方式变更前发出的请求不能覆盖新的供应商列表。
	if s.syncing != current {
		if merge != mergeSameBaseURL(s.config.General) {
			return errors.New("供应商合并方式已变更，请重新同步供应商列表")
		}
		return errors.New("管理 API 地址已变更，请重新同步供应商列表")
	}
	s.syncing = nil
	if err != nil {
		return err
	}
	return s.replaceRowsLocked(rows)
}

func (s *Service) fetchProviders(ctx context.Context, address, credential string, merge bool) ([]Provider, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errors.New("无法创建配置读取请求")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Management-Key", credential)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接管理 API。请核对插件配置中的 management-origin 和服务监听端口")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		var payload struct{ Error string }
		if json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&payload) == nil && payload.Error == "not_found" {
			// CPA 的配置树可能因没有静态 Key 而省略 api-keys 节点。
			return nil, nil
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("读取 API Key 配置失败，管理 API 返回 HTTP %d", resp.StatusCode)
	}
	return parseProviders(resp.Body, merge)
}

func managementEndpoint(raw string) (string, error) {
	if raw == "" {
		raw = defaultManagementOrigin
	}
	u, err := parseURL(raw)
	if err != nil || u.RawQuery != "" || u.ForceQuery || u.RawPath != "" ||
		(u.Path != "" && u.Path != "/") {
		return "", errors.New("management-origin 必须是 HTTP(S) 基地址，不能包含路径、查询参数或凭证")
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return "", errors.New("management-origin 必须使用回环 IP，例如 127.0.0.1 或 [::1]")
	}
	if port := u.Port(); port != "" {
		value, err := strconv.ParseUint(port, 10, 16)
		if err != nil || value == 0 {
			return "", errors.New("management-origin 的端口必须在 1 至 65535 之间")
		}
		u.Host = net.JoinHostPort(u.Hostname(), strconv.FormatUint(value, 10))
	} else if strings.HasSuffix(u.Host, ":") {
		return "", errors.New("management-origin 的端口不能为空")
	}
	return origin(u) + "/v8/management/config/api-keys", nil
}

func (s *Service) Close() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		// 取消所有子任务，但保留发送中的任务标识，让已被 SMTP 接受的邮件完成计数。
		s.stop()
		s.rows = nil
		s.config = Settings{}
		s.syncedAt = nil
	}
	s.mu.Unlock()
	s.wg.Wait()
	s.mu.Lock()
	s.notices.flush()
	s.mu.Unlock()
	s.client.CloseIdleConnections()
}
