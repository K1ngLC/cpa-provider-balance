package balance

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func waitFor(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("查询任务未达到预期状态")
}

func TestManualSelectionRefreshAndEviction(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/usage" || r.Header.Get("Authorization") != "Bearer fixture-local-credential" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if hits.Add(1) > 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = fmt.Fprint(w, `{"balance":"0.00","isValid":true}`)
	}))
	t.Cleanup(server.Close)
	rows, err := ParseProviders(strings.NewReader(
		fmt.Sprintf(`{"openai-compatibility":[{"name":"测试","base-url":%q,"keys":[{"api-key":"fixture-local-credential"}]}]}`, server.URL),
	))
	if err != nil || len(rows) != 1 {
		t.Fatal("测试配置格式错误")
	}
	svc := NewService(Settings{General: General{IntervalMinutes: 1}})
	t.Cleanup(svc.Close)
	if err := svc.ReplaceRows(rows); err != nil {
		t.Fatal(err)
	}
	id := rows[0].ID
	svc.refreshDue()
	if !errors.Is(svc.RefreshOne(id), ErrNotConfigured) || hits.Load() != 0 {
		t.Fatal("未配置的供应商不能自动发出查询")
	}
	svc.Reconfigure(Settings{
		General:   General{IntervalMinutes: 1},
		Providers: map[string]ProviderConfig{id: {Enabled: true, Adapter: AdapterSub2API}},
	})
	waitFor(t, func() bool { return svc.Snapshot().Providers[0].State.Status == "ok" })
	if err := svc.RefreshOne(id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return svc.Snapshot().Providers[0].State.Status == "error" })
	state := svc.Snapshot().Providers[0].State
	if state.Result == nil || state.Result.Wallets[0].Total != "0.00" {
		t.Fatal("失败后应保留最后一次成功结果")
	}
	if err := svc.RefreshOne(id); !errors.Is(err, ErrCooldown) {
		t.Fatal("手动查询应受冷却限制")
	}
	svc.Prune(time.Now().Add(25 * time.Hour))
	if svc.Snapshot().Providers[0].State.Result != nil {
		t.Fatal("过期结果应被回收")
	}
	if err := svc.ReplaceRows(nil); err != nil || len(svc.Snapshot().Providers) != 0 {
		t.Fatal("删除供应商后应移除数据")
	}
}

func TestManagementEndpointRequiresLoopbackBaseURL(t *testing.T) {
	for _, invalid := range []string{
		"https://example.invalid", "https://localhost", "http://192.0.2.1:8317",
		"http://127.0.0.1:8317/prefix", "http://127.0.0.1/%2f", "http://127.0.0.1?x=y",
		"http://127.0.0.1/#fragment", "http://account@127.0.0.1:8317",
		"http://127.0.0.1:0", "http://127.0.0.1:65536", "http://127.0.0.1:", "ftp://127.0.0.1",
	} {
		if _, err := managementEndpoint(invalid); err == nil {
			t.Fatalf("接受了无效管理地址 %q", invalid)
		}
	}
}

func TestSyncCancelsPreviousAddressOnReconfigure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	started, canceled := make(chan struct{}), make(chan struct{})
	initial := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
			close(canceled)
		case <-ctx.Done():
		}
	}))
	defer initial.Close()
	replacement := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"openai-compatibility":[{"name":"新实例","base-url":"https://provider.example.invalid"}]}`)
	}))
	defer replacement.Close()
	svc := NewService(Settings{managementOrigin: initial.URL})
	defer svc.Close()

	oldSync := make(chan error, 1)
	go func() { oldSync <- svc.Sync(ctx, "fixture-management-key") }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("旧地址请求未启动")
	}
	svc.Reconfigure(Settings{managementOrigin: replacement.URL})
	if err := svc.Sync(ctx, "fixture-management-key"); err != nil {
		t.Fatalf("更换地址后应能立即同步：%v", err)
	}
	select {
	case err := <-oldSync:
		if err == nil || !strings.Contains(err.Error(), "地址已变更") {
			t.Fatalf("旧地址同步结果为 %v", err)
		}
	case <-ctx.Done():
		t.Fatal("旧地址同步未结束")
	}
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("旧地址请求未取消")
	}
	snapshot := svc.Snapshot()
	if snapshot.SyncedAt == nil || len(snapshot.Providers) != 1 || snapshot.Providers[0].Name != "新实例" {
		t.Fatal("应只保留新地址同步的供应商")
	}
}
