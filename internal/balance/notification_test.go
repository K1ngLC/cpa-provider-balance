package balance

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type noticeTransport string

func (body noticeTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
}

func noticeFixture() (Provider, Settings) {
	p := Provider{
		ID: id("base", "https://balance.example.test"), Name: "测试供应商", BaseURL: "https://balance.example.test",
		Keys: []KeyOption{{Ref: id("test-key"), secret: "provider-test-marker"}},
	}
	cfg := Settings{
		Notifications: NotificationSettings{Method: "email", Threshold: "10", MaxPerEpisode: 1},
		Providers:     map[string]ProviderConfig{p.ID: {Enabled: true, Adapter: AdapterSub2API}},
		Email:         EmailSettings{Recipient: "receiver@example.test", Password: "mail-test-marker"},
	}
	return p, cfg
}

func noticeService(t *testing.T, root string, cfg Settings, sends *atomic.Int32) *Service {
	t.Helper()
	s := newService(cfg, root)
	t.Cleanup(s.Close)
	s.client.Transport = noticeTransport(`{"balance":5}`)
	s.sendMail = func(context.Context, EmailSettings, string, string) error {
		sends.Add(1)
		return nil
	}
	return s
}

// 等待查询和异步发信都结束后再断言，避免仅凭尚未调度的发信任务判断没有重复。
func waitForNotifications(t *testing.T, s *Service) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		idle := s.running == 0
		for _, entry := range s.rows {
			idle = idle && entry.job == nil && entry.notice.pending == nil
		}
		s.mu.Unlock()
		if idle {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("余额查询或通知任务未结束")
}

func syncNoticeProviders(t *testing.T, s *Service, rows ...Provider) {
	t.Helper()
	if err := s.ReplaceRows(rows); err != nil {
		t.Fatal(err)
	}
	waitForNotifications(t, s)
	for _, row := range s.Snapshot().Providers {
		if row.State.Status != "ok" {
			t.Fatalf("余额查询未成功，状态为 %q，错误为 %q", row.State.Status, row.State.Error)
		}
	}
}

func checkNoticeBalance(t *testing.T, s *Service, p Provider, amount Decimal) {
	t.Helper()
	s.mu.Lock()
	entry := s.rows[p.ID]
	key, err := selectKey(entry.provider, s.config.Providers[p.ID])
	if err == nil {
		s.checkNotificationLocked(entry, &Result{Wallets: []Wallet{{Currency: "USD", Total: amount}}}, key)
	}
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	waitForNotifications(t, s)
}

func persistedCount(t *testing.T, s *Service, providerID string) int {
	t.Helper()
	records, err := s.notices.load()
	if err != nil {
		t.Fatal(err)
	}
	return records[providerID].Sent
}

func TestNotificationRestartAndRecovery(t *testing.T) {
	root := t.TempDir()
	p, cfg := noticeFixture()
	var sends atomic.Int32
	first := noticeService(t, root, cfg, &sends)
	syncNoticeProviders(t, first, p)
	if sends.Load() != 1 || persistedCount(t, first, p.ID) != 1 {
		t.Fatal("首次低余额未立即记录成功发送次数")
	}
	first.Close()

	// 重启后先重载配置，首次同步前的空列表不能清除计数。
	second := noticeService(t, root, cfg, &sends)
	second.Reconfigure(cfg)
	syncNoticeProviders(t, second, p)
	syncNoticeProviders(t, second, p)
	checkNoticeBalance(t, second, p, "10")
	if sends.Load() != 1 {
		t.Fatal("服务重启、重复同步或余额等于阈值时重复通知")
	}
	checkNoticeBalance(t, second, p, "10.01")
	if persistedCount(t, second, p.ID) != 0 {
		t.Fatal("余额恢复后旧记录仍存在")
	}
	second.Close()

	third := noticeService(t, root, cfg, &sends)
	syncNoticeProviders(t, third, p)
	if sends.Load() != 2 || persistedCount(t, third, p.ID) != 1 {
		t.Fatal("新一轮低余额未重新计数")
	}
}

