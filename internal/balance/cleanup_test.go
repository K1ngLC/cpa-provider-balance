package balance

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCleanupRespectsOwnershipAndAge(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".cache", "cpa-provider-balance")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old := now.Add(-25 * time.Hour)
	expired := filepath.Join(dir, "cpa-provider-balance-"+strings.Repeat("a", 32)+".tmp")
	recent := filepath.Join(dir, "cpa-provider-balance-"+strings.Repeat("b", 32)+".cache")
	unrelated := filepath.Join(dir, "settings.yaml")
	for _, name := range []string{expired, recent, unrelated} {
		if err := os.WriteFile(name, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		if name != recent {
			if err := os.Chtimes(name, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	link := filepath.Join(dir, "cpa-provider-balance-"+strings.Repeat("c", 32)+".cache")
	if err := os.Symlink(unrelated, link); err != nil {
		t.Fatal(err)
	}
	if err := pruneCacheFiles(root, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(expired); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("过期的插件临时文件应被删除")
	}
	for _, name := range []string{recent, unrelated, link} {
		if _, err := os.Stat(name); err != nil {
			t.Fatal("不得删除新文件和其他配置")
		}
	}
}
