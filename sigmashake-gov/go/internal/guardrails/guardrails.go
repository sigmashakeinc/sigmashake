package guardrails

import (
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
)

type tier int

const (
	tierNone tier = iota
	tier0
	tier1
	tier2
)

func classify(r db.Rule) tier {
	switch {
	case hasPrefix(r.ID, "baseline-lockdown-"):
		return tier2
	case !hasPrefix(r.ID, "baseline-"):
		return tierNone
	case r.Severity == "error":
		return tier0
	case r.Severity == "warning":
		return tier1
	}
	return tierNone
}

func hasPrefix(s, p string) bool { return len(s) >= len(p) && s[:len(p)] == p }

func IsBaseline(r db.Rule) bool { return classify(r) != tierNone }

type target struct {
	decision    string
	setDecision bool
	enabled     int
}

func targetFor(level string, t tier) target {
	row, known := levelTargets[level]
	if !known {
		row = balancedTargets
	}
	if tg, ok := row[t]; ok {
		return tg
	}
	return target{"", false, 1}
}

var balancedTargets = map[tier]target{
	tier0: {"block", true, 1},
	tier1: {"ask", true, 1},
	tier2: {"", false, 0},
}

var levelTargets = map[string]map[tier]target{
	"monitor": {
		tier0: {"log", true, 1},
		tier1: {"log", true, 1},
		tier2: {"", false, 0},
	},
	"minimal": {
		tier0: {"block", true, 1},
		tier1: {"", false, 0},
		tier2: {"", false, 0},
	},
	"strict": {
		tier0: {"block", true, 1},
		tier1: {"block", true, 1},
		tier2: {"", false, 0},
	},
	"lockdown": {
		tier0: {"block", true, 1},
		tier1: {"block", true, 1},
		tier2: {"", false, 1},
	},
}

func transform(level string, r db.Rule) (db.Rule, bool) {
	t := classify(r)
	if t == tierNone {
		return r, false
	}
	tg := targetFor(level, t)
	changed := false
	if tg.setDecision && r.Decision != tg.decision {
		r.Decision = tg.decision
		changed = true
	}
	if r.Enabled != tg.enabled {
		r.Enabled = tg.enabled
		changed = true
	}
	return r, changed
}

func Transform(level string, r db.Rule) (db.Rule, bool) { return transform(level, r) }

func ApplyToRules(rules []db.Rule) []db.Rule {
	return ApplyLevelToRules(config.GuardrailsLevel(), rules)
}

func ApplyLevelToRules(level string, rules []db.Rule) []db.Rule {
	if level == "balanced" || level == "" {
		return rules
	}
	out := make([]db.Rule, len(rules))
	for i, r := range rules {
		nr, _ := transform(level, r)
		out[i] = nr
	}
	return out
}

func ActiveCounts(level string, rules []db.Rule) (deny, ask, logd, off int) {
	for _, r := range ApplyLevelToRules(level, rules) {
		if classify(r) == tierNone {
			continue
		}
		if r.Enabled == 0 {
			off++
			continue
		}
		switch r.Decision {
		case "block":
			deny++
		case "ask":
			ask++
		case "log":
			logd++
		}
	}
	return
}
