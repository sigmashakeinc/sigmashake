package server

import (
	"encoding/json"
	"fmt"
	"strings"
)

type rulesExplainBranch struct {
	N          int      `json:"n"`
	Decision   string   `json:"decision"`
	Target     string   `json:"target"`
	Message    string   `json:"message,omitempty"`
	Conditions []string `json:"conditions"`
	Summary    string   `json:"summary"`
}

type rulesBranchCond struct {
	Field    string `json:"field"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
	Negate   bool   `json:"negate"`
	Data     *struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		Op   string `json:"op"`
	} `json:"data"`
}

func rulesBranchesFromGroups(groups string) []rulesExplainBranch {
	if !strings.Contains(groups, `"branch"`) {
		return nil
	}
	var parsed []struct {
		Conditions []rulesBranchCond `json:"conditions"`
		Branch     *struct {
			N        int    `json:"n"`
			Decision string `json:"decision"`
			Target   string `json:"target"`
			Message  string `json:"message"`
		} `json:"branch"`
	}
	if json.Unmarshal([]byte(groups), &parsed) != nil {
		return nil
	}
	var out []rulesExplainBranch
	index := map[int]int{}
	for _, g := range parsed {
		if g.Branch == nil {
			continue
		}
		i, seen := index[g.Branch.N]
		if !seen {
			i = len(out)
			index[g.Branch.N] = i
			out = append(out, rulesExplainBranch{
				N: g.Branch.N, Decision: g.Branch.Decision, Target: g.Branch.Target,
				Message: g.Branch.Message, Conditions: []string{},
			})
		}
		parts := make([]string, 0, len(g.Conditions))
		for _, c := range g.Conditions {
			parts = append(parts, rulesConditionText(c))
		}
		if len(parts) > 0 {
			out[i].Conditions = append(out[i].Conditions, strings.Join(parts, " AND "))
		}
	}
	for i := range out {
		out[i].Summary = rulesBranchSummary(out[i])
	}
	return out
}

func rulesConditionText(c rulesBranchCond) string {
	neg := ""
	if c.Negate {
		neg = "does NOT "
	}
	field := rulesFieldPhraseFor(c.Field)
	if c.Data != nil {
		switch c.Operator {
		case "IN":
			return fmt.Sprintf("%s %sis in the set %q", field, neg, c.Data.Name)
		case "HOST_IN":
			return fmt.Sprintf("%s %shas a host in the domain set %q", field, neg, c.Data.Name)
		case "UNDER":
			return fmt.Sprintf("%s %sis under a path of the prefix set %q", field, neg, c.Data.Name)
		case "MAP":
			op := rulesOpPhrase[c.Data.Op]
			if op == "" {
				op = c.Data.Op
			}
			return fmt.Sprintf("%s %smaps through %q to a value that %s %q", field, neg, c.Data.Name, op, c.Value)
		}
	}
	op := rulesOpPhrase[c.Operator]
	if op == "" {
		op = c.Operator
	}
	return field + " " + neg + op + ` "` + c.Value + `"`
}

func rulesBranchSummary(b rulesExplainBranch) string {
	verb := rulesDecisionVerb[b.Decision]
	if verb == "" {
		verb = b.Decision
	}
	target := rulesTargetPhrase[b.Target]
	if target == "" {
		target = b.Target
	}
	switch len(b.Conditions) {
	case 0:
		return fmt.Sprintf("Branch %d %s %s in every other case.", b.N, verb, target)
	case 1:
		return fmt.Sprintf("Branch %d %s %s when %s.", b.N, verb, target, b.Conditions[0])
	}
	return fmt.Sprintf("Branch %d %s %s when any of these match: %s.", b.N, verb, target,
		strings.Join(b.Conditions, "; OR "))
}

func rulesBranchesText(branches []rulesExplainBranch) string {
	parts := make([]string, 0, len(branches))
	for _, b := range branches {
		parts = append(parts, b.Summary)
	}
	return "This rule has " + fmt.Sprint(len(branches)) + " branches. The first branch that matches decides. " +
		strings.Join(parts, " ")
}

func rulesBranchHints(branches []rulesExplainBranch) []string {
	var hints []string
	seen := map[string]bool{}
	for _, b := range branches {
		if seen[b.Decision] {
			continue
		}
		seen[b.Decision] = true
		switch b.Decision {
		case "ask":
			hints = append(hints, fmt.Sprintf("Branch %d: you will be prompted each time it matches.", b.N))
		case "block":
			hints = append(hints, fmt.Sprintf("Branch %d: the tool call is rejected before it runs.", b.N))
		}
	}
	return hints
}
