package rulechain

import (
	"encoding/json"
	"fmt"

	"github.com/sigmashakeinc/ssg-go/internal/nfaregex"
)

func UnsafePatternMessage(ruleID, operator, pattern string) string {
	problem := nfaregex.Problem(pattern)
	if problem == "" {
		return ""
	}
	return unsafePatternText(ruleID, operator, pattern, problem)
}

func unsafePatternText(ruleID, operator, pattern, problem string) string {
	return fmt.Sprintf(
		"rule %q: %s pattern %q rejected by the native regex engine: %s (the rule would fail secure: a block rule always fires on it, an allow rule never fires)",
		ruleID, operator, truncatePattern(pattern), problem)
}

func UnsafePatternMessagesFromGroupsJSON(ruleID, groupsJSON string) []string {
	var groups []struct {
		Conditions []struct {
			Operator string `json:"operator"`
			Value    string `json:"value"`
			Data     *struct {
				Op string `json:"op"`
			} `json:"data"`
		} `json:"conditions"`
	}
	if err := json.Unmarshal([]byte(groupsJSON), &groups); err != nil {
		return nil
	}
	var out []string
	for _, g := range groups {
		for _, c := range g.Conditions {
			op := c.Operator
			if op == "MAP" && c.Data != nil {
				op = c.Data.Op
			}
			if op != "REGEX" && op != "LINE_REGEX" {
				continue
			}
			if msg := UnsafePatternMessage(ruleID, op, c.Value); msg != "" {
				out = append(out, msg)
			}
		}
	}
	return out
}
