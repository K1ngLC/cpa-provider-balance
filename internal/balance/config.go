package balance

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	MaxProviders    = 1000
	AdapterSub2API  = "sub2api"
	AdapterDeepSeek = "deepseek"
	AdapterNewAPI   = "newapi"
	AdapterCustom   = "custom"

	defaultManagementOrigin = "http://127.0.0.1:8317"
	managementOriginEnv     = "CPA_BALANCE_MANAGEMENT_ORIGIN"
)

type General struct {
	IntervalMinutes  int   `json:"intervalMinutes" yaml:"intervalMinutes"`
	TimeoutSeconds   int   `json:"timeoutSeconds" yaml:"timeoutSeconds"`
	Concurrency      int   `json:"concurrency" yaml:"concurrency"`
	MergeSameBaseURL *bool `json:"mergeSameBaseUrl" yaml:"mergeSameBaseUrl"`
}

type NotificationSettings struct {
	Method        string  `json:"method" yaml:"method"`
	Threshold     Decimal `json:"threshold" yaml:"threshold"`
	MaxPerEpisode int     `json:"maxPerEpisode" yaml:"maxPerEpisode"`
	Subject       string  `json:"subject" yaml:"subject"`
	Body          string  `json:"body" yaml:"body"`
}

type EmailSettings struct {
	Server    string `json:"server" yaml:"server"`
	Port      int    `json:"port" yaml:"port"`
	Username  string `json:"username" yaml:"username"`
	Password  string `json:"-" yaml:"password,omitempty"`
	Recipient string `json:"recipient" yaml:"recipient"`
	Sender    string `json:"sender" yaml:"sender"`
	Security  string `json:"security" yaml:"security"`
}

type ProviderConfig struct {
	Alias           string        `json:"alias,omitempty" yaml:"alias,omitempty"`
	Enabled         bool          `json:"enabled" yaml:"enabled"`
	Adapter         string        `json:"adapter,omitempty" yaml:"adapter,omitempty"`
	KeyRef          string        `json:"keyRef,omitempty" yaml:"keyRef,omitempty"`
	KeyEnv          string        `json:"keyEnv,omitempty" yaml:"keyEnv,omitempty"`
	Endpoint        string        `json:"endpoint,omitempty" yaml:"endpoint,omitempty"`
	IntervalMinutes int           `json:"intervalMinutes,omitempty" yaml:"intervalMinutes,omitempty"`
	Custom          *CustomConfig `json:"custom,omitempty" yaml:"custom,omitempty"`
	// NewAPI 使用独立的用户级安全令牌。JSON 序列化时始终排除令牌，避免出现在管理响应。
	NewAPIUserID string `json:"newApiUserId,omitempty" yaml:"newApiUserId,omitempty"`
	NewAPIToken  string `json:"-" yaml:"newApiToken,omitempty"`
}

type ProviderInput struct {
	ProviderConfig
	NewAPIToken *string `json:"newApiToken,omitempty"`
}

type CustomConfig struct {
	Method        string            `json:"method" yaml:"method"`
	Auth          string            `json:"auth" yaml:"auth"`
	AuthHeader    string            `json:"authHeader,omitempty" yaml:"authHeader,omitempty"`
	Headers       map[string]string `json:"headers,omitempty" yaml:"headers,omitempty"`
	Body          string            `json:"body,omitempty" yaml:"body,omitempty"`
	ResultKind    string            `json:"resultKind" yaml:"resultKind"`
	RemainingPath string            `json:"remainingPath,omitempty" yaml:"remainingPath,omitempty"`
	LimitPath     string            `json:"limitPath,omitempty" yaml:"limitPath,omitempty"`
	UsedPath      string            `json:"usedPath,omitempty" yaml:"usedPath,omitempty"`
	CurrencyPath  string            `json:"currencyPath,omitempty" yaml:"currencyPath,omitempty"`
	Currency      string            `json:"currency,omitempty" yaml:"currency,omitempty"`
	Multiplier    string            `json:"multiplier,omitempty" yaml:"multiplier,omitempty"`
	LowThreshold  string            `json:"lowThreshold,omitempty" yaml:"lowThreshold,omitempty"`
}

