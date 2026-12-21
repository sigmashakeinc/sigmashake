package rulesync

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/db"
)

func samePrompt(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func hasExceptions(row db.Rule) bool {
	e := row.ExceptionsJSON
	return e != nil && *e != "" && *e != "[]"
}

func sameGateFields(row, old db.Rule) bool {
	return old.Decision == row.Decision && old.Target == row.Target &&
		old.Severity == row.Severity && old.Message == row.Message &&
		samePrompt(old.Prompt, row.Prompt)
}

func gateRowSourceMigrated(row db.Rule, loadDirs []string, migrated map[string]bool) bool {
	if row.SourceFile == nil || *row.SourceFile == "" {
		return true
	}
	src := *row.SourceFile
	if underDirMode(src, FleetRulesRoot(), foldsCase) || TouchesFleetRootResolved(filepath.Dir(src)) {
		return false
	}
	srcDir := cleanDirKey(filepath.Dir(src))
	for _, dir := range loadDirs {
		if dir != "" && sameDirKey(srcDir, cleanDirKey(dir)) {
			return filepath.Base(src) == allowrule.GateFileName && migrated[fileKey(src)]
		}
	}
	return true
}

func sameDirKey(a, b string) bool {
	if foldsCase {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func rowHoldsGateText(row db.Rule, have []migGroup, text string) bool {
	old, err := RuleFromBlock(text, "")
	if err != nil || !sameGateFields(row, old) {
		return false
	}
	want, err := decodeMigGroups(old.Groups)
	return err == nil && reflect.DeepEqual(want, have)
}

func rewrittenGateRow(row db.Rule) (current db.Rule, ok bool, err error) {
	legacy := allowrule.LegacyGateBlocks(row.ID)
	if legacy == nil || hasExceptions(row) {
		return db.Rule{}, false, nil
	}
	have, err := decodeMigGroups(row.Groups)
	if err != nil {
		return db.Rule{}, false, nil
	}
	for _, text := range legacy {
		if !rowHoldsGateText(row, have, text) {
			continue
		}
		cur, _ := allowrule.CurrentGateBlock(row.ID)
		current, err = RuleFromBlock(cur, "")
		if err != nil {
			return db.Rule{}, false, fmt.Errorf("render %s: %w", row.ID, err)
		}
		return current, true, nil
	}
	return db.Rule{}, false, nil
}
