package balance

import (
	"encoding/json"
	"errors"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Decimal string

var decimalPattern = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]{1,2})?$`)
var currencyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_-]{1,11}$`)

func decimal(value any) (Decimal, bool) {
	var s string
	switch n := value.(type) {
	case string:
		s = strings.TrimSpace(n)
	case json.Number:
		s = string(n)
	default:
		return "", false
	}
	if len(s) > 72 || !decimalPattern.MatchString(s) {
		return "", false
	}
	i := strings.IndexAny(s, "eE")
	if i >= 0 {
		exponent, _ := strconv.Atoi(s[i+1:])
		if exponent < -32 || exponent > 32 {
			return "", false
		}
		mantissa := s[:i]
		num, scale := decimalParts(mantissa)
		scale -= exponent
		if scale < 0 {
			num.Mul(num, tenTo(-scale))
			scale = 0
		}
		return Decimal(new(big.Rat).SetFrac(num, tenTo(scale)).FloatString(scale)), true
	}
	return Decimal(s), true
}

func fractionDigits(s string) int {
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return len(s) - i - 1
	}
	return 0
}

func decimalPtr(values ...any) *Decimal {
	for _, v := range values {
		if d, ok := decimal(v); ok {
			return &d
		}
	}
	return nil
}

func decimalParts(s string) (*big.Int, int) {
	whole, fraction, _ := strings.Cut(s, ".")
	out, _ := new(big.Int).SetString(whole+fraction, 10)
	return out, len(fraction)
}

func tenTo(power int) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(power)), nil)
}

func ratio(d Decimal) *big.Rat {
	num, scale := decimalParts(string(d))
	return new(big.Rat).SetFrac(num, tenTo(scale))
}

func difference(total, used *Decimal) *Decimal {
	if total == nil || used == nil {
		return nil
	}
	places := max(fractionDigits(string(*total)), fractionDigits(string(*used)))
	d := Decimal(new(big.Rat).Sub(ratio(*total), ratio(*used)).FloatString(places))
	return &d
}

func scaled(value *Decimal, by Decimal) *Decimal {
	if value == nil || by == "" || by == "1" {
		return value
	}
	places := fractionDigits(string(*value)) + fractionDigits(string(by))
	d := Decimal(new(big.Rat).Mul(ratio(*value), ratio(by)).FloatString(places))
	return &d
}

func unit(values ...any) string {
	for _, v := range values {
		s, _ := v.(string)
		s = strings.ToUpper(strings.TrimSpace(s))
		if currencyPattern.MatchString(s) {
			return s
		}
	}
	return ""
}

type Wallet struct {
	Currency string   `json:"currency"`
	Total    Decimal  `json:"total"`
	Granted  *Decimal `json:"granted,omitempty"`
	ToppedUp *Decimal `json:"toppedUp,omitempty"`
}

type Window struct {
	ID        string   `json:"id"`
	Currency  string   `json:"currency,omitempty"`
	Limit     *Decimal `json:"limit,omitempty"`
	Used      *Decimal `json:"used,omitempty"`
	Remaining *Decimal `json:"remaining,omitempty"`
	ResetsAt  string   `json:"resetsAt,omitempty"`
}

type AccountUsage struct {
	Currency     string  `json:"currency"`
	Used         Decimal `json:"used"`
	RequestCount string  `json:"requestCount"`
}

type Result struct {
	Kind                  string        `json:"kind"`
	Wallets               []Wallet      `json:"wallets,omitempty"`
	Quota                 *Window       `json:"quota,omitempty"`
	Windows               []Window      `json:"windows,omitempty"`
	Rates                 []Window      `json:"rates,omitempty"`
	Available             *bool         `json:"available,omitempty"`
	Plan                  string        `json:"plan,omitempty"`
	Status                string        `json:"status,omitempty"`
	ExpiresAt             string        `json:"expiresAt,omitempty"`
	SubscriptionRemaining *Decimal      `json:"subscriptionRemaining,omitempty"`
	Usage                 *AccountUsage `json:"usage,omitempty"`
	Unlimited             bool          `json:"unlimited,omitempty"`
	Low                   bool          `json:"low,omitempty"`
}

type State struct {
	Status    string     `json:"status"`
	Result    *Result    `json:"result,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	NextAt    *time.Time `json:"nextAt,omitempty"`
	Error     string     `json:"error,omitempty"`
}

var (
	ErrMissingProvider = errors.New("该供应商已不在 CPA 的 API Key 配置中")
	ErrNotConfigured   = errors.New("请先保存并启用余额查询设置")
	ErrBusy            = errors.New("查询任务已在运行或并发已满")
	ErrCooldown        = errors.New("请至少间隔 5 秒再发起查询")
	ErrClosed          = errors.New("插件正在停止")
	ErrFormat          = errors.New("查询接口响应格式不符合配置")
)