type Settings struct {
	General       General                   `json:"general" yaml:"general"`
	Notifications NotificationSettings      `json:"notifications" yaml:"notifications"`
	Email         EmailSettings             `json:"email" yaml:"email"`
	Providers     map[string]ProviderConfig `json:"providers" yaml:"providers"`

	managementOrigin string
}

var refPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
var envPattern = regexp.MustCompile(`^CPA_BALANCE_KEY_[A-Z0-9_]{1,64}$`)
var newAPITokenPattern = regexp.MustCompile(`^[!-~]+$`)
var safeHeader = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9-]{0,79}$")

func defaults(g General) General {
	if g.IntervalMinutes == 0 {
		g.IntervalMinutes = 30
	}
	if g.TimeoutSeconds == 0 {
		g.TimeoutSeconds = 10
	}
	if g.Concurrency == 0 {
		g.Concurrency = 3
	}
	merge := mergeSameBaseURL(g)
	g.MergeSameBaseURL = &merge
	return g
}

func mergeSameBaseURL(g General) bool {
	return g.MergeSameBaseURL == nil || *g.MergeSameBaseURL
}

func defaultNotifications(n NotificationSettings) NotificationSettings {
	if n.Method == "" {
		n.Method = "off"
	}
	if n.Threshold == "" {
		n.Threshold = "10"
	}
	if n.MaxPerEpisode == 0 {
		n.MaxPerEpisode = 1
	}
	if n.Subject == "" {
		n.Subject = "供应商余额提醒：[name]"
	}
	if n.Body == "" {
		n.Body = "[name]（[url]）当前余额为 [amount]，已达到通知阈值。"
	}
	return n
}

func defaultEmail(e EmailSettings) EmailSettings {
	if e.Port == 0 {
		e.Port = 587
	}
	if e.Security == "" {
		e.Security = "starttls"
	}
	return e
}

func ValidateGeneral(g General) error {
	if g.IntervalMinutes < 1 || g.IntervalMinutes > 1440 {
		return errors.New("刷新间隔必须在 1 至 1440 分钟之间")
	}
	if g.TimeoutSeconds < 2 || g.TimeoutSeconds > 20 {
		return errors.New("超时必须在 2 至 20 秒之间")
	}
	if g.Concurrency < 1 || g.Concurrency > 8 {
		return errors.New("查询并发数必须在 1 至 8 之间")
	}
	return nil
}

func LoadSettings(data []byte) (Settings, error) {
	var root struct {
		Balance          Settings `yaml:"balance"`
		ManagementOrigin string   `yaml:"management-origin"`
	}
	if len(data) > 512<<10 {
		return Settings{}, errors.New("余额插件配置超过大小限制")
	}
	if len(bytes.TrimSpace(data)) != 0 && yaml.Unmarshal(data, &root) != nil {
		return Settings{}, errors.New("余额插件配置无法解析")
	}
	s := root.Balance
	s.managementOrigin = strings.TrimSpace(root.ManagementOrigin)
	if s.managementOrigin == "" {
		s.managementOrigin = strings.TrimSpace(os.Getenv(managementOriginEnv))
	}
	s.General = defaults(s.General)
	s.Notifications = defaultNotifications(s.Notifications)
	s.Email = defaultEmail(s.Email)
	if err := ValidateGeneral(s.General); err != nil {
		return Settings{}, err
	}
	if s.Providers == nil {
		s.Providers = make(map[string]ProviderConfig)
	}
	if len(s.Providers) > MaxProviders {
		return Settings{}, errors.New("供应商设置超过数量限制")
	}
	if err := ValidateNotifications(s.Notifications); err != nil {
		return Settings{}, err
	}
	if s.Email != defaultEmail(EmailSettings{}) || s.Notifications.Method == "email" {
		if err := validateEmail(s.Email, s.Notifications.Method == "email"); err != nil {
			return Settings{}, err
		}
	}
	for id, config := range s.Providers {
		if !refPattern.MatchString(id) {
			return Settings{}, errors.New("存在无效的供应商标识")
		}
		if err := validateConfigFields(config); err != nil {
			return Settings{}, err
		}
	}
	return s, nil
}

