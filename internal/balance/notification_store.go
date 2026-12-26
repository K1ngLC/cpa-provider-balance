package balance

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"syscall"
	"time"
)

const (
	notificationStateVersion = 1
	maxNotificationStateSize = 1 << 20
)

type notificationRecord struct {
	QueryFingerprint string    `json:"queryFingerprint"`
	RuleFingerprint  string    `json:"ruleFingerprint"`
	Sent             int       `json:"sent"`
	LastSentAt       time.Time `json:"lastSentAt"`
}

type notificationStateFile struct {
	Version   int                           `json:"version"`
	Providers map[string]notificationRecord `json:"providers"`
}

// records 是当前低余额周期的唯一计数来源。读写失败时继续使用内存记录。
type notificationStore struct {
	root, name string
	records    map[string]notificationRecord
	dirty      bool
	lastError  string
}

func openNotificationStore(root, managementOrigin string) notificationStore {
	address, err := managementEndpoint(managementOrigin)
	if err != nil {
		address = "invalid:" + managementOrigin
	}
	store := notificationStore{root: root, name: "notification-state-" + id("scope", address) + ".json"}
	store.records, err = store.load()
	if err != nil {
		store.records = make(map[string]notificationRecord)
		store.lastError = "通知去重状态无法读取，当前仅使用内存计数，可能重复提醒"
		log.Printf("cpa-provider-balance 通知去重状态读取失败，%v", err)
	}
	return store
}

func notificationRuleFingerprint(n NotificationSettings) string {
	// 调整提醒上限只改变剩余次数。模板、邮箱和等值的金额写法不开始新周期。
	return id("notification-rule-v1", n.Method, ratio(n.Threshold).RatString())
}

func notificationQueryFingerprint(p Provider, cfg ProviderConfig, key string) string {
	// 与 equalQuery 一致。实际查询使用的凭证只参与摘要，不单独保存。
	cfg.Alias, cfg.IntervalMinutes = "", 0
	raw, err := json.Marshal(cfg)
	if err != nil {
		// 无法确认查询身份时，禁止用旧记录抑制提醒。
		return ""
	}
	return id("notification-query-v1", p.ID, p.BaseURL, string(raw), key)
}

func (store *notificationStore) forget(providerID string) {
	if _, ok := store.records[providerID]; ok {
		delete(store.records, providerID)
		store.dirty = true
	}
}

// 首次同步前 rows 为空，不能据此删除上次运行留下的记录。
func (s *Service) reconcileNotificationsLocked() {
	rule := notificationRuleFingerprint(s.config.Notifications)
	for providerID, record := range s.notices.records {
		cfg := s.config.Providers[providerID]
		entry := s.rows[providerID]
		if record.RuleFingerprint != rule || !cfg.Enabled || (entry == nil && s.syncedAt != nil) {
			s.notices.forget(providerID)
			continue
		}
		if entry != nil {
			key, err := selectKey(entry.provider, cfg)
			if err != nil || record.QueryFingerprint != notificationQueryFingerprint(entry.provider, cfg, key) {
				s.notices.forget(providerID)
			}
		}
	}
	s.notices.flush()
}

func (store *notificationStore) flush() {
	if !store.dirty {
		return
	}
	if err := store.save(store.records); err != nil {
		const message = "通知去重状态保存失败，重启后可能重复提醒"
		if store.lastError != message {
			log.Printf("cpa-provider-balance 通知去重状态保存失败，%v", err)
		}
		store.lastError = message
		return
	}
	store.dirty = false
	store.lastError = ""
}

func validateNotificationRecords(records map[string]notificationRecord) error {
	if records == nil || len(records) > MaxProviders {
		return errors.New("通知状态供应商列表无效")
	}
	for providerID, record := range records {
		if !refPattern.MatchString(providerID) || !refPattern.MatchString(record.QueryFingerprint) ||
			!refPattern.MatchString(record.RuleFingerprint) || record.Sent < 1 ||
			record.Sent > 20 || record.LastSentAt.IsZero() {
			return errors.New("通知状态文件包含无效记录")
		}
	}
	return nil
}

