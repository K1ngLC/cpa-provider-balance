package balance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func doJSON(ctx context.Context, client *http.Client, method, address, key string, headers map[string]string, body []byte, auth, authHeader string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("查询 URL 无效")
	}
	req.Header.Set("Accept", "application/json")
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	switch auth {
	case "bearer":
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	case "api-key":
		if key != "" {
			req.Header.Set("x-api-key", key)
		}
	case "header":
		if key != "" {
			req.Header.Set(authHeader, key)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("请求余额接口失败，请检查服务器网络或超时设置")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil || len(raw) > 2<<20 {
		return nil, errors.New("查询接口响应无效或超过 2 MiB")
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		// 不向浏览器传递第三方原始错误体，避免泄露被回显的凭证。
		return nil, fmt.Errorf("查询接口返回 HTTP %d", resp.StatusCode)
	}
	var result map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&result); err != nil || result == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("查询接口返回的 JSON 格式无效")
	}
	return result, nil
}

func buildClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			Proxy: nil, DialContext: (&net.Dialer{Timeout: timeout, KeepAlive: 20 * time.Second}).DialContext,
			TLSHandshakeTimeout: timeout, ResponseHeaderTimeout: timeout,
			MaxIdleConns: 16, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second,
			MaxResponseHeaderBytes: 128 << 10,
		},
	}
}

func endpointFor(provider Provider, cfg ProviderConfig) (*url.URL, error) {
	if provider.BaseURL == "" {
		return nil, errors.New("CPA API Key 分组缺少有效 Base URL")
	}
	base, err := parseURL(provider.BaseURL)
	if err != nil {
		return nil, err
	}
	basePath := strings.TrimRight(base.EscapedPath(), "/")
	if cfg.Endpoint != "" {
		u, err := parseURL(cfg.Endpoint)
		if err != nil {
			return nil, err
		}
		if origin(u) != origin(base) {
			return nil, errors.New("查询 URL 必须与所选供应商使用完全相同的协议、主机和端口")
		}
		if u.RawQuery != "" || u.ForceQuery {
			return nil, errors.New("查询 URL 不能在地址中包含查询参数")
		}
		return u, nil
	}
	switch cfg.Adapter {
	case AdapterSub2API:
		path := "/v1/usage"
		if strings.HasSuffix(basePath, "/v1") {
			path = "/usage"
		}
		base.RawPath = ""
		base.Path = strings.TrimRight(base.Path, "/") + path
		base.RawQuery, base.Fragment = "", ""
		return base, nil
	case AdapterDeepSeek:
		if origin(base) != "https://api.deepseek.com" {
			return nil, errors.New("DeepSeek 查询只允许发送到 api.deepseek.com")
		}
		return &url.URL{Scheme: "https", Host: "api.deepseek.com", Path: "/user/balance"}, nil
	default:
		return nil, errors.New("所选适配器尚未配置查询 URL")
	}
}

func Query(ctx context.Context, client *http.Client, provider Provider, cfg ProviderConfig, key string) (*Result, error) {
	if err := validateConfigFields(cfg); err != nil {
		return nil, err
	}
	u, err := endpointFor(provider, cfg)
	if err != nil {
		return nil, err
	}
	if cfg.Adapter == AdapterCustom {
		rawBody := []byte(cfg.Custom.Body)
		if cfg.Custom.Body == "" {
			rawBody = nil
		}
		raw, err := doJSON(ctx, client, cfg.Custom.Method, u.String(), key,
			cfg.Custom.Headers, rawBody, cfg.Custom.Auth, cfg.Custom.AuthHeader)
		if err != nil {
			return nil, err
		}
		return parseCustom(raw, *cfg.Custom)
	}
	if cfg.Adapter != AdapterSub2API && cfg.Adapter != AdapterDeepSeek {
		return nil, errors.New("尚未手动选择支持的查询适配器")
	}
	raw, err := doJSON(ctx, client, http.MethodGet, u.String(), key, nil, nil, "bearer", "")
	if err != nil {
		return nil, err
	}
	if cfg.Adapter == AdapterSub2API {
		result, err := parseSub2API(raw)
		if result != nil && key != "" {
			mask := func(text string) string {
				return strings.ReplaceAll(text, key, "****")
			}
			result.Status = mask(result.Status)
			result.Plan = mask(result.Plan)
			result.ExpiresAt = mask(result.ExpiresAt)
			for i := range result.Rates {
				result.Rates[i].ID = mask(result.Rates[i].ID)
				result.Rates[i].ResetsAt = mask(result.Rates[i].ResetsAt)
			}
		}
		return result, err
	}
	return parseDeepSeek(raw)
}

func object(value any) map[string]any {
	out, _ := value.(map[string]any)
	return out
}

func array(value any) []any {
	out, _ := value.([]any)
	return out
}

func stringAt(value any) string {
	s, _ := value.(string)
	s = strings.TrimSpace(s)
	if len(s) > 256 {
		return ""
	}
	return s
}

