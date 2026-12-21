package ruleinbox

import (
	"path/filepath"
	"strings"
)

func planFor(cfg Config, scope *scopeIndex, row *Proposal, path string, content []byte,
	planSHA, target string, confirm bool) (planned, *Error) {
	opts := planOpts{}
	if row != nil {
		opts.skip = row.dropped
	}
	if target == "" {
		return buildPlanOpts(cfg, scope, path, content, 0, opts), nil
	}
	base := buildPlanOpts(cfg, scope, path, content, 0, opts)
	if base.prop.Status != StatusNeedsTarget {
		return planned{}, errf(CodeInvalid, "a target is valid only for a row that needs one")
	}
	if planSHA != base.prop.PlanSHA {
		return planned{}, errf(CodeStale, "the target candidates or the staged file changed since the list was read")
	}
	abs, ok := candidatePath(cfg, base, target)
	if !ok {
		return planned{}, errf(CodeInvalid, "target %q is not a candidate of this proposal", target)
	}
	if e := checkChosenTarget(cfg, abs); e != nil {
		return planned{}, e
	}
	opts.target = abs
	pl := buildPlanOpts(cfg, scope, path, content, 0, opts)
	pl.prop.PlanSHA = planSHA
	if e := chosenRevert(cfg, row, pl); e != nil && !confirm {
		return planned{}, e
	}
	return pl, nil
}

func chosenRevert(cfg Config, row *Proposal, pl planned) *Error {
	if row == nil {
		return nil
	}
	st := loadState(cfg.StateDir)
	ts := triageState{installed: st.Installed, restored: st.Restored, root: cfg.ProjectRoot}
	pos := len(cache.all)
	for i := range cache.all {
		if cache.all[i].ID == row.ID {
			pos = i
		}
	}
	self := &member{id: row.ID, idx: -1, order: row.ProposedAt, pos: pos}
	probe := Proposal{Blocks: pl.prop.Blocks}
	flagReverts(&probe, self, memberGroups(cache.all, ts)[pl.prop.Target])
	return revertError(&probe)
}

func candidatePath(cfg Config, base planned, name string) (string, bool) {
	for i, rel := range base.prop.TargetCandidates {
		if rel == name {
			return base.candidates[i], true
		}
	}
	return "", false
}

func checkChosenTarget(cfg Config, abs string) *Error {
	if !filepath.IsAbs(abs) || !strings.HasSuffix(abs, ".rules") {
		return errf(CodeInvalid, "the target is not an absolute .rules path")
	}
	under, resolved := underAnyChecked(abs, cfg.ScopeDirs)
	if !resolved || !under {
		return errf(CodeInvalid, "the target is outside the rules scope")
	}
	return nil
}
