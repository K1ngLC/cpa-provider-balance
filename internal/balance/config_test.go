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

func TestNewAPIConfigurationUsesOnlyIndependentToken(t *testing.T) {
	settings, err := LoadSettings([]byte(`balance:
  providers:
    aabbccddeeff0011aabbccddeeff0011:
      enabled: true
      adapter: newapi
      newApiUserId: "42"
      newApiToken: fixture-system-token
`))
	if err != nil {
		t.Fatal(err)
	}
	cfg := settings.Providers["aabbccddeeff0011aabbccddeeff0011"]
	p := Provider{BaseURL: "https://example.invalid/v1", Keys: []KeyOption{{secret: "fixture-model-key"}}}
	if key, err := selectKey(p, cfg); err != nil || key != "fixture-system-token" {
		t.Fatal("NewAPI 应使用独立安全令牌")
	}
	if err := ValidateProvider(p, cfg); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", "0", "01", "+1", "-1", "1.5", "9223372036854775808"} {
		bad := cfg
		bad.NewAPIUserID = invalid
		if validateConfigFields(bad) == nil {
			t.Fatal("用户 ID 应为有效的正整数")
		}
	}
	for _, bad := range []ProviderConfig{
		{Adapter: AdapterSub2API, NewAPIUserID: "42"},
		{Adapter: AdapterDeepSeek, NewAPIToken: "fixture"},
		{Adapter: AdapterNewAPI, NewAPIUserID: "42", KeyRef: "aabbccddeeff0011aabbccddeeff0011"},
		{Adapter: AdapterNewAPI, NewAPIUserID: "42", KeyEnv: "CPA_BALANCE_KEY_EXAMPLE"},
		{Adapter: AdapterNewAPI, NewAPIUserID: "42", NewAPIToken: "Bearer fixture"},
		{Adapter: AdapterNewAPI, NewAPIUserID: "42", NewAPIToken: "fixture\r\n"},
	} {
		if validateConfigFields(bad) == nil {
			t.Fatal("不能混用其他凭证或接受无效的安全令牌")
		}
	}
	cfg.NewAPIToken = ""
	if key, err := selectKey(p, cfg); err == nil || key != "" || ValidateProvider(p, cfg) == nil {
		t.Fatal("缺少安全令牌时不能回退到 CPA 分组中的 Key")
	}
}

func TestNewAPISavedTokenScope(t *testing.T) {
	p := Provider{ID: "a", BaseURL: "https://example.invalid/v1"}
	saved := ProviderConfig{Adapter: AdapterNewAPI, NewAPIUserID: "42", NewAPIToken: "fixture-saved"}
	svc := NewService(Settings{Providers: map[string]ProviderConfig{p.ID: saved}})
	defer svc.Close()
	if err := svc.ReplaceRows([]Provider{p, {ID: "b", BaseURL: "https://other.invalid"}}); err != nil {
		t.Fatal(err)
	}
	input := ProviderInput{ProviderConfig: ProviderConfig{Adapter: AdapterNewAPI, NewAPIUserID: "42", Enabled: true}}
	if err := svc.Validate(p.ID, input); err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"https://example.invalid", "https://example.invalid/v1/"} {
		same := input
		same.Endpoint = address
		if err := svc.Validate(p.ID, same); err != nil {
			t.Fatal("同一站点的等价地址应保留原令牌")
		}
	}
	if err := svc.Validate("b", input); err == nil {
		t.Fatal("其他供应商不能复用已保存的令牌")
	}
	for _, enabled := range []bool{false, true} {
		changed := input
		changed.Enabled = enabled
		changed.NewAPIUserID = "43"
		if svc.Validate(p.ID, changed) == nil {
			t.Fatal("更换用户 ID 后必须重新输入令牌")
		}
		changed.NewAPIUserID = "42"
		changed.Endpoint = "https://example.invalid/gateway"
		if svc.Validate(p.ID, changed) == nil {
			t.Fatal("更换站点路径后必须重新输入令牌")
		}
		replacement := "fixture-replacement"
		changed.NewAPIToken = &replacement
		if err := svc.Validate(p.ID, changed); err != nil {
			t.Fatal(err)
		}
	}
	empty := ""
	input.NewAPIToken = &empty
	if svc.Validate(p.ID, input) == nil {
		t.Fatal("启用查询时不得清除令牌")
	}
	input.Enabled = false
	if err := svc.Validate(p.ID, input); err != nil {
		t.Fatal(err)
	}
	if row := svc.Snapshot().Providers[0]; !row.NewAPITokenConfigured || row.Config.NewAPIToken != "" {
		t.Fatal("校验不得修改配置，快照只返回令牌配置状态")
	}
}
