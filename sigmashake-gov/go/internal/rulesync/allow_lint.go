package rulesync

import (
	"fmt"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

type FileRuleRow struct {
	Rule db.Rule
	Line int
}

func LoadRulesTextRows(src []byte, path string) ([]FileRuleRow, error) {
	parsed, err := rules.ParseRulesText(string(src), path)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	out := make([]FileRuleRow, 0, len(parsed))
	for _, pr := range parsed {
		if pr.Ambient {
			continue
		}
		r, derr := parsedToDB(pr)
		if derr != nil {
			return nil, fmt.Errorf("rule %q in %s: %w", pr.ID, path, derr)
		}
		out = append(out, FileRuleRow{Rule: r, Line: pr.StartLine})
	}
	return out, nil
}

func IgnoredFileAllowReason(r db.Rule) string {
	if !allowClassRule(r) {
		return ""
	}
	return RejectReason(r)
}

func IgnoredFileAllowWord(r db.Rule) string {
	if isAllowDecision(r.Decision) || rules.GroupsHaveBranchDecision(r.Groups, "allow") {
		return "ALLOW"
	}
	return "ALLOW or FORCE"
}

func allowClassRule(r db.Rule) bool {
	return isAllowDecision(r.Decision) || rules.GroupsHaveAllowClassBranch(r.Groups)
}

func isAllowDecision(decision string) bool {
	return strings.ToLower(strings.TrimSpace(decision)) == "allow"
}