func validateConfigFields(cfg ProviderConfig) error {
	if len([]rune(cfg.Alias)) > 72 || strings.ContainsAny(cfg.Alias, "\t\r\n") ||
		(cfg.KeyRef != "" && !refPattern.MatchString(cfg.KeyRef)) ||
		(cfg.KeyEnv != "" && !envPattern.MatchString(cfg.KeyEnv)) ||
		(cfg.KeyRef != "" && cfg.KeyEnv != "") {
		return errors.New("供应商名称或查询凭证引用无效")
	}
	if cfg.Adapter != AdapterNewAPI && (cfg.NewAPIUserID != "" || cfg.NewAPIToken != "") {
		return errors.New("仅 NewAPI 适配器支持用户 ID 和安全令牌")
	}
	if cfg.IntervalMinutes < 0 || cfg.IntervalMinutes > 1440 {
		return errors.New("刷新间隔必须在 1 至 1440 分钟之间，0 表示继承全局设置")
	}
	if len(cfg.Endpoint) > 2000 || strings.ContainsAny(cfg.Endpoint, "\t\r\n") {
		return errors.New("查询 URL 无效")
	}
	switch cfg.Adapter {
	case "":
		if cfg.Enabled || cfg.Endpoint != "" || cfg.Custom != nil {
			return errors.New("请手动选择查询适配器")
		}
	case AdapterSub2API:
		if cfg.Custom != nil {
			return errors.New("Sub2API 无需自定义解析配置")
		}
	case AdapterDeepSeek:
		if cfg.Custom != nil || cfg.Endpoint != "" {
			return errors.New("DeepSeek 使用官方固定余额接口")
		}
	case AdapterNewAPI:
		if cfg.Custom != nil || cfg.KeyRef != "" || cfg.KeyEnv != "" {
			return errors.New("NewAPI 仅使用独立安全令牌")
		}
		userID, err := strconv.ParseUint(cfg.NewAPIUserID, 10, 63)
		if err != nil || userID == 0 || strconv.FormatUint(userID, 10) != cfg.NewAPIUserID {
			return errors.New("请填写有效的 NewAPI 用户 ID")
		}
		if len(cfg.NewAPIToken) > 4096 || (cfg.NewAPIToken != "" && !newAPITokenPattern.MatchString(cfg.NewAPIToken)) {
			return errors.New("请只填写 NewAPI 安全令牌，不要包含空格或 Bearer 前缀")
		}
		if cfg.Enabled && cfg.NewAPIToken == "" {
			return errors.New("请填写 NewAPI 安全令牌")
		}
	case AdapterCustom:
		if cfg.Custom == nil || cfg.Endpoint == "" {
			return errors.New("请填写自定义查询 URL 和解析配置")
		}
		return validateCustom(*cfg.Custom)
	default:
		return errors.New("未知的查询适配器")
	}
	return nil
}

