package usage

import (
	"regexp"
	"strings"
)

const PricingAsOf = "2026-10-08"

const PricingSourceURL = "https://platform.claude.com/docs/en/about-claude/pricing"

const pricingRevision = "2026-12-21.1"

type Price struct {
	Input        float64
	Output       float64
	CacheWrite5m float64
	CacheWrite1h float64
	CacheRead    float64
	Verified     bool
	LongAbove    int64
	Long         *Price
}

var haiku55Long = Price{Input: 0.50, Output: 2.50, CacheWrite5m: 0.625, CacheWrite1h: 1, CacheRead: 0.05, Verified: true}

var priceTable = map[string]Price{
	"claude-opus-5-5":   {Input: 4, Output: 20, CacheWrite5m: 5, CacheWrite1h: 8, CacheRead: 0.20, Verified: true},
	"claude-opus-5-6":   {Input: 4, Output: 20, CacheWrite5m: 5, CacheWrite1h: 8, CacheRead: 0.20, Verified: true},
	"claude-sonnet-5-5": {Input: 2, Output: 10, CacheWrite5m: 2.50, CacheWrite1h: 4, CacheRead: 0.10, Verified: true},
	"claude-haiku-5-5": {
		Input: 0.10, Output: 0.50, CacheWrite5m: 0.125, CacheWrite1h: 0.20, CacheRead: 0.01, Verified: true,
		LongAbove: 100_000, Long: &haiku55Long,
	},
	"claude-fable-5-1": {Input: 10, Output: 50, CacheWrite5m: 12.50, CacheWrite1h: 20, CacheRead: 0.25, Verified: true},

	"claude-fable-5":    {Input: 10, Output: 50, CacheWrite5m: 12.5, CacheWrite1h: 20, CacheRead: 1},
	"claude-opus-5":     {Input: 5, Output: 25, CacheWrite5m: 6.25, CacheWrite1h: 10, CacheRead: 0.5},
	"claude-opus-4":     {Input: 15, Output: 75, CacheWrite5m: 18.75, CacheWrite1h: 30, CacheRead: 1.5},
	"claude-opus-3":     {Input: 15, Output: 75, CacheWrite5m: 18.75, CacheWrite1h: 30, CacheRead: 1.5},
	"claude-3-opus":     {Input: 15, Output: 75, CacheWrite5m: 18.75, CacheWrite1h: 30, CacheRead: 1.5},
	"claude-sonnet-5":   {Input: 2, Output: 10, CacheWrite5m: 2.5, CacheWrite1h: 4, CacheRead: 0.2},
	"claude-sonnet-4":   {Input: 3, Output: 15, CacheWrite5m: 3.75, CacheWrite1h: 6, CacheRead: 0.3},
	"claude-3-7-sonnet": {Input: 3, Output: 15, CacheWrite5m: 3.75, CacheWrite1h: 6, CacheRead: 0.3},
	"claude-3-5-sonnet": {Input: 3, Output: 15, CacheWrite5m: 3.75, CacheWrite1h: 6, CacheRead: 0.3},
	"claude-haiku-4":    {Input: 1, Output: 5, CacheWrite5m: 1.25, CacheWrite1h: 2, CacheRead: 0.1},
	"claude-haiku-5": {
		Input: 0.1, Output: 0.5, CacheWrite5m: 0.125, CacheWrite1h: 0.2, CacheRead: 0.01,
		LongAbove: 100_000, Long: &Price{Input: 0.5, Output: 2.5, CacheWrite5m: 0.625, CacheWrite1h: 1, CacheRead: 0.05},
	},
	"claude-3-5-haiku": {Input: 0.8, Output: 4, CacheWrite5m: 1, CacheWrite1h: 1.6, CacheRead: 0.08},
	"claude-3-haiku":   {Input: 0.25, Output: 1.25, CacheWrite5m: 0.3, CacheWrite1h: 0.5, CacheRead: 0.03},
}

var (
	bracketSuffix = regexp.MustCompile(`\[[^\]]*\]$`)
	dateSuffix    = regexp.MustCompile(`[-@]\d{8}$`)
	bedrockSuffix = regexp.MustCompile(`-v\d+:\d+$`)
)

func normalizeModel(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	m = bracketSuffix.ReplaceAllString(m, "")
	m = bedrockSuffix.ReplaceAllString(m, "")
	m = dateSuffix.ReplaceAllString(m, "")
	if i := strings.Index(m, "claude-"); i > 0 {
		m = m[i:]
	}
	if m == "" {
		return "unknown"
	}
	return m
}

func lookupPrice(model string) (Price, bool) {
	if p, ok := priceTable[model]; ok {
		return p, true
	}
	best := ""
	for key := range priceTable {
		if len(key) > len(best) && strings.HasPrefix(model, key+"-") {
			best = key
		}
	}
	if best == "" {
		return Price{}, false
	}
	return priceTable[best], true
}

func modelFamily(model string) string {
	switch {
	case !strings.HasPrefix(model, "claude-"):
		return "other"
	case strings.Contains(model, "opus"):
		return "opus"
	case strings.Contains(model, "sonnet"):
		return "sonnet"
	case strings.Contains(model, "haiku"):
		return "haiku"
	}
	return "other"
}

func costFor(model string, t Tokens) (float64, bool) {
	p, ok := lookupPrice(model)
	if !ok {
		return 0, false
	}
	if p.Long != nil && t.Context() > p.LongAbove {
		p = *p.Long
	}
	usd := float64(t.Input)*p.Input +
		float64(t.Output)*p.Output +
		float64(t.CacheRead)*p.CacheRead +
		float64(t.CacheWrite5m)*p.CacheWrite5m +
		float64(t.CacheWrite1h)*p.CacheWrite1h
	return usd / 1e6, true
}
