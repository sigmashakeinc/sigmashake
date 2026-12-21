package cli

import (
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

func loadGatingDBRules(rulesDir string, verbose bool) []db.Rule {
	return rulesync.LoadGatingRules(rulesDir, verbose)
}

func parsedRuleToDBRule(pr rules.ParsedRule) (db.Rule, error) {
	groupsJSON, err := pr.GroupsJSON()
	if err != nil {
		return db.Rule{}, err
	}
	enabled := 0
	if pr.Enabled {
		enabled = 1
	}
	r := db.Rule{
		ID:       pr.ID,
		Priority: pr.Priority,
		Severity: pr.Severity,
		Decision: pr.Decision,
		Target:   pr.Target,
		Groups:   groupsJSON,
		Message:  pr.Message,
		Enabled:  enabled,
	}
	if pr.Prompt != "" {
		v := pr.Prompt
		r.Prompt = &v
	}
	if pr.Substitute != "" {
		v := pr.Substitute
		r.Substitute = &v
	}
	if pr.Context != "" {
		v := pr.Context
		r.Context = &v
	}
	if pr.SourceFile != "" {
		v := pr.SourceFile
		r.SourceFile = &v
	}
	if pr.Category != "" {
		v := pr.Category
		r.Category = &v
	}
	if len(pr.Tags) > 0 {
		if tagsJSON, terr := rules.MarshalStringArray(pr.Tags); terr == nil {
			r.Tags = &tagsJSON
		}
	}
	return r, nil
}
