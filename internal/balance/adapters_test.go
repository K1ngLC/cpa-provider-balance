package balance

import (
	"encoding/json"
	"errors"
	"strings"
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