func validateCustom(c CustomConfig) error {
	if c.Method != http.MethodGet && c.Method != http.MethodPost {
		return errors.New("自定义查询仅支持 GET 和 POST")
	}
	switch c.Auth {
	case "bearer", "api-key", "none":
		if c.AuthHeader != "" {
			return errors.New("仅自定义请求头鉴权可指定鉴权头名称")
		}
	case "header":
		if !safeHeader.MatchString(c.AuthHeader) || reservedHeader(c.AuthHeader) {
			return errors.New("自定义鉴权头名称无效或为保留名称")
		}
	default:
		return errors.New("请选择有效的鉴权方式")
	}
	if len(c.Headers) > 12 || len(c.Body) > 8192 {
		return errors.New("自定义请求头或请求体超过大小限制")
	}
	seen := make(map[string]bool, len(c.Headers))
	for k, v := range c.Headers {
		lower := strings.ToLower(k)
		if seen[lower] || !safeHeader.MatchString(k) || reservedHeader(k) ||
			strings.EqualFold(k, c.AuthHeader) || isCredentialHeader(k) ||
			len(v) > 512 || strings.ContainsAny(v, "\x00\r\n") {
			return errors.New("部分静态请求头无效，请将凭证配置在鉴权设置中")
		}
		seen[lower] = true
	}
	if c.Body != "" && (c.Method != http.MethodPost || !json.Valid([]byte(c.Body))) {
		return errors.New("仅 POST 支持 JSON 请求体")
	}
	if c.ResultKind != "wallet" && c.ResultKind != "quota" {
		return errors.New("请选择钱包余额或 Key 限额")
	}
	for _, path := range []string{c.RemainingPath, c.LimitPath, c.UsedPath, c.CurrencyPath} {
		if path != "" && !validJSONPath(path) {
			return errors.New("字段路径格式无效")
		}
	}
	if c.RemainingPath == "" && (c.LimitPath == "" || c.UsedPath == "") {
		return errors.New("请指定余额字段，或同时指定总额度与已用额度")
	}
	if (c.Currency == "" && c.CurrencyPath == "") || (c.Currency != "" && unit(c.Currency) == "") {
		return errors.New("请指定有效币种或币种字段")
	}
	if c.Multiplier != "" {
		if d, ok := decimal(c.Multiplier); !ok || ratio(d).Sign() <= 0 {
			return errors.New("金额换算系数必须大于 0")
		}
	}
	if c.LowThreshold != "" {
		if _, ok := decimal(c.LowThreshold); !ok {
			return errors.New("低余额阈值必须是十进制数")
		}
	}
	return nil
}

func reservedHeader(name string) bool {
	canonical := strings.ToLower(name)
	switch canonical {
	case "host", "connection", "content-length", "transfer-encoding", "upgrade", "te",
		"trailer", "cookie", "set-cookie", "proxy-authorization", "proxy-connection", "x-management-key",
		"expect", "keep-alive", "origin", "referer", "accept-encoding", "forwarded":
		return true
	}
	return strings.HasPrefix(canonical, "sec-") || strings.HasPrefix(canonical, "x-forwarded-")
}

func isCredentialHeader(name string) bool {
	n := strings.ToLower(name)
	return strings.Contains(n, "auth") || strings.Contains(n, "key") ||
		strings.Contains(n, "pass") || strings.Contains(n, "token") || strings.Contains(n, "secret")
}

func selectKey(p Provider, cfg ProviderConfig) (string, error) {
	if cfg.Adapter == AdapterNewAPI {
		if cfg.NewAPIToken == "" {
			return "", errors.New("找不到 NewAPI 安全令牌，请在供应商设置中填写")
		}
		return cfg.NewAPIToken, nil
	}
	if cfg.Adapter == AdapterCustom && cfg.Custom != nil && cfg.Custom.Auth == "none" {
		return "", nil
	}
	if cfg.KeyEnv != "" {
		key := strings.TrimSpace(os.Getenv(cfg.KeyEnv))
		if key == "" || strings.ContainsAny(key, "\x00\r\n") {
			return "", errors.New("查询凭证环境变量未配置或格式无效")
		}
		return key, nil
	}
	for _, candidate := range p.Keys {
		if !candidate.Disabled && candidate.secret != "" && (cfg.KeyRef == "" || cfg.KeyRef == candidate.Ref) {
			return candidate.secret, nil
		}
	}
	return "", errors.New("找不到可用的查询凭证，请重新选择 Key 或设置独立环境变量")
}

func ValidateProvider(p Provider, cfg ProviderConfig) error {
	if err := validateConfigFields(cfg); err != nil {
		return err
	}
	if cfg.Adapter == "" {
		return nil
	}
	if _, err := endpointFor(p, cfg); err != nil {
		return err
	}
	if cfg.Enabled {
		_, err := selectKey(p, cfg)
		return err
	}
	return nil
}
