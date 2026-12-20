package balance

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestUpstreamKeysDeduplicateByCanonicalURL(t *testing.T) {
	rows, err := ParseProviders(strings.NewReader(`{
		"codex":[
			{"name":"一组","base-url":"HTTPS://API.Example.invalid:443/v1/",
				"keys":[{"api-key":"fixture-upstream-01"}]},
			{"name":"另一路径","base-url":"https://api.example.invalid",
				"keys":[{"api-key":"fixture-upstream-02"}]}
		],
		"openai-compatibility":[
			{"name":"二组","base-url":"https://api.example.invalid/v1","disabled":true,
				"keys":[{"api-key":"fixture-upstream-01"},{"api-key":"fixture-upstream-03"}]}
		],
		"oauth":[{"name":"忽略","base-url":"https://oauth.example.invalid",
			"keys":[{"api-key":"fixture-excluded"}]}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].BaseURL != "https://api.example.invalid/v1" {
		t.Fatalf("预期两个不同路径的供应商，得到 %d 个", len(rows))
	}
	merged := rows[0]
	if len(merged.Groups) != 2 || len(merged.Keys) != 2 ||
		merged.Keys[0].Disabled || !merged.Keys[1].Disabled {
		t.Fatal("重复 Key、停用状态或原始分组没有正确保留")
	}
	serialized, err := json.Marshal(rows)
	if err != nil || strings.Contains(string(serialized), "fixture-") {
		t.Fatal("序列化应只暴露脱敏数据")
	}
}

func TestMissingAndEmptyProviderSections(t *testing.T) {
	for _, payload := range []string{`{}`, `null`, `{"api-keys":{}}`} {
		rows, err := ParseProviders(strings.NewReader(payload))
		if err != nil || len(rows) != 0 {
			t.Fatal("空配置应产生空列表")
		}
	}

	rows, err := ParseProviders(strings.NewReader(`{"unknown":[
		{"name":"A","keys":[{"api-key":"fixture-a"}]},
		{"name":"B","keys":[{"api-key":"fixture-b"}]}]}`))
	if err != nil || len(rows) != 2 || rows[0].ID == rows[1].ID ||
		rows[0].BaseURL != "" || rows[1].BaseURL != "" {
		t.Fatal("缺失地址的分组应分别展示")
	}
}

func TestAnonymousUpstreamIsListed(t *testing.T) {
	rows, err := ParseProviders(strings.NewReader(`{
		"openai-compatibility":[{"name":"公开服务","base-url":"https://public.example.invalid"}]
	}`))
	if err != nil || len(rows) != 1 || len(rows[0].Keys) != 0 {
		t.Fatal("无 Key 的静态供应商也应展示")
	}
}

func TestCanonicalBase(t *testing.T) {
	for raw, want := range map[string]string{
		"https://UPSTREAM.invalid:443/v1//": "https://upstream.invalid/v1",
		"http://[::1]:80/":                  "http://[::1]",
		"https://upstream.invalid:8443/v1":   "https://upstream.invalid:8443/v1",
	} {
		if got, err := CanonicalBase(raw); err != nil || got != want {
			t.Fatalf("地址规范化为 %q，预期 %q", got, want)
		}
	}
	for _, raw := range []string{"file:///etc/hosts", "https://operator@a.invalid", "https://a.invalid#anchor", "https://a.invalid?thing=one"} {
		if _, err := CanonicalBase(raw); err == nil {
			t.Fatal("不应接受无效 Base URL")
		}
	}
}