func TestNotificationLimitAndPresentationChanges(t *testing.T) {
	root := t.TempDir()
	p, cfg := noticeFixture()
	cfg.Notifications.MaxPerEpisode = 2
	var sends atomic.Int32
	first := noticeService(t, root, cfg, &sends)
	syncNoticeProviders(t, first, p)
	first.Close()

	cfg.Notifications.Body = "新的正文"
	cfg.Notifications.Subject = "新的主题"
	cfg.Notifications.Threshold = "10.00"
	cfg.Email.Username = "updated@example.test"
	query := cfg.Providers[p.ID]
	query.Alias, query.IntervalMinutes = "新名称", 45
	cfg.Providers[p.ID] = query
	second := noticeService(t, root, cfg, &sends)
	syncNoticeProviders(t, second, p)
	checkNoticeBalance(t, second, p, "1")
	if sends.Load() != 2 || persistedCount(t, second, p.ID) != 2 {
		t.Fatal("更改展示设置或重启后未沿用已发送次数")
	}
	cfg.Notifications.MaxPerEpisode = 1
	second.Reconfigure(cfg)
	checkNoticeBalance(t, second, p, "1")
	if sends.Load() != 2 {
		t.Fatal("降低通知上限导致重复通知")
	}
	cfg.Notifications.MaxPerEpisode = 3
	second.Reconfigure(cfg)
	checkNoticeBalance(t, second, p, "1")
	checkNoticeBalance(t, second, p, "1")
	if sends.Load() != 3 || persistedCount(t, second, p.ID) != 3 {
		t.Fatal("提高通知上限后未正确使用剩余次数")
	}
}

func TestNotificationRuleQueryAndProviderChanges(t *testing.T) {
	p, cfg := noticeFixture()
	var sends atomic.Int32
	s := noticeService(t, t.TempDir(), cfg, &sends)
	syncNoticeProviders(t, s, p)
	cfg.Notifications.Threshold = "8"
	s.Reconfigure(cfg)
	if persistedCount(t, s, p.ID) != 0 {
		t.Fatal("修改阈值后仍保留旧计数")
	}
	checkNoticeBalance(t, s, p, "4")
	cfg.Notifications.Method = "off"
	s.Reconfigure(cfg)
	if persistedCount(t, s, p.ID) != 0 {
		t.Fatal("关闭通知后仍保留旧计数")
	}
	cfg.Notifications.Method = "email"
	s.Reconfigure(cfg)
	checkNoticeBalance(t, s, p, "4")
	p.Keys = []KeyOption{{Ref: id("replacement"), secret: "replacement-marker"}}
	syncNoticeProviders(t, s, p)
	if sends.Load() != 4 || persistedCount(t, s, p.ID) != 1 {
		t.Fatal("更换凭证后未开始新周期")
	}
	cfg.Providers = map[string]ProviderConfig{p.ID: {Enabled: true, Adapter: AdapterSub2API, Endpoint: p.BaseURL + "/usage"}}
	s.Reconfigure(cfg)
	waitForNotifications(t, s)
	if sends.Load() != 5 {
		t.Fatal("修改查询地址后未重新通知")
	}
	if err := s.ReplaceRows(make([]Provider, MaxProviders+1)); err == nil || persistedCount(t, s, p.ID) != 1 {
		t.Fatal("失败的同步不应删除计数")
	}
	syncNoticeProviders(t, s)
	if persistedCount(t, s, p.ID) != 0 {
		t.Fatal("移除供应商后仍保留旧计数")
	}
}

func TestNotificationFailedDeliveryAndRetry(t *testing.T) {
	p, cfg := noticeFixture()
	var sends atomic.Int32
	s := noticeService(t, t.TempDir(), cfg, &sends)
	s.sendMail = func(context.Context, EmailSettings, string, string) error {
		if sends.Add(1) == 1 {
			return errors.New("模拟邮件发送失败")
		}
		return nil
	}
	syncNoticeProviders(t, s, p)
	if persistedCount(t, s, p.ID) != 0 || s.Snapshot().Providers[0].NotificationError == "" {
		t.Fatal("发信失败被误记为成功或未报告错误")
	}
	checkNoticeBalance(t, s, p, "5")
	if sends.Load() != 2 || persistedCount(t, s, p.ID) != 1 || s.Snapshot().Providers[0].NotificationError != "" {
		t.Fatal("发送失败后未正确重试")
	}
}