func (store *notificationStore) load() (map[string]notificationRecord, error) {
	dirFD, err := store.openDirectory(false)
	if errors.Is(err, os.ErrNotExist) {
		return make(map[string]notificationRecord), nil
	}
	if err != nil {
		return nil, fmt.Errorf("打开插件缓存目录失败: %w", err)
	}
	defer syscall.Close(dirFD)

	fileFD, err := syscall.Openat(dirFD, store.name,
		syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) {
		return make(map[string]notificationRecord), nil
	}
	if err != nil {
		return nil, fmt.Errorf("打开通知状态文件失败: %w", err)
	}
	// 只读恢复，避免修改已有文件或其硬链接的权限。写入时始终以 0600 新建。
	file := os.NewFile(uintptr(fileFD), store.name)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxNotificationStateSize {
		return nil, errors.New("通知状态文件类型或大小无效")
	}
	var data notificationStateFile
	decoder := json.NewDecoder(io.LimitReader(file, maxNotificationStateSize+1))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&data) != nil || decoder.Decode(new(any)) != io.EOF || data.Version != notificationStateVersion {
		return nil, errors.New("通知状态文件版本或格式无效")
	}
	if err := validateNotificationRecords(data.Providers); err != nil {
		return nil, err
	}
	return data.Providers, nil
}

func (store *notificationStore) save(records map[string]notificationRecord) error {
	if err := validateNotificationRecords(records); err != nil {
		return err
	}
	dirFD, err := store.openDirectory(len(records) > 0)
	if len(records) == 0 && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("打开插件缓存目录失败: %w", err)
	}
	defer syscall.Close(dirFD)
	if len(records) == 0 {
		if err := syscall.Unlinkat(dirFD, store.name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("删除空通知状态文件失败: %w", err)
		}
		return syscall.Fsync(dirFD)
	}
	data, err := json.Marshal(notificationStateFile{Version: notificationStateVersion, Providers: records})
	if err != nil {
		return err
	}
	if len(data) > maxNotificationStateSize {
		return errors.New("通知状态文件超过大小限制")
	}

	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return fmt.Errorf("生成通知状态临时文件名失败: %w", err)
	}
	temporary := "cpa-provider-balance-" + hex.EncodeToString(nonce[:]) + ".tmp"
	fileFD, err := syscall.Openat(dirFD, temporary,
		syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return fmt.Errorf("创建通知状态临时文件失败: %w", err)
	}
	file := os.NewFile(uintptr(fileFD), temporary)
	renamed := false
	defer func() {
		if !renamed {
			if err := syscall.Unlinkat(dirFD, temporary); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Print("cpa-provider-balance 通知状态临时文件清理失败")
			}
		}
	}()
	if written, writeErr := file.Write(data); writeErr != nil {
		err = writeErr
	} else if written != len(data) {
		err = io.ErrShortWrite
	} else {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return fmt.Errorf("写入通知状态失败: %w", errors.Join(err, closeErr))
	}
	if err := syscall.Renameat(dirFD, temporary, dirFD, store.name); err != nil {
		return fmt.Errorf("原子替换通知状态文件失败: %w", err)
	}
	renamed = true
	return syscall.Fsync(dirFD)
}

// 与旧缓存清理逻辑一致，逐级打开目录并拒绝符号链接。只在首次写入时建目录。
func (store *notificationStore) openDirectory(create bool) (int, error) {
	const flags = syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	fd, err := syscall.Open(store.root, flags, 0)
	if err != nil {
		return -1, err
	}
	for _, name := range []string{".cache", "cpa-provider-balance"} {
		next, openErr := syscall.Openat(fd, name, flags, 0)
		if create && errors.Is(openErr, os.ErrNotExist) {
			if err := syscall.Mkdirat(fd, name, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				syscall.Close(fd)
				return -1, err
			}
			next, openErr = syscall.Openat(fd, name, flags, 0)
		}
		syscall.Close(fd)
		if openErr != nil {
			return -1, openErr
		}
		fd = next
	}
	if create {
		if err := syscall.Fchmod(fd, 0700); err != nil {
			syscall.Close(fd)
			return -1, err
		}
	}
	return fd, nil
}
