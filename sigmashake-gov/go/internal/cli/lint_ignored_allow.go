package cli

import (
	"fmt"

	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

const lintCodeIgnoredAllow = "LINT_IGNORED_FILE_ALLOW"

func lintIgnoredAllow(path string, src []byte) (warns []string, diags []rulesync.InvalidRule) {
	rows, err := rulesync.LoadRulesTextRows(src, path)
	if err != nil {
		return nil, nil
	}
	for _, row := range rows {
		reason := rulesync.IgnoredFileAllowReason(row.Rule)
		if reason == "" {
			continue
		}
		id := row.Rule.ID
		word := rulesync.IgnoredFileAllowWord(row.Rule)
		hint := fmt.Sprintf("An %s in a rules file is ignored. Make this %s from the dashboard "+
			"(Rules page, set the decision of %s to %s) or remove it from the file.", word, word, id, word)
		if rulesync.IsKernelID(id) {
			hint = fmt.Sprintf("This rule id is part of the sealed kernel; an %s for it is never applied. "+
				"Remove it from the file.", word)
		}
		msg := fmt.Sprintf("%s:%d: rule %q is ignored: %s. %s", path, row.Line, id, reason, hint)
		warns = append(warns, msg)
		diags = append(diags, lintDiag(path, row.Line, id, lintCodeIgnoredAllow, "warning", msg, hint))
	}
	return warns, diags
}
