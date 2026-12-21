package cli

import (
	"fmt"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

func invalidRulesFor(cwd string) []*rules.RuleError {
	projectDir := findRulesDir(cwd)
	return rulesync.ScanInvalid(rulesync.PolicyUserRulesDir(), projectDir)
}

func bundleInvalidRules(dir string, files []bundleFile) string {
	lines := make([]string, 0, len(files))
	for _, f := range files {
		bad, _, _ := rulechain.Diagnose(f.Content, dir+"/"+f.Name)
		for _, e := range bad {
			lines = append(lines, e.Error())
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "the bundle holds an invalid rule, nothing was written\n  " + strings.Join(lines, "\n  ")
}

func invalidRulesNote(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%d invalid rule(s) skipped — run ssg lint for details", n)
}