func truth(value any) *bool {
	v, ok := value.(bool)
	if !ok {
		return nil
	}
	return &v
}

func parseSub2API(raw map[string]any) (*Result, error) {
	result := &Result{Kind: "sub2api", Status: stringAt(raw["status"]), Plan: stringAt(raw["planName"])}
	result.Available = truth(raw["isValid"])
	sub := object(raw["subscription"])
	quota := object(raw["quota"])
	mode := stringAt(raw["mode"])
	rates := array(raw["rate_limits"])
	hasSub := sub != nil
	limited := mode == "quota_limited" || quota != nil || len(rates) > 0
	if hasSub {
		result.Kind = "subscription"
	} else if limited {
		result.Kind = "quota"
	} else {
		result.Kind = "wallet"
	}
	currency := unit(raw["unit"], quota["unit"], "USD")
	wallet := decimalPtr(raw["balance"])
	if !hasSub && !limited {
		wallet = decimalPtr(raw["remaining"], raw["balance"])
	}
	if wallet != nil {
		result.Wallets = []Wallet{{Currency: currency, Total: *wallet}}
	}
	if limited || hasSub {
		w := parseWindow("quota", quota, currency)
		if !hasSub {
			w.Remaining = decimalPtr(raw["remaining"], quota["remaining"])
		}
		if w.Remaining == nil {
			w.Remaining = difference(w.Limit, w.Used)
		}
		if w.Limit != nil || w.Used != nil || w.Remaining != nil {
			result.Quota = &w
		}
	}
	windows := make([]Window, 0, 3)
	for _, pair := range []struct {
		name  string
		limit string
		used  string
	}{
		{"daily", "daily_limit_usd", "daily_usage_usd"},
		{"weekly", "weekly_limit_usd", "weekly_usage_usd"},
		{"monthly", "monthly_limit_usd", "monthly_usage_usd"},
	} {
		if sub[pair.limit] == nil {
			continue
		}
		w := Window{ID: pair.name, Currency: "USD",
			Limit: decimalPtr(sub[pair.limit]), Used: decimalPtr(sub[pair.used])}
		w.Remaining = difference(w.Limit, w.Used)
		if w.Remaining != nil && ratio(*w.Remaining).Sign() < 0 {
			zero := Decimal("0")
			w.Remaining = &zero
		}
		if w.Limit != nil || w.Used != nil {
			windows = append(windows, w)
		}
	}
	result.Windows = windows
	result.ExpiresAt = stringAt(sub["expires_at"])
	if hasSub {
		remaining, ok := decimal(raw["remaining"])
		noCaps := sub["daily_limit_usd"] == nil && sub["weekly_limit_usd"] == nil && sub["monthly_limit_usd"] == nil
		if ok && ratio(remaining).Cmp(big.NewRat(-1, 1)) == 0 && noCaps {
			result.Unlimited = true
		} else if ok {
			result.SubscriptionRemaining = &remaining
		}
	}
	for i, item := range rates {
		if i >= 32 {
			break
		}
		record := object(item)
		period := stringAt(firstNonNil(record["period"], record["window"]))
		window := parseWindow(period, record, currency)
		if window.ID == "" {
			window.ID = fmt.Sprintf("rate-%d", i+1)
		}
		if window.Limit != nil || window.Used != nil || window.Remaining != nil {
			result.Rates = append(result.Rates, window)
		}
	}
	if len(result.Wallets) == 0 && result.Quota == nil && len(result.Rates) == 0 && !hasSub &&
		result.Available == nil && result.Plan == "" && result.Status == "" {
		return nil, ErrFormat
	}
	return result, nil
}

func parseWindow(name string, raw map[string]any, currency any) Window {
	limit := decimalPtr(raw["limit"], raw["total"])
	used := decimalPtr(raw["used"], raw["usage"])
	remaining := decimalPtr(raw["remaining"])
	if remaining == nil {
		remaining = difference(limit, used)
	}
	return Window{
		ID: name, Currency: unit(raw["unit"], currency), Limit: limit, Used: used,
		Remaining: remaining, ResetsAt: stringAt(firstNonNil(raw["resets_at"], raw["reset_at"], raw["resetsAt"])),
	}
}

func firstNonNil(values ...any) any {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func parseDeepSeek(raw map[string]any) (*Result, error) {
	available, ok := raw["is_available"].(bool)
	items := array(raw["balance_infos"])
	if !ok || items == nil || len(items) > 32 {
		return nil, ErrFormat
	}
	result := &Result{Kind: "deepseek", Available: &available}
	for _, value := range items {
		item := object(value)
		currency := unit(item["currency"])
		total, valid := decimal(item["total_balance"])
		if !valid || currency == "" {
			return nil, ErrFormat
		}
		result.Wallets = append(result.Wallets, Wallet{
			Currency: currency, Total: total, Granted: decimalPtr(item["granted_balance"]),
			ToppedUp: decimalPtr(item["topped_up_balance"]),
		})
	}
	if len(result.Wallets) == 0 && available {
		return nil, ErrFormat
	}
	return result, nil
}
