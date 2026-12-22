package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	brand "provider-balance"
	"provider-balance/internal/balance"
)

func TestRegistrationMetadataMeetsCPARequirements(t *testing.T) {
	t.Cleanup(shutdown)
	request, err := json.Marshal(map[string]any{
		"config_yaml":    []byte("enabled: true\npriority: 1\n"),
		"schema_version": 15,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"plugin.register", "plugin.reconfigure"} {
		t.Run(method, func(t *testing.T) {
			response, err := dispatch(method, request)
			if err != nil {
				t.Fatal(err)
			}
			// 从 JSON 解码，与宿主按字段校验注册信息的方式保持一致。
			raw, err := json.Marshal(response)
			if err != nil {
				t.Fatal(err)
			}
			var registration struct {
				Metadata struct {
					Name, Version, Author, GitHubRepository, Logo string
					ConfigFields                                  []struct{ Name, Type, Description string }
				} `json:"metadata"`
				Capabilities map[string]bool `json:"capabilities"`
			}
			if err := json.Unmarshal(raw, &registration); err != nil {
				t.Fatal(err)
			}
			meta := registration.Metadata
			if meta.Name != "供应商余额" || meta.Version != pluginVersion || meta.Author != "K1ngLC" {
				t.Fatalf("插件基本信息不符合预期：%q、%q、%q", meta.Name, meta.Version, meta.Author)
			}
			if meta.GitHubRepository != "https://github.com/k1nglc" {
				t.Fatalf("GitHubRepository 缺失或地址不符：%q", meta.GitHubRepository)
			}
			rawLogo, hasPrefix := strings.CutPrefix(meta.Logo, "data:image/jpeg;base64,")
			logo, err := base64.StdEncoding.DecodeString(rawLogo)
			if !hasPrefix || err != nil || !bytes.Equal(logo, brand.LogoJPEG) {
				t.Fatal("注册图标与项目根目录 logo.jpg 不一致")
			}
			if _, err := jpeg.DecodeConfig(bytes.NewReader(logo)); err != nil {
				t.Fatalf("无法解析内嵌 JPEG 图标：%v", err)
			}
			if len(meta.ConfigFields) != 2 || meta.ConfigFields[0].Name != "management-origin" ||
				meta.ConfigFields[0].Type != "string" || !strings.Contains(meta.ConfigFields[0].Description, "127.0.0.1:18317") ||
				meta.ConfigFields[1].Name != "balance" || meta.ConfigFields[1].Type != "object" ||
				!strings.HasPrefix(meta.ConfigFields[1].Description, pluginDescription) {
				t.Fatal("配置表单应提供独立的管理地址输入框和余额配置")
			}
			if !registration.Capabilities["management_api"] {
				t.Fatal("注册响应未声明 management_api 能力")
			}
		})
	}
}

func TestSavedManagementOriginAffectsSync(t *testing.T) {
	const fixtureKey = "fixture-management-key"
	newInstance := func(name string) *httptest.Server {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/v8/management/config/api-keys" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.Header.Get("X-Management-Key") != fixtureKey {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = fmt.Fprintf(w, `{"openai-compatibility":[{"name":%q,"base-url":"https://provider.example.invalid"}]}`, name)
		}))
		t.Cleanup(server.Close)
		return server
	}
	initial := newInstance("手动地址")
	fallback := newInstance("环境变量地址")
	t.Setenv("CPA_BALANCE_MANAGEMENT_ORIGIN", fallback.URL)
	t.Cleanup(shutdown)
	apply := func(method, yaml string) {
		t.Helper()
		raw, err := json.Marshal(map[string][]byte{"config_yaml": []byte(yaml)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := dispatch(method, raw); err != nil {
			t.Fatal(err)
		}
	}
	request := managementRequest{
		Method: http.MethodPost,
		Path:   apiPrefix + "sync",
		Headers: http.Header{
			"X-Management-Key": {fixtureKey},
			"Origin":           {"http://127.0.0.1:18317"},
		},
	}
	readSnapshot := func(resp managementResponse) balance.Snapshot {
		t.Helper()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("HTTP 状态错误：%d", resp.StatusCode)
		}
		var snapshot balance.Snapshot
		if err := json.Unmarshal(resp.Body, &snapshot); err != nil {
			t.Fatal(err)
		}
		return snapshot
	}

	apply("plugin.register", "management-origin: "+initial.URL)
	first := readSnapshot(handle(request))
	if first.SyncedAt == nil || len(first.Providers) != 1 || first.Providers[0].Name != "手动地址" {
		t.Fatal("应优先使用配置页填写的地址")
	}
	settings := "\nbalance:\n  providers:\n    " + first.Providers[0].ID + ":\n      alias: 保留的设置\n"

	apply("plugin.reconfigure", "management-origin: http://localhost:18317"+settings)
	if resp := handle(request); resp.StatusCode != http.StatusBadGateway || !bytes.Contains(resp.Body, []byte("回环 IP")) {
		t.Fatal("配置了无效地址时应阻止同步并提示修正")
	}
	cached := readSnapshot(handle(managementRequest{Method: http.MethodGet, Path: apiPrefix + "providers"}))
	if cached.SyncedAt != nil || len(cached.Providers) != 0 {
		t.Fatal("地址变更后不能继续使用旧供应商缓存")
	}
	apply("plugin.reconfigure", "management-origin: ''"+settings)
	last := readSnapshot(handle(request))
	if last.SyncedAt == nil || len(last.Providers) != 1 || last.Providers[0].Name != "环境变量地址" ||
		last.Providers[0].Config.Alias != "保留的设置" {
		t.Fatal("清空手动地址后应立即使用环境变量，并保留供应商设置")
	}
}

