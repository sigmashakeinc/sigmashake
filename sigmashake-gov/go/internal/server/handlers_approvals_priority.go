package server

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/guardrails"
)

const (
	approvalsAutopilotBasePriority = 80
	approvalsMaxRulePriority       = 255
	approvalsExactValueMaxBytes    = 2048
)

type approvalsAllowPlan struct {
	priority   int
	cond       autopilotCondition
	capability string
}

type approvalsGroupFields struct {
	Branch *struct {
		Decision string `json:"decision"`
		Target   string `json:"target"`
	} `json:"branch"`
}

func approvalsClampPriority(p int) int {
	if p < 0 {
		return 0
	}
	if p > approvalsMaxRulePriority {
		return approvalsMaxRulePriority
	}
	return p
}

func approvalsFindRule(rules []db.Rule, id string) (db.Rule, bool) {
	if id == "" {
		return db.Rule{}, false
	}
	for i := range rules {
		if rules[i].ID == id {
			return rules[i], true
		}
	}
	return db.Rule{}, false
}

func approvalsIsDenyDecision(decision string) bool {
	switch strings.ToLower(strings.TrimSpace(decision)) {
	case "block", "deny", "force":
		return true
	}
	return false
}

func approvalsParseGroups(groups string) ([]approvalsGroupFields, bool) {
	trimmed := strings.TrimSpace(groups)
	if trimmed == "" || trimmed == "null" {
		return nil, true
	}
	var parsed []approvalsGroupFields
	if json.Unmarshal([]byte(trimmed), &parsed) != nil {
		return nil, false
	}
	return parsed, true
}

func approvalsRuleIsDeny(rule db.Rule) bool {
	if approvalsIsDenyDecision(rule.Decision) {
		return true
	}
	groups, ok := approvalsParseGroups(rule.Groups)
	if !ok {
		return false
	}
	for _, g := range groups {
		if g.Branch != nil && approvalsIsDenyDecision(g.Branch.Decision) {
			return true
		}
	}
	return false
}

func approvalsTargetApplies(target, capability string) bool {
	if target == capability || target == "any" {
		return true
	}
	switch target {
	case "execution", "read", "write", "edit", "search", "agent", "network":
		return false
	}
	return true
}

func approvalsRuleDenyFloor(rule db.Rule, groups []approvalsGroupFields, capability string) (floor int, has bool) {
	priority := approvalsClampPriority(rule.Priority)
	if approvalsIsDenyDecision(rule.Decision) && approvalsTargetApplies(rule.Target, capability) {
		return priority, true
	}
	for _, g := range groups {
		if approvalsBranchDenies(g, rule.Target, capability) {
			return priority, true
		}
	}
	return 0, false
}

func approvalsBranchDenies(g approvalsGroupFields, ruleTarget, capability string) bool {
	if g.Branch == nil || !approvalsIsDenyDecision(g.Branch.Decision) {
		return false
	}
	target := g.Branch.Target
	if target == "" {
		target = ruleTarget
	}
	return approvalsTargetApplies(target, capability)
}

func approvalsDenyCap(rules []db.Rule, capability string) (limit int, bounded bool, ok bool) {
	lowest := approvalsMaxRulePriority + 1
	for _, rule := range rules {
		if rule.Enabled == 0 {
			continue
		}
		groups, parsed := approvalsParseGroups(rule.Groups)
		if !parsed {
			return 0, false, false
		}
		if floor, has := approvalsRuleDenyFloor(rule, groups, capability); has && floor < lowest {
			lowest = floor
		}
	}
	if lowest > approvalsMaxRulePriority {
		return approvalsMaxRulePriority, false, true
	}
	return lowest - 1, true, true
}

func autopilotExactCandidate(tc *approvalsToolCall) (cond autopilotCondition, capability string, ok bool) {
	input := tc.Input
	if input == nil {
		input = map[string]any{}
	}
	capability = autopilotToolCapabilityFor(tc.Tool)
	engineCap := goengine.ClassifyCapability(tc.Tool)
	switch {
	case capability == "execution" && engineCap == goengine.CapExecute:
		return autopilotCondition{field: "command", op: "EQUALS", value: autopilotInputString(input, "command", "cmd")}, capability, true
	case capability == "network" && engineCap == goengine.CapNetwork:
		return autopilotCondition{field: "url", op: "EQUALS", value: autopilotInputString(input, "url")}, capability, true
	}
	return autopilotCondition{}, "", false
}

func autopilotExactValueOK(v string) bool {
	if v == "" || v != strings.TrimSpace(v) || len(v) > approvalsExactValueMaxBytes || !utf8.ValidString(v) {
		return false
	}
	if strings.ContainsAny(v, `"\`) {
		return false
	}
	for _, c := range v {
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

func autopilotExactCondition(tc *approvalsToolCall) (cond autopilotCondition, capability string, ok bool) {
	cond, capability, ok = autopilotExactCandidate(tc)
	if !ok || !autopilotExactValueOK(cond.value) {
		return autopilotCondition{}, "", false
	}
	return cond, capability, true
}

func (r *Router) approvalsPlanRules(ctx context.Context) ([]db.Rule, bool) {
	if r.db == nil {
		return nil, false
	}
	stored, err := r.db.ListRules(ctx)
	if err != nil {
		return nil, false
	}
	return guardrails.ApplyToRules(stored), true
}

func approvalsRaisedPriority(rules []db.Rule, blockerID string) int {
	b, found := approvalsFindRule(rules, blockerID)
	if !found || approvalsRuleIsDeny(b) || guardrails.IsBaseline(b) {
		return approvalsAutopilotBasePriority
	}
	raised := approvalsClampPriority(b.Priority) + 1
	if raised > approvalsMaxRulePriority || raised <= approvalsAutopilotBasePriority {
		return approvalsAutopilotBasePriority
	}
	return raised
}

func (r *Router) approvalsAlwaysAllowPlan(ctx context.Context, p *PendingApproval) (approvalsAllowPlan, bool) {
	cond, capability, exact := autopilotExactCondition(&approvalsToolCall{Tool: p.Tool, Input: p.Input})
	if !exact {
		return approvalsAllowPlan{}, false
	}
	rules, loaded := r.approvalsPlanRules(ctx)
	if !loaded {
		return approvalsAllowPlan{}, false
	}
	priority := approvalsRaisedPriority(rules, p.RuleID)
	limit, bounded, ok := approvalsDenyCap(rules, capability)
	if !ok || (bounded && priority > limit) {
		return approvalsAllowPlan{}, false
	}
	return approvalsAllowPlan{priority: priority, cond: cond, capability: capability}, true
}
