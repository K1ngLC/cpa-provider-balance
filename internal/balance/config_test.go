package balance

import "testing"

func TestSettingsLoadAndProtectHeaderNames(t *testing.T) {
	cfg, err := LoadSettings([]byte(`enabled: true
priority: 1
balance:
  general:
    timeoutSeconds: 6
  providers:
    aabbccddeeff0011aabbccddeeff0011:
      enabled: true
      adapter: sub2api
      keyEnv: CPA_BALANCE_KEY_DEMO
`))
	if err != nil || cfg.General.TimeoutSeconds != 6 ||
		cfg.General.Concurrency != 3 || len(cfg.Providers) != 1 {
		t.Fatal("应接受 CPA 的宿主字段和独立插件设置")
	}
	c := CustomConfig{
		Method: "GET", Auth: "bearer", ResultKind: "wallet",
		RemainingPath: "data.balance", Currency: "USD",
		Headers: map[string]string{"Authorization": "fixture"},
	}
	if validateCustom(c) == nil {
		t.Fatal("静态请求头不能覆盖凭证")
	}
	c.Headers = map[string]string{"X-Region": "test"}
	if err := validateCustom(c); err != nil {
		t.Fatal(err)
	}
}

func TestManagementOriginConfigPrecedence(t *testing.T) {
	const suffix = "/v8/management/config/api-keys"
	for _, tc := range []struct {
		name, yaml, env, want string
	}{
		{"配置优先", "management-origin: ' https://[::1]:18443/ '", "http://127.0.0.1:18317", "https://[::1]:18443"},
		{"清空后使用环境变量", "management-origin: '  '", " http://127.0.0.1:18317 ", "http://127.0.0.1:18317"},
		{"未配置时使用默认地址", "", "", "http://127.0.0.1:8317"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(managementOriginEnv, tc.env)
			cfg, err := LoadSettings([]byte(tc.yaml))
			if err != nil {
				t.Fatal(err)
			}
			got, err := managementEndpoint(cfg.managementOrigin)
			if err != nil || got != tc.want+suffix {
				t.Fatalf("管理接口地址为 %q，预期为 %q，错误为 %v", got, tc.want+suffix, err)
			}
		})
	}
}
