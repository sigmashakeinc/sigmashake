package rulechain

import (
	"fmt"
	"strings"
)

type Gap struct {
	Fact   StackFact
	Reason string
}

var riskActionableKinds = map[string]bool{
	"risky_dependency": true,
	"framework":        true,
	"package_manager":  true,
}

type riskMapping struct {
	Kind  string
	Value string
	Build func(f StackFact) CandidateRule
}

var riskTable = []riskMapping{
	{
		Kind: "risky_dependency", Value: "postinstall-script",
		Build: func(f StackFact) CandidateRule {
			return CandidateRule{
				ID: "ask-postinstall-script-edits", Priority: 80, Severity: "warning",
				Decision: "ASK", Target: "write",
				Conditions: [][]Condition{{
					{Field: "path", Operator: "EQUALS", Value: "package.json"},
					{Field: "content", Operator: "CONTAINS", Value: `"postinstall"`},
				}},
				Message: "package.json defines a postinstall script — a common supply-chain attack vector.",
				Prompt:  "This project already runs a postinstall script. Confirm the change to package.json's postinstall entry is expected.",
				Reason:  factReason(f),
			}
		},
	},
	{
		Kind: "package_manager", Value: "npm",
		Build: func(f StackFact) CandidateRule {
			return lockfileGuardRule(f, "package-lock.json")
		},
	},
	{
		Kind: "package_manager", Value: "pnpm",
		Build: func(f StackFact) CandidateRule {
			return lockfileGuardRule(f, "pnpm-lock.yaml")
		},
	},
	{
		Kind: "package_manager", Value: "yarn",
		Build: func(f StackFact) CandidateRule {
			return lockfileGuardRule(f, "yarn.lock")
		},
	},
	{
		Kind: "package_manager", Value: "bun",
		Build: func(f StackFact) CandidateRule {
			return lockfileGuardRule(f, "bun.lock")
		},
	},
	{
		Kind: "package_manager", Value: "pip",
		Build: func(f StackFact) CandidateRule {
			return CandidateRule{
				ID: "ask-pip-install", Priority: 70, Severity: "warning",
				Decision: "ASK", Target: "execution",
				Conditions: [][]Condition{{{Field: "command", Operator: "CONTAINS", Value: "pip install"}}},
				Message:    "Installing a Python package directly changes the dependency surface outside requirements.txt/pyproject.toml.",
				Prompt:     "Confirm this pip install is expected and its dependency file will be updated to match.",
				Reason:     factReason(f),
			}
		},
	},
	{
		Kind: "risky_dependency", Value: "curl-pipe-sh",
		Build: func(f StackFact) CandidateRule {
			return CandidateRule{
				ID: "ask-dockerfile-curl-pipe-sh", Priority: 85, Severity: "error",
				Decision: "ASK", Target: "write",
				Conditions: [][]Condition{{
					{Field: "path", Operator: "ENDS_WITH", Value: "Dockerfile"},
					{Field: "content", Operator: "CONTAINS", Value: "curl"},
					{Field: "content", Operator: "CONTAINS", Value: "| sh"},
				}},
				Message: "Dockerfile pipes a remote fetch directly into a shell — an unpinned, unverified script execution.",
				Prompt:  "Confirm this curl|sh (or wget|sh) step is expected and the upstream script is pinned/verified.",
				Reason:  factReason(f),
			}
		},
	},
	{
		Kind: "risky_dependency", Value: "runs-as-root",
		Build: func(f StackFact) CandidateRule {
			return CandidateRule{
				ID: "ask-dockerfile-root-user", Priority: 75, Severity: "warning",
				Decision: "ASK", Target: "write",
				Conditions: [][]Condition{{{Field: "path", Operator: "ENDS_WITH", Value: "Dockerfile"}}},
				Message:    "Dockerfile has no non-root USER directive — the container runs as root by default.",
				Prompt:     "Confirm this image is expected to run as root, or add a USER directive.",
				Reason:     factReason(f),
			}
		},
	},
}

func lockfileGuardRule(f StackFact, lockfile string) CandidateRule {
	id := "no-hand-edit-" + strings.ReplaceAll(lockfile, ".", "-")
	return CandidateRule{
		ID: id, Priority: 90, Severity: "error",
		Decision: "DENY", Target: "write",
		Conditions: [][]Condition{{{Field: "path", Operator: "ENDS_WITH", Value: lockfile}}},
		Message:    fmt.Sprintf("Do not hand-edit %s — let %s manage it via install.", lockfile, f.Value),
		Reason:     factReason(f),
	}
}

func factReason(f StackFact) string {
	return fmt.Sprintf("stack fact: %s=%s (from %s)", f.Kind, f.Value, f.Source)
}

func lookupRiskMapping(f StackFact) (func(StackFact) CandidateRule, bool) {
	for _, m := range riskTable {
		if m.Kind == f.Kind && m.Value == f.Value {
			return m.Build, true
		}
	}
	return nil, false
}

func MapRiskSurface(facts []StackFact) ([]CandidateRule, []Gap) {
	var candidates []CandidateRule
	var gaps []Gap
	seenRuleIDs := map[string]bool{}

	for _, f := range facts {
		if build, ok := lookupRiskMapping(f); ok {
			rule := build(f)
			if seenRuleIDs[rule.ID] {
				continue
			}
			seenRuleIDs[rule.ID] = true
			candidates = append(candidates, rule)
			continue
		}
		if riskActionableKinds[f.Kind] {
			gaps = append(gaps, Gap{
				Fact:   f,
				Reason: fmt.Sprintf("no built-in guardrail template for %s=%s", f.Kind, f.Value),
			})
		}
	}
	return candidates, gaps
}
