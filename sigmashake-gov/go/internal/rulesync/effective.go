package rulesync

import (
	"context"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/db"
)

func WithKernelFloor(ruleset []db.Rule) ([]db.Rule, error) {
	return kernelFloor(ruleset, false)
}

const LoadedKernelSuffix = "~loaded"

func WithKernelFloorKeepEnforcing(ruleset []db.Rule) ([]db.Rule, error) {
	return kernelFloor(ruleset, true)
}

func kernelFloor(ruleset []db.Rule, keepEnforcing bool) ([]db.Rule, error) {
	kernel, err := kernelRowsCopy()
	sealed := make(map[string]db.Rule, len(kernel))
	for _, kr := range kernel {
		sealed[kr.ID] = kr
	}
	out := make([]db.Rule, len(ruleset), len(ruleset)+2*len(kernel))
	copy(out, ruleset)
	seen := make(map[string]bool, len(kernel))
	var kept []db.Rule
	for i, r := range out {
		kr, isKernel := sealed[r.ID]
		if !isKernel {
			continue
		}
		seen[r.ID] = true
		if !kernelRowIntact(r, kr) {
			if keepEnforcing && kernelRowEnforces(r) {
				extra := r
				extra.ID = r.ID + LoadedKernelSuffix
				kept = append(kept, extra)
			}
			out[i] = kr
		}
	}
	out = append(out, kept...)
	for _, kr := range kernel {
		if !seen[kr.ID] {
			out = append(out, kr)
		}
	}
	return out, err
}

func kernelRowEnforces(r db.Rule) bool {
	return r.Enabled != 0 && r.Decision == "block"
}

func kernelRowIntact(row, sealed db.Rule) bool {
	if row.Enabled != sealed.Enabled || row.Priority != sealed.Priority {
		return false
	}
	if row.Decision != sealed.Decision || row.Target != sealed.Target {
		return false
	}
	if row.Groups != sealed.Groups {
		return false
	}
	return optText(row.Substitute) == optText(sealed.Substitute) &&
		optText(row.Context) == optText(sealed.Context) &&
		optJSON(row.ExceptionsJSON) == optJSON(sealed.ExceptionsJSON)
}

func optText(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func optJSON(p *string) string {
	switch v := strings.TrimSpace(optText(p)); v {
	case "[]", "null", "{}":
		return ""
	default:
		return v
	}
}

func loadScopeRules(scopeDirs []string) (fileRules []db.Rule, skipped, unread []string) {
	fileRules, l := loadScopeRulesKept(scopeDirs)
	return fileRules, l.skipped, l.unread
}

func loadScopeRulesKept(scopeDirs []string) ([]db.Rule, *rulesLoad) {
	var fileRules []db.Rule
	all := &rulesLoad{}
	for _, d := range scopeDirs {
		l := loadGatingRulesKept(d)
		//goperf:ignore GP003 each scope dir adds a variable number of rules, and a nil list is kept when no dir has a rule
		fileRules = append(fileRules, l.out...)
		all.skipped = append(all.skipped, l.skipped...)
		all.invalid = append(all.invalid, l.invalid...)
		all.addUnknown(l)
	}
	return fileRules, all
}

func scopeRowMismatch(rows, fileRules []db.Rule, scopeDirs []string) (id, why string) {
	byID := make(map[string]db.Rule, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	cleanDirs := cleanScopeDirs(scopeDirs)
	for _, fr := range fileRules {
		if RejectReason(fr) != "" {
			continue
		}
		row, ok := byID[fr.ID]
		if !ok {
			return fr.ID, "no row"
		}
		if !sourceUnderScope(row.SourceFile, cleanDirs) {
			src := "no source file"
			if row.SourceFile != nil && *row.SourceFile != "" {
				src = "source file " + *row.SourceFile
			}
			return fr.ID, src
		}
	}
	return "", ""
}

func EffectiveRules(database *db.DB, scopeDirs []string) (ruleset []db.Rule, notes []string) {
	if len(scopeDirs) == 0 {
		scopeDirs = DefaultScopeDirs()
	}
	ctx := context.Background()

	rows, stamps, dbReadable, notes := readEffectiveRows(ctx, database)

	load, notes := effectiveSettle(rows, stamps, dbReadable, scopeDirs, notes)
	if load.settled {
		ruleset = rows
	} else {
		ruleset, notes = effectivePlan(rows, load, scopeDirs, notes)
	}

	floored, kerr := WithKernelFloor(ruleset)
	if kerr != nil {
		notes = append(notes, "kernel parse: "+kerr.Error())
	}
	return floored, notes
}

func readEffectiveRows(ctx context.Context, database *db.DB) (rows []db.Rule, stamps map[string]string, dbReadable bool, notes []string) {
	if database == nil {
		notes = append(notes, "rules.db unavailable: file rules plus the sealed kernel rules")
		return rows, stamps, dbReadable, notes
	}
	recorded, serr := readScopeStamps(ctx, database)
	if listed, lerr := database.ListRules(ctx); lerr != nil {
		notes = append(notes, "rules.db unreadable: file rules plus the sealed kernel rules: "+lerr.Error())
	} else {
		rows = listed
		dbReadable = true
		if serr != nil {
			notes = append(notes, "reconcile record unreadable, treating the rule files as changed: "+serr.Error())
			recorded = nil
		}
		stamps = recorded
	}
	return rows, stamps, dbReadable, notes
}

type effectiveLoad struct {
	fileRules []db.Rule
	scope     *rulesLoad
	skipped   []string
	unread    []string
	loaded    bool
	settled   bool
}

func effectiveSettle(rows []db.Rule, stamps map[string]string, dbReadable bool, scopeDirs []string, notes []string) (effectiveLoad, []string) {
	var load effectiveLoad
	if !dbReadable || !scopesSettled(stamps, scopeDirs) {
		return load, notes
	}
	load.fileRules, load.scope = loadScopeRulesKept(scopeDirs)
	load.skipped, load.unread = load.scope.skipped, load.scope.unread
	load.loaded = true
	if len(load.skipped) == 0 && len(load.unread) == 0 {
		if id, why := scopeRowMismatch(rows, load.fileRules, scopeDirs); id != "" {
			notes = append(notes, "rules.db row for "+id+" is not this scope's ("+why+"): planning the reconcile in memory")
		} else {
			load.settled = true
		}
	}
	return load, notes
}

func effectivePlan(rows []db.Rule, load effectiveLoad, scopeDirs []string, notes []string) ([]db.Rule, []string) {
	if !load.loaded {
		load.fileRules, load.scope = loadScopeRulesKept(scopeDirs)
		load.skipped, load.unread = load.scope.skipped, load.scope.unread
	}
	notes = append(notes, load.skipped...)
	for _, msg := range load.unread {
		notes = append(notes, "rule file unreadable: "+msg)
	}
	plan := PlanReconcile(rows, load.fileRules, scopeDirs, PlanOptions{
		KeepSources: load.scope.keep,
		KeepRuleIDs: load.scope.keepIDs,
	})
	for _, msg := range plan.Rejected {
		notes = append(notes, "ignored file rule "+msg)
	}
	notes = append(notes, plan.Warnings...)
	return plan.Effective, notes
}
