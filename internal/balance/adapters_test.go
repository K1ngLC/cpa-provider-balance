package balance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func decodeFixture(t *testing.T, raw string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var out map[string]any
	if err := decoder.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSub2DistinguishesMoneyAndAllowances(t *testing.T) {
	for _, item := range []struct {
		raw  string
		kind string
	}{
		{`{"mode":"unrestricted","remaining":0,"balance":10,"unit":"USD"}`, "wallet"},
		{`{"mode":"quota_limited","remaining":0,"quota":{"used":10,"limit":10}}`, "quota"},
		{`{"mode":"unrestricted","remaining":0,"subscription":{"daily_limit_usd":10,"daily_usage_usd":12,"weekly_limit_usd":null}}`, "subscription"},
	} {
		got, err := parseSub2API(decodeFixture(t, item.raw))
		if err != nil || got.Kind != item.kind {
			t.Fatalf("预期 %s，结果不匹配", item.kind)
		}
		switch item.kind {
		case "wallet":
			if len(got.Wallets) != 1 || got.Wallets[0].Total != "0" {
				t.Fatal("钱包应保留有效的零金额")
			}
		case "quota":
			if len(got.Wallets) != 0 || got.Quota == nil || got.Quota.Remaining == nil || *got.Quota.Remaining != "0" {
				t.Fatal("Key 限额不应写入钱包")
			}
		case "subscription":
			if len(got.Wallets) != 0 || len(got.Windows) != 1 ||
				got.Windows[0].Remaining == nil || *got.Windows[0].Remaining != "0" {
				t.Fatal("订阅字段不应写入钱包，超额窗口的剩余额度应为 0")
			}
		}
	}

	wallet, err := parseSub2API(decodeFixture(t, `{"balance":"-1.00"}`))
	if err != nil || wallet.Unlimited || len(wallet.Wallets) != 1 || wallet.Wallets[0].Total != "-1.00" {
		t.Fatal("负数钱包余额应保留")
	}
	unlimited, err := parseSub2API(decodeFixture(t, `{"remaining":-1.0,"subscription":{}}`))
	if err != nil || !unlimited.Unlimited || len(unlimited.Wallets) != 0 {
		t.Fatal("无上限订阅应标记为无限制")
	}
	if _, err := parseSub2API(decodeFixture(t, `{"unrelated":true}`)); !errors.Is(err, ErrFormat) {
		t.Fatal("不相关的 JSON 不能被当作查询成功")
	}
}

func TestDeepSeekBalancesAndAvailability(t *testing.T) {
	result, err := parseDeepSeek(decodeFixture(t, `{
		"is_available":false,"balance_infos":[
			{"currency":"CNY","total_balance":"0.0000","granted_balance":"0","topped_up_balance":"0"},
			{"currency":"USD","total_balance":"0.12345678901234567890"}]
	}`))
	if err != nil || result.Available == nil || *result.Available || len(result.Wallets) != 2 ||
		result.Wallets[0].Total != "0.0000" || result.Wallets[1].Total != "0.12345678901234567890" {
		t.Fatal("应保留精度、币种和不可用标志")
	}
}

func TestCustomDecimalMapping(t *testing.T) {
	custom := CustomConfig{
		ResultKind: "quota", LimitPath: "data.0.limit", UsedPath: "data.0.used",
		CurrencyPath: "data.0.currency", Multiplier: "0.01", LowThreshold: "0.001",
	}
	got, err := parseCustom(decodeFixture(t, `{"data":[{"limit":"010","used":9.9,"currency":"usd"}]}`), custom)
	if err != nil || got.Quota == nil || got.Quota.Currency != "USD" ||
		got.Quota.Remaining == nil || *got.Quota.Remaining != "0.001" || !got.Low {
		t.Fatal("映射应支持数组、十进制精度及阈值")
	}
}

func TestNewAPIQueryUsesLiveUnitAndNoCredentialOnStatus(t *testing.T) {
	var accountCalls, statusCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RawQuery != "" {
			t.Error("查询应使用不含参数的 GET 请求")
		}
		switch r.URL.Path {
		case "/gateway/api/user/self":
			accountCalls.Add(1)
			if r.Header.Get("Authorization") != "Bearer fixture-system-token" || r.Header.Get("New-Api-User") != "42" {
				t.Error("账户查询应使用独立令牌和用户 ID")
			}
			_, _ = fmt.Fprint(w, `{"success":true,"data":{"id":42,"quota":4123456,"used_quota":1500000,"request_count":9007199254740993}}`)
		case "/gateway/api/status":
			statusCalls.Add(1)
			if r.Header.Get("Authorization") != "" || r.Header.Get("New-Api-User") != "" || r.Header.Get("X-Api-Key") != "" {
				t.Error("公开状态接口不能携带账户凭证")
			}
			_, _ = fmt.Fprint(w, `{"success":true,"data":{"quota_per_unit":250000,"quota_display_type":"CNY"}}`)
		default:
			t.Error("不应调用模型接口或其他路径")
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p := Provider{BaseURL: server.URL + "/gateway/v1"}
	cfg := ProviderConfig{Adapter: AdapterNewAPI, Enabled: true, NewAPIUserID: "42", NewAPIToken: "fixture-system-token"}
	result, err := Query(context.Background(), server.Client(), p, cfg, "unused-cpa-key")
	if err != nil {
		t.Fatal(err)
	}
	if accountCalls.Load() != 1 || statusCalls.Load() != 1 || len(result.Wallets) != 1 ||
		result.Wallets[0].Currency != "USD" || result.Wallets[0].Total != "16.493824" ||
		result.Usage == nil || result.Usage.Used != "6" || result.Usage.RequestCount != "9007199254740993" {
		t.Fatal("应按实际站点比例分别换算余额和用量，保留请求次数精度")
	}
	if amount := notificationAmount(result, "USD"); amount == nil || *amount != "16.493824" || result.Quota != nil {
		t.Fatal("提醒应只参考钱包余额")
	}
}

func TestNewAPIResponseErrors(t *testing.T) {
	const account = `{"success":true,"data":{"id":42,"quota":1,"used_quota":0,"request_count":0}}`
	for _, tc := range []struct {
		name, user, status string
	}{
		{"用户不匹配", strings.Replace(account, "42", "43", 1), ""},
		{"账户业务失败", `{"success":false,"message":"fixture-private"}`, ""},
		{"缺少余额", strings.Replace(account, `"quota":1,`, "", 1), ""},
		{"余额格式错误", strings.Replace(account, `"quota":1`, `"quota":false`, 1), ""},
		{"请求次数无效", strings.Replace(account, `"request_count":0`, `"request_count":-1`, 1), ""},
		{"缺少用量", strings.Replace(account, `"used_quota":0,`, "", 1), ""},
		{"无效账户数据", `{"success":true,"data":null}`, ""},
		{"状态业务失败", account, `{"success":false,"message":"fixture-private"}`},
		{"换算比例缺失", account, `{"success":true,"data":{}}`},
		{"换算比例为零", account, `{"success":true,"data":{"quota_per_unit":0}}`},
		{"换算比例为负", account, `{"success":true,"data":{"quota_per_unit":-1}}`},
		{"换算比例无效", account, `{"success":true,"data":{"quota_per_unit":"NaN"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var statusCalled atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/status" {
					statusCalled.Store(true)
					_, _ = fmt.Fprint(w, tc.status)
					return
				}
				_, _ = fmt.Fprint(w, tc.user)
			}))
			defer server.Close()
			cfg := ProviderConfig{Adapter: AdapterNewAPI, Enabled: true, NewAPIUserID: "42", NewAPIToken: "fixture-private"}
			result, err := Query(context.Background(), server.Client(), Provider{BaseURL: server.URL}, cfg, "")
			if err == nil || result != nil || strings.Contains(err.Error(), "fixture-private") {
				t.Fatal("无效响应应报错且不得回显上游内容")
			}
			if statusCalled.Load() != (tc.status != "") {
				t.Fatal("仅在账户校验通过后查询站点状态")
			}
		})
	}
}

func TestNewAPISiteAndAmounts(t *testing.T) {
	p := Provider{BaseURL: "https://example.invalid/v1"}
	for _, endpoint := range []string{
		"https://other.invalid", "http://example.invalid", "https://example.invalid:8443",
		"https://example.invalid/?q=1", "https://example.invalid/#test", "https://example.invalid/../proxy",
		"https://example.invalid/v1/chat/completions", "https://example.invalid/api/user/self",
	} {
		if _, err := endpointFor(p, ProviderConfig{Adapter: AdapterNewAPI, Endpoint: endpoint}); err == nil {
			t.Fatal("手动站点必须是同源且不含接口路径的地址")
		}
	}
	cfg := ProviderConfig{Adapter: AdapterNewAPI, Endpoint: "https://example.invalid/proxy/"}
	if u, err := endpointFor(p, cfg); err != nil || u.String() != "https://example.invalid/proxy/api/user/self" {
		t.Fatal("应保留手动指定的反向代理路径")
	}
	for _, tc := range []struct{ quota, unit, want Decimal }{
		{"0", "500000", "0"}, {"-1", "500000", "-0.000002"}, {"1", "2.5", "0.4"},
		{"9007199254740993", "100", "90071992547409.93"}, {"1", "3", "0.333333333333333333"},
	} {
		if got := newAPIAmount(tc.quota, tc.unit); got != tc.want {
			t.Fatalf("金额换算结果为 %s，预期为 %s", got, tc.want)
		}
	}
}

func TestEndpointSafetyAndSub2Join(t *testing.T) {
	base := Provider{BaseURL: "https://example.invalid/gateway/v1"}
	u, err := endpointFor(base, ProviderConfig{Adapter: AdapterSub2API})
	if err != nil || u.String() != "https://example.invalid/gateway/v1/usage" {
		t.Fatal("Sub2API 路径拼接错误")
	}
	if _, err := endpointFor(base, ProviderConfig{Adapter: AdapterDeepSeek}); err == nil {
		t.Fatal("非 DeepSeek 源不能使用 DeepSeek 查询")
	}
	for _, endpoint := range []string{
		"https://outside.invalid/check", "http://example.invalid/check",
		"https://example.invalid:8080/check", "https://example.invalid/check?key=example",
	} {
		if _, err := endpointFor(base, ProviderConfig{Adapter: AdapterCustom, Endpoint: endpoint}); err == nil {
			t.Fatal("应拒绝跨源地址和查询参数")
		}
	}
}
