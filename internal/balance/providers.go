package balance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type Group struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
	Disabled bool   `json:"disabled,omitempty"`
}

type KeyOption struct {
	Ref      string `json:"ref"`
	Label    string `json:"label"`
	Disabled bool   `json:"disabled,omitempty"`
	secret   string
}

type Provider struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	BaseURL string      `json:"baseUrl"`
	Groups  []Group     `json:"groups"`
	Keys    []KeyOption `json:"keys"`
}

type apiKeyGroup struct {
	Name     string `json:"name"`
	BaseURL  string `json:"base-url"`
	Disabled bool   `json:"disabled"`
	Keys     []struct {
		Key      string `json:"api-key"`
		Disabled bool   `json:"disabled"`
	} `json:"keys"`
}

// 部分原生 API Key 分组采用 CPA 内置的推理端点，补全它们仅用于分组。
var defaultBases = map[string]string{
	"claude":       "https://api.anthropic.com",
	"gemini":       "https://generativelanguage.googleapis.com",
	"interactions": "https://generativelanguage.googleapis.com",
	"meta":         "https://api.meta.ai/v1",
}

func id(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

func parseURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err == nil {
		parsed.Scheme = strings.ToLower(parsed.Scheme)
	}
	if err != nil || parsed.Opaque != "" || parsed.Hostname() == "" ||
		parsed.User != nil || parsed.Fragment != "" || strings.Contains(raw, "#") ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errors.New("URL 必须是完整的 HTTP 或 HTTPS 地址，且不能包含用户信息或片段")
	}
	return parsed, nil
}

func origin(u *url.URL) string {
	host, port := strings.ToLower(u.Hostname()), u.Port()
	host = strings.TrimSuffix(host, ".")
	if port == "" || (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		return u.Scheme + "://" + host
	}
	return u.Scheme + "://" + net.JoinHostPort(host, port)
}

func CanonicalBase(raw string) (string, error) {
	u, err := parseURL(raw)
	if err != nil {
		return "", err
	}
	if u.RawQuery != "" || u.ForceQuery {
		return "", errors.New("Base URL 不能包含查询参数")
	}
	return origin(u) + strings.TrimRight(u.EscapedPath(), "/"), nil
}

func parseGroups(body []byte) (map[string][]apiKeyGroup, error) {
	// v8 的嵌套节点直接返回节点值，也兼容带 api-keys 键的对象。
	var nodes map[string]json.RawMessage
	if strings.TrimSpace(string(body)) == "null" {
		return map[string][]apiKeyGroup{}, nil
	}
	if json.Unmarshal(body, &nodes) != nil || nodes == nil {
		return nil, errors.New("CPA 返回的 API Key 配置不是对象")
	}
	if wrapped, ok := nodes["api-keys"]; ok {
		if string(wrapped) == "null" {
			return map[string][]apiKeyGroup{}, nil
		}
		body = wrapped
	}
	var groups map[string][]apiKeyGroup
	if json.Unmarshal(body, &groups) != nil || groups == nil {
		return nil, errors.New("CPA 返回的 API Key 分组格式不受支持，请确认使用 v8 管理接口")
	}
	return groups, nil
}

func ParseProviders(r io.Reader) ([]Provider, error) {
	return parseProviders(r, true)
}

func parseProviders(r io.Reader, merge bool) ([]Provider, error) {
	const capBytes = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(r, capBytes+1))
	if err != nil || len(raw) > capBytes {
		return nil, errors.New("无法读取 CPA 配置，或配置体积超过限制")
	}
	groups, err := parseGroups(raw)
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(groups))
	for category := range groups {
		names = append(names, category)
	}
	slices.Sort(names)
	rows := make([]Provider, 0)
	indices := make(map[string]int)
	duplicates := make(map[string]bool)
	groupCount, keyCount := 0, 0
	for _, category := range names {
		if strings.EqualFold(category, "oauth") || strings.EqualFold(category, "access") {
			continue
		}
		for groupIndex, record := range groups[category] {
			groupCount++
			keyCount += len(record.Keys)
			if groupCount > 4000 || keyCount > 12000 {
				return nil, errors.New("CPA API Key 分组或凭证超过数量限制")
			}
			name := strings.TrimSpace(record.Name)
			if name == "" && strings.TrimSpace(record.BaseURL) == "" && len(record.Keys) == 0 {
				continue
			}
			if name == "" {
				name = category
			}
			raw := record.BaseURL
			if strings.TrimSpace(raw) == "" {
				raw = defaultBases[strings.ToLower(category)]
			}
			base, _ := CanonicalBase(raw)
			key := base
			if key == "" {
				key = "missing\x00" + category + "\x00" + name + "\x00" + strconv.Itoa(groupIndex)
			}
			index, exists := indices[key]
			if exists && !merge {
				duplicates[key] = true
			}
			if !exists || !merge {
				index = len(rows)
				indices[key] = index
				rows = append(rows, Provider{ID: id("base", key), Name: name, BaseURL: base, Keys: []KeyOption{}})
			}
			if len(rows) > MaxProviders {
				return nil, errors.New("供应商超过数量限制")
			}
			row := &rows[index]
			row.Groups = append(row.Groups, Group{Provider: category, Name: name, Disabled: record.Disabled})
			for _, entry := range record.Keys {
				secret := strings.TrimSpace(entry.Key)
				if secret == "" || len(secret) > 4096 || strings.ContainsAny(secret, "\x00\r\n") {
					continue
				}
				disabled := record.Disabled || entry.Disabled
				// Key 引用在同一 Base URL 下稳定，对外仅暴露引用和序号。
				ref := id("key", row.ID, secret)
				ki := slices.IndexFunc(row.Keys, func(x KeyOption) bool { return x.Ref == ref })
				if ki < 0 {
					label := name + " · Key " + strconv.Itoa(len(row.Keys)+1)
					row.Keys = append(row.Keys, KeyOption{Ref: ref, Label: label, Disabled: disabled, secret: secret})
				} else if !disabled {
					row.Keys[ki].Disabled = false
				}
			}
		}
	}
	if len(duplicates) > 0 {
		assignGroupIDs(rows, duplicates)
	}
	return rows, nil
}

// 独占地址的供应商沿用原配置。仅拆分的分组需要独立标识，避免共用凭证。
func assignGroupIDs(rows []Provider, duplicates map[string]bool) {
	groupCounts := make(map[string]int)
	for i := range rows {
		row := &rows[i]
		if duplicates[row.BaseURL] {
			row.ID = id("group", row.BaseURL, row.Groups[0].Provider, row.Name)
			groupCounts[row.ID]++
		}
	}
	seen := make(map[string]int)
	for i := range rows {
		row := &rows[i]
		if groupCounts[row.ID] < 2 {
			continue
		}
		// 同名分组用排序后的 Key 引用区分，仅完全相同的记录需要顺序号。
		refs := make([]string, len(row.Keys))
		for j, key := range row.Keys {
			refs[j] = key.Ref
		}
		slices.Sort(refs)
		key := id(row.ID, strings.Join(refs, ","))
		row.ID = id(key, strconv.Itoa(seen[key]))
		seen[key]++
	}
}
