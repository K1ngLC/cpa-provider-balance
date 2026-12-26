package balance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testNotificationRecord() notificationRecord {
	return notificationRecord{
		QueryFingerprint: strings.Repeat("a", 32),
		RuleFingerprint:  strings.Repeat("b", 32),
		Sent:             1,
		LastSentAt:       time.Date(2026, time.December, 26, 12, 0, 0, 0, time.UTC),
	}
}

func TestNotificationStoreAtomicReplacementAndPermissions(t *testing.T) {
	root := t.TempDir()
	store := openNotificationStore(root, "")
	dir := filepath.Join(root, ".cache", "cpa-provider-balance")
	path := filepath.Join(dir, store.name)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("首次读取不应创建缓存目录")
	}
	providerID := id("test")
	want := map[string]notificationRecord{providerID: testNotificationRecord()}
	if err := store.save(want); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]os.FileMode{dir: 0700, path: 0600} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("%s 权限应为 %04o，检查错误为 %v", name, mode, err)
		}
	}
	// 保持旧文件打开，确保同一次更新使用新文件替换，不会原地截断。
	old, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	previous, err := old.Stat()
	if err != nil {
		t.Fatal(err)
	}
	updated := want[providerID]
	updated.Sent++
	want[providerID] = updated
	if err := store.save(want); err != nil {
		t.Fatal(err)
	}
	current, err := os.Stat(path)
	if err != nil || os.SameFile(previous, current) {
		t.Fatal("更新状态未使用原子替换")
	}
	got, err := store.load()
	if err != nil || got[providerID] != updated {
		t.Fatalf("无法恢复替换后的计数，错误为 %v", err)
	}
	if err := store.save(map[string]notificationRecord{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("所有供应商恢复后应删除空状态文件")
	}
}

func TestNotificationStoreFailedRenameCleansTemporaryFile(t *testing.T) {
	store := openNotificationStore(t.TempDir(), "")
	dir := filepath.Join(store.root, ".cache", "cpa-provider-balance")
	if err := os.MkdirAll(filepath.Join(dir, store.name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := store.save(map[string]notificationRecord{id("test"): testNotificationRecord()}); err == nil {
		t.Fatal("目标是目录时原子替换应失败")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != store.name || !files[0].IsDir() {
		t.Fatal("替换失败后遗留了临时文件或破坏了原目录")
	}
}

func TestNotificationStoreRejectsCorruptState(t *testing.T) {
	store := openNotificationStore(t.TempDir(), "")
	dir := filepath.Join(store.root, ".cache", "cpa-provider-balance")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{
		`{"version":1,`, `{"version":1,"providers":null}`, `{"version":2,"providers":{}}`,
		`{"version":1,"providers":{"bad":{}}}`, `{"version":1,"providers":{}}{}`,
		strings.Repeat(" ", maxNotificationStateSize+1),
	} {
		if err := os.WriteFile(filepath.Join(dir, store.name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := store.load(); err == nil {
			t.Fatal("未拒绝损坏、超限或版本不兼容的通知状态")
		}
	}
}

func TestNotificationStoreDoesNotFollowCacheSymlink(t *testing.T) {
	root, target := t.TempDir(), t.TempDir()
	store := openNotificationStore(root, "")
	if err := os.Symlink(target, filepath.Join(root, ".cache")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.load(); err == nil {
		t.Fatal("读取状态时未拒绝目录符号链接")
	}
	if err := store.save(map[string]notificationRecord{id("test"): testNotificationRecord()}); err == nil {
		t.Fatal("保存状态时未拒绝目录符号链接")
	}
	if files, err := os.ReadDir(target); err != nil || len(files) != 0 {
		t.Fatal("通过符号链接在目标目录写入了内容")
	}
}