func TestNotificationStorageFailureAndRetry(t *testing.T) {
	root := t.TempDir()
	p, cfg := noticeFixture()
	var sends atomic.Int32
	s := noticeService(t, root, cfg, &sends)
	blocker := filepath.Join(root, ".cache")
	if err := os.WriteFile(blocker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	syncNoticeProviders(t, s, p)
	checkNoticeBalance(t, s, p, "5")
	if sends.Load() != 1 || s.AlertSettings().PersistenceError == "" || s.Snapshot().Providers[0].NotificationError != "" {
		t.Fatal("写入失败时应使用内存去重并单独报告存储错误")
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	syncNoticeProviders(t, s, p)
	if persistedCount(t, s, p.ID) != 1 || s.AlertSettings().PersistenceError != "" {
		t.Fatal("目录恢复后未补写计数或清除错误")
	}
}

func TestNotificationScopeAndPrivacy(t *testing.T) {
	root := t.TempDir()
	p, cfg := noticeFixture()
	var sends atomic.Int32
	s := noticeService(t, root, cfg, &sends)
	syncNoticeProviders(t, s, p)
	raw, err := os.ReadFile(filepath.Join(root, ".cache", "cpa-provider-balance", s.notices.name))
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{p.Keys[0].secret, p.BaseURL, p.Name, cfg.Email.Password, cfg.Email.Recipient} {
		if strings.Contains(string(raw), marker) {
			t.Fatal("状态文件包含明文凭证、邮箱或供应商信息")
		}
	}
	firstName := s.notices.name
	cfg.managementOrigin = "http://127.0.0.1:18317"
	s.Reconfigure(cfg)
	syncNoticeProviders(t, s, p)
	if sends.Load() != 2 || firstName == s.notices.name {
		t.Fatal("不同管理地址共用了去重记录")
	}
	cfg.managementOrigin = defaultManagementOrigin + "/"
	s.Reconfigure(cfg)
	syncNoticeProviders(t, s, p)
	if sends.Load() != 2 || firstName != s.notices.name {
		t.Fatal("切回原管理地址后未恢复对应计数")
	}
}

func TestNotificationPendingDuringShutdown(t *testing.T) {
	p, cfg := noticeFixture()
	var sends atomic.Int32
	s := noticeService(t, t.TempDir(), cfg, &sends)
	started := make(chan struct{})
	s.sendMail = func(ctx context.Context, _ EmailSettings, _, _ string) error {
		close(started)
		// 模拟 SMTP 已接收邮件，关停取消连接后才从退出流程返回。
		<-ctx.Done()
		return nil
	}
	if err := s.ReplaceRows([]Provider{p}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("未开始发送邮件")
	}
	if persistedCount(t, s, p.ID) != 0 {
		t.Fatal("发送中的任务不应持久化")
	}
	s.Close()
	if persistedCount(t, s, p.ID) != 1 {
		t.Fatal("服务关闭时丢失了已被接收的邮件计数")
	}
}

func TestNotificationConcurrentProviders(t *testing.T) {
	root := t.TempDir()
	p, cfg := noticeFixture()
	var rows []Provider
	for _, name := range []string{"甲", "乙", "丙", "丁"} {
		row := p
		row.ID, row.Name = id("group", name), name
		rows = append(rows, row)
		cfg.Providers[row.ID] = cfg.Providers[p.ID]
	}
	var sends atomic.Int32
	first := noticeService(t, root, cfg, &sends)
	syncNoticeProviders(t, first, rows...)
	checkNoticeBalance(t, first, rows[0], "20")
	first.Close()
	if sends.Load() != 4 {
		t.Fatal("未分别发送四家供应商的低余额提醒")
	}
	second := noticeService(t, root, cfg, &sends)
	syncNoticeProviders(t, second, rows...)
	if sends.Load() != 5 {
		t.Fatal("重启后仅已恢复过余额的供应商应再次触发通知")
	}
	records, err := second.notices.load()
	if err != nil || len(records) != len(rows) {
		t.Fatal("并发发送后丢失了供应商记录")
	}
}

func TestNotificationCorruptStateRecovery(t *testing.T) {
	root := t.TempDir()
	p, cfg := noticeFixture()
	store := openNotificationStore(root, cfg.managementOrigin)
	dir := filepath.Join(root, ".cache", "cpa-provider-balance")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, store.name), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	var sends atomic.Int32
	s := noticeService(t, root, cfg, &sends)
	if s.AlertSettings().PersistenceError == "" {
		t.Fatal("读取损坏状态未报告错误")
	}
	syncNoticeProviders(t, s, p)
	if sends.Load() != 1 || persistedCount(t, s, p.ID) != 1 || s.AlertSettings().PersistenceError != "" {
		t.Fatal("状态损坏时应允许发信，成功后重新保存有效状态")
	}
}

func TestNotificationCredentialRotation(t *testing.T) {
	p, cfg := noticeFixture()
	query := ProviderConfig{Enabled: true, Adapter: AdapterSub2API, KeyEnv: "CPA_BALANCE_KEY_TEST_ROTATION"}
	t.Setenv(query.KeyEnv, "first-test-marker")
	cfg.Providers[p.ID] = query
	var sends atomic.Int32
	s := noticeService(t, t.TempDir(), cfg, &sends)
	syncNoticeProviders(t, s, p)
	t.Setenv(query.KeyEnv, "second-test-marker")
	checkNoticeBalance(t, s, p, "4")
	if sends.Load() != 2 || persistedCount(t, s, p.ID) != 1 {
		t.Fatal("环境变量名称不变但值发生变化时应重新计数")
	}
	query = ProviderConfig{Enabled: true, Adapter: AdapterNewAPI, NewAPIUserID: "123", NewAPIToken: "newapi-test-marker"}
	before := notificationQueryFingerprint(p, query, query.NewAPIToken)
	query.NewAPIToken = "rotated-test-marker"
	if before == notificationQueryFingerprint(p, query, query.NewAPIToken) {
		t.Fatal("NewAPI 令牌变更未改变查询指纹")
	}
}