func TestManagementAlertRoutes(t *testing.T) {
	t.Cleanup(shutdown)
	config := `balance:
  email:
    server: smtp.example.invalid
    username: sender@example.invalid
    recipient: receiver@example.invalid
    password: local-mail-fixture
`
	raw, err := json.Marshal(map[string][]byte{"config_yaml": []byte(config)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dispatch("plugin.register", raw); err != nil {
		t.Fatal(err)
	}
	call := func(name, body string, status int) []byte {
		t.Helper()
		method := http.MethodPost
		if body == "" {
			method = http.MethodGet
		}
		response := handle(managementRequest{Method: method, Path: apiPrefix + name, Body: []byte(body)})
		if response.StatusCode != status || bytes.Contains(response.Body, []byte("local-mail-fixture")) ||
			bytes.Contains(response.Body, []byte(`"password":`)) {
			t.Fatalf("%s 状态异常或响应包含密码，HTTP %d", name, response.StatusCode)
		}
		return response.Body
	}
	var saved balance.AlertSettings
	if err := json.Unmarshal(call("alert-settings", "", 200), &saved); err != nil || !saved.PasswordConfigured || saved.Email.Port != 587 {
		t.Fatal("邮箱设置应返回密码配置状态和默认端口")
	}
	for _, name := range []string{"providers", "balances"} {
		snapshot := call(name, "", 200)
		if bytes.Contains(snapshot, []byte(`"notifications"`)) || bytes.Contains(snapshot, []byte(`"email"`)) {
			t.Fatal("余额快照不应包含邮件设置")
		}
	}
	email := `{"server":"smtp.example.invalid","port":587,"username":"sender@example.invalid","recipient":"receiver@example.invalid","security":"starttls"}`
	call("email", email, 200)
	call("test-email", strings.Replace(email, "587", "0", 1), 422)
	rule := `{"method":"email","currency":"USD","threshold":"10","maxPerEpisode":1,"subject":"[name]","body":"[amount]"}`
	call("notifications", rule, 200)
	call("notifications", strings.Replace(rule, "[amount]", "[unknown]", 1), 422)
}

func TestNewAPIManagementDoesNotEchoTokens(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/user/self":
			if r.Header.Get("Authorization") != "Bearer fixture-saved" || r.Header.Get("New-Api-User") != "42" {
				t.Error("留空测试时应使用该供应商已保存的令牌")
			}
			_, _ = fmt.Fprint(w, `{"success":true,"data":{"id":42,"quota":0,"used_quota":7,"request_count":4,"email":"fixture-private"}}`)
		case "/api/status":
			_, _ = fmt.Fprint(w, `{"success":true,"data":{"quota_per_unit":10}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	svc := balance.NewService(balance.Settings{Providers: map[string]balance.ProviderConfig{
		"example": {Adapter: balance.AdapterNewAPI, NewAPIUserID: "42", NewAPIToken: "fixture-saved"},
	}})
	runtimeState.Lock()
	runtimeState.service = svc
	runtimeState.Unlock()
	t.Cleanup(shutdown)
	if err := svc.ReplaceRows([]balance.Provider{{ID: "example", BaseURL: server.URL + "/v1"}}); err != nil {
		t.Fatal(err)
	}
	call := func(name, config string, expected int) []byte {
		t.Helper()
		req := managementRequest{Method: http.MethodGet, Path: apiPrefix + name}
		if config != "" {
			req.Method = http.MethodPost
			req.Body = []byte(`{"id":"example","config":` + config + `}`)
		}
		res := handle(req)
		if res.StatusCode != expected || bytes.Contains(res.Body, []byte("fixture-")) || bytes.Contains(res.Body, []byte(`"newApiToken":`)) {
			t.Fatalf("%s 返回状态异常或泄露敏感字段，HTTP %d", name, res.StatusCode)
		}
		return res.Body
	}
	const retained = `{"adapter":"newapi","enabled":true,"newApiUserId":"42"}`
	call("provider", retained, 200)
	call("provider", `{"adapter":"newapi","enabled":true,"newApiUserId":"43","newApiToken":"fixture-new"}`, 200)
	call("provider", `{"adapter":"newapi","enabled":false,"newApiUserId":"42","newApiToken":""}`, 200)
	call("provider", `{"adapter":"sub2api","newApiToken":"fixture-new"}`, 422)
	call("test", `{"adapter":"newapi","newApiUserId":"43"}`, 422)
	call("test", `{"adapter":"newapi","newApiUserId":"42","newApiToken":""}`, 422)
	var result balance.Result
	if json.Unmarshal(call("test", retained, 200), &result) != nil || len(result.Wallets) != 1 ||
		result.Wallets[0].Total != "0" || result.Usage == nil || result.Usage.Used != "0.7" {
		t.Fatal("测试接口应返回换算后的余额和用量")
	}
	for _, name := range []string{"providers", "balances"} {
		var snapshot balance.Snapshot
		if json.Unmarshal(call(name, "", 200), &snapshot) != nil || len(snapshot.Providers) != 1 {
			t.Fatal("无法读取供应商快照")
		}
		row := snapshot.Providers[0]
		if !row.NewAPITokenConfigured || row.Config.NewAPIUserID != "42" || row.State.Result != nil {
			t.Fatal("测试和校验不得改写已保存的令牌、账户或余额状态")
		}
	}
}

func TestManagementMenuDescribesBalancePanel(t *testing.T) {
	resources, err := resourceRoutes()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range resources {
		if item.Path == "/index.html" {
			if item.Menu != pluginName || item.Description != pluginDescription {
				t.Fatalf("余额菜单信息不符：%+v", item)
			}
			return
		}
	}
	t.Fatal("未注册余额面板入口")
}
