package rulesync

import (
	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

const (
	CodeRuleConvert    = "RULE_CONVERT"
	CodeBundleInvalid  = "BUNDLE_INVALID"
	CodeFileUnreadable = "RULE_FILE_UNREADABLE"
)

const MaxInvalidKept = 500

func ScanInvalid(dirs ...string) []*rules.RuleError {
	var out []*rules.RuleError
	seen := map[string]bool{}
	for _, d := range dirs {
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, scanRulesDir(d, true).invalid...)
		_, _, _, _, bundleInvalid := loadFleetBundlesInvalid(d)
		out = append(out, bundleInvalid...)
	}
	if len(out) > MaxInvalidKept {
		out = out[:MaxInvalidKept]
	}
	return out
}

type InvalidRule struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Col      int    `json:"col"`
	RuleID   string `json:"ruleId"`
	Code     string `json:"code"`
	Message  string `json:"message"`
	Hint     string `json:"hint"`
	Severity string `json:"severity,omitempty"`
}

func InvalidRules(list []*rules.RuleError, rel func(file string) string) []InvalidRule {
	out := make([]InvalidRule, 0, len(list))
	for _, e := range list {
		file := e.File
		if rel != nil {
			if r := rel(file); r != "" {
				file = r
			}
		}
		out = append(out, InvalidRule{
			File: file, Line: e.Line, Col: e.Col, RuleID: e.RuleID,
			Code: e.Code, Message: e.Message, Hint: e.Hint,
		})
	}
	return out
}
