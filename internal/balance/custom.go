package balance

import (
	"strconv"
	"strings"
)

func parseCustom(raw map[string]any, cfg CustomConfig) (*Result, error) {
	remaining, hasRemaining := pathValue(raw, cfg.RemainingPath)
	limit, hasLimit := pathValue(raw, cfg.LimitPath)
	used, hasUsed := pathValue(raw, cfg.UsedPath)
	if cfg.RemainingPath != "" && (!hasRemaining || decimalPtr(remaining) == nil) ||
		cfg.LimitPath != "" && (!hasLimit || decimalPtr(limit) == nil) ||
		cfg.UsedPath != "" && (!hasUsed || decimalPtr(used) == nil) {
		return nil, ErrFormat
	}
	currency := unit(cfg.Currency)
	if cfg.CurrencyPath != "" {
		value, found := pathValue(raw, cfg.CurrencyPath)
		if mapped := unit(value); found && mapped != "" {
			currency = mapped
		} else if currency == "" {
			return nil, ErrFormat
		}
	}
	quantity := decimalPtr(remaining)
	limitValue, usedValue := decimalPtr(limit), decimalPtr(used)
	if quantity == nil {
		quantity = difference(limitValue, usedValue)
	}
	if quantity == nil {
		return nil, ErrFormat
	}
	multiplier := Decimal("1")
	if cfg.Multiplier != "" {
		multiplier, _ = decimal(cfg.Multiplier)
	}
	quantity = scaled(quantity, multiplier)
	kind := "custom_wallet"
	if cfg.ResultKind == "quota" {
		kind = "custom_quota"
	}
	result := &Result{Kind: kind}
	if cfg.ResultKind == "wallet" {
		result.Wallets = []Wallet{{Currency: currency, Total: *quantity}}
	} else {
		window := Window{ID: "quota", Currency: currency, Limit: scaled(limitValue, multiplier), Used: scaled(usedValue, multiplier), Remaining: quantity}
		result.Quota = &window
	}
	if cfg.LowThreshold != "" {
		threshold, ok := decimal(cfg.LowThreshold)
		if ok {
			result.Low = ratio(*quantity).Cmp(ratio(threshold)) <= 0
		}
	}
	return result, nil
}

func validJSONPath(path string) bool {
	if len(path) > 256 {
		return false
	}
	for _, segment := range strings.Split(path, ".") {
		if segment == "" || segment == "__proto__" || segment == "constructor" || segment == "prototype" {
			return false
		}
		for _, r := range segment {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-') {
				return false
			}
		}
	}
	return true
}

func pathValue(root map[string]any, path string) (any, bool) {
	if path == "" || !validJSONPath(path) {
		return nil, false
	}
	var current any = root
	for _, segment := range strings.Split(path, ".") {
		switch value := current.(type) {
		case map[string]any:
			next, ok := value[segment]
			if !ok {
				return nil, false
			}
			current = next
		case []any:
			index, err := strconv.Atoi(segment)
			if err != nil || index < 0 || index >= len(value) {
				return nil, false
			}
			current = value[index]
		default:
			return nil, false
		}
	}
	return current, true
}
