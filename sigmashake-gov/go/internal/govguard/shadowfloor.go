package govguard

import (
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

const NoFloor = 256

type ShadowFloor struct {
	Known  bool
	Strict int
	Ask    int
}

func NewShadowFloor() ShadowFloor {
	return ShadowFloor{Known: true, Strict: NoFloor, Ask: NoFloor}
}

func ClampPriority(p int) int {
	return max(0, min(p, 255))
}

func RuleDecisions(pr rules.ParsedRule) []string {
	decisions := []string{pr.Decision}
	for _, b := range pr.Branches {
		decisions = append(decisions, b.Decision)
	}
	return decisions
}

func (f *ShadowFloor) Lower(priority int, decisions []string) {
	p := ClampPriority(priority)
	for _, d := range decisions {
		switch strings.ToLower(strings.TrimSpace(d)) {
		case "log", "allow", "shadow":
		case "ask":
			f.Ask = min(f.Ask, p)
		default:
			f.Strict = min(f.Strict, p)
		}
	}
}

func (f *ShadowFloor) LowerRule(pr rules.ParsedRule) {
	if pr.Ambient || !pr.Enabled {
		return
	}
	f.Lower(pr.Priority, RuleDecisions(pr))
}

type Shadow struct {
	Unknown  bool
	Priority int
	Floor    int
}

func (f ShadowFloor) Check(dec string, p int) (Shadow, bool) {
	dec = strings.ToLower(strings.TrimSpace(dec))
	if dec == "block" || dec == "deny" {
		return Shadow{}, false
	}
	if !f.Known {
		return Shadow{Unknown: true}, true
	}
	floor := f.Strict
	if dec == "log" {
		floor = min(floor, f.Ask)
	}
	if p = ClampPriority(p); p >= floor {
		return Shadow{Priority: p, Floor: floor}, true
	}
	return Shadow{}, false
}

func (f ShadowFloor) Merge(o ShadowFloor) ShadowFloor {
	return ShadowFloor{Known: f.Known && o.Known, Strict: min(f.Strict, o.Strict), Ask: min(f.Ask, o.Ask)}
}
