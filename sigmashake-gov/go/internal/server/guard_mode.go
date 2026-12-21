package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/configguard"
)

func guardPresetForDomain(domain configguard.Domain) (presetID, ruleID string, ok bool) {
	switch domain {
	case configguard.DomainConfig:
		return "agent-config-integrity", "agent-config-integrity-prevent-write", true
	case configguard.DomainMemory:
		return "memory-integrity", "memory-integrity-prevent-write", true
	default:
		return "", "", false
	}
}

func (r *Router) wireGuardModeHooks() {
	hook := func(domain configguard.Domain, mode configguard.Mode) {
		r.applyGuardMode(context.Background(), domain, mode)
	}
	if r.configGuard != nil {
		r.configGuard.SetModeChangeHook(hook)
	}
	if r.memoryGuard != nil {
		r.memoryGuard.SetModeChangeHook(hook)
	}
}

func (r *Router) reassertGuardModeRules(ctx context.Context) {
	for _, g := range []*configguard.Watcher{r.configGuard, r.memoryGuard} {
		if g == nil {
			continue
		}
		r.guardModeMu.Lock()
		r.applyGuardModeLocked(ctx, g.Domain(), g.GetMode())
		r.guardModeMu.Unlock()
	}
}

func (r *Router) applyGuardMode(ctx context.Context, domain configguard.Domain, mode configguard.Mode) {
	r.guardModeMu.Lock()
	defer r.guardModeMu.Unlock()
	r.applyGuardModeLocked(ctx, domain, mode)
}

var guardRuleEdit = rulesSetEnabledChecked

func guardEditRule(rulePath, ruleID string, enabled bool) error {
	dir := filepath.Dir(rulePath)
	err := guardRuleEdit(dir, rulePath, ruleID, enabled)
	if errors.Is(err, allowrule.ErrLockTimeout) {
		err = guardRuleEdit(dir, rulePath, ruleID, enabled)
	}
	return err
}

func (r *Router) guardEnableRow(ctx context.Context, ruleID string) bool {
	sqlDB, ok := r.sqlDB()
	if !ok {
		return false
	}
	res, err := sqlDB.ExecContext(ctx, `UPDATE rules SET enabled = 1 WHERE id = ?`, ruleID)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

func (r *Router) guardSetEnabled(ctx context.Context, rulePath, ruleID string, enabled bool) (bool, error) {
	err := guardEditRule(rulePath, ruleID, enabled)
	if err == nil {
		r.rulesDBSetEnabled(ctx, ruleID, enabled)
		return true, nil
	}
	if enabled {
		active := r.guardEnableRow(ctx, ruleID)
		fmt.Fprintf(os.Stderr, "guard mode: enabling %q in %s failed (DB row active: %t): %v\n", ruleID, rulePath, active, err)
		return active, err
	}
	fmt.Fprintf(os.Stderr, "guard mode: disabling %q in %s failed, the DB row stays as it was: %v\n", ruleID, rulePath, err)
	return true, err
}

func (r *Router) guardModeFailure(domain configguard.Domain) string {
	r.guardModeMu.Lock()
	defer r.guardModeMu.Unlock()
	return r.guardModeErrs[domain]
}

func (r *Router) guardModeReport(domain configguard.Domain, mode configguard.Mode, err error, active bool) {
	if err == nil {
		delete(r.guardModeErrs, domain)
		return
	}
	text := "the guard rule change failed: " + err.Error()
	switch {
	case mode != configguard.ModePrevent:
		text += "; the rule stays as it was"
	case active:
		text += "; the guard is enforced from the database row until the next rule sync (a sync takes the rule file as the source)"
	default:
		text += "; the guard is not active: the database has no row for the rule"
	}
	if r.guardModeErrs == nil {
		r.guardModeErrs = map[configguard.Domain]string{}
	}
	r.guardModeErrs[domain] = text
	if r.hub != nil {
		r.hub.Broadcast("guard-mode-failed", map[string]any{"domain": string(domain), "mode": string(mode), "error": text})
	}
}

func (r *Router) applyGuardModeLocked(ctx context.Context, domain configguard.Domain, mode configguard.Mode) {
	presetID, ruleID, ok := guardPresetForDomain(domain)
	if !ok {
		return
	}
	preset, found := getStarterPreset(presetID)
	if !found {
		fmt.Fprintf(os.Stderr, "guard mode: prevent preset %q not in embed; no enforcement applied for domain %q\n", presetID, domain)
		var missing error
		if mode == configguard.ModePrevent {
			missing = fmt.Errorf("prevent preset %q is not in the embed", presetID)
		}
		r.guardModeReport(domain, mode, missing, false)
		return
	}

	installDir := r.rulesDir()
	rulePath := filepath.Join(installDir, preset.Filename)

	var editErr error
	active := true
	if mode == configguard.ModePrevent {
		active, editErr = r.guardPrevent(ctx, presetID, preset, installDir, ruleID)
	} else {
		if _, err := os.Stat(rulePath); err == nil {
			_, editErr = r.guardSetEnabled(ctx, rulePath, ruleID, false)
		} else {
			r.rulesDBSetEnabled(ctx, ruleID, false)
		}
	}
	r.guardModeReport(domain, mode, editErr, active)

	if r.hub != nil {
		r.hub.Broadcast("rules-changed", nil)
	}
}

func (r *Router) guardPrevent(ctx context.Context, presetID string, preset starterPreset, installDir, ruleID string) (bool, error) {
	rulePath := filepath.Join(installDir, preset.Filename)
	var installErr error
	if _, err := os.Stat(rulePath); err != nil {
		if _, _, iErr := r.installStarterPreset(ctx, presetID, preset, installDir); iErr != nil {
			fmt.Fprintf(os.Stderr, "guard mode: install prevent preset %q non-fatal: %v\n", presetID, iErr)
			installErr = fmt.Errorf("install the preset %q: %w", presetID, iErr)
		}
	}
	active, editErr := r.guardSetEnabled(ctx, rulePath, ruleID, true)
	switch {
	case installErr == nil:
		return active, editErr
	case editErr == nil:
		return active, installErr
	}
	return active, fmt.Errorf("%w; %v", installErr, editErr)
}
