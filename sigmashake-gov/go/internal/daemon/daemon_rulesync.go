package daemon

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/sigmashakeinc/ssg-go/internal/rulewatch"
)

const rulesApplyDebounce = 250 * time.Millisecond

func (d *Daemon) applyRulesFromDisk(reason string) {
	if d == nil || d.database == nil {
		return
	}
	d.rulesApplyMu.Lock()
	defer d.rulesApplyMu.Unlock()
	d.migrateAllowlistRules(reason)
	res, err := rulesync.ReconcileScoped(d.database, rulesync.DefaultLoadDirs(), rulesync.DefaultPruneScope(), rulesync.Options{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "daemon: rules auto-apply (%s): %v\n", reason, err)
		return
	}
	d.rulesApplyAt.Store(time.Now().UnixNano())
	if len(res.Warnings) > 0 {
		for _, w := range res.Warnings {
			fmt.Fprintf(os.Stderr, "daemon: rules auto-apply (%s): %s\n", reason, w)
		}
	}
}

func (d *Daemon) onRulesDiskChange() {
	now := time.Now().UnixNano()
	last := d.rulesApplyAt.Load()
	if now-last < int64(rulesApplyDebounce) {
		return
	}
	d.applyRulesFromDisk("watch")
	d.forceReload()
}

var allowMigrationSkipLogged sync.Map

func (d *Daemon) migrateAllowlistRules(reason string) {
	res, err := rulesync.MigrateAllowlist(context.Background(), d.database, config.Path("rules"), rulesync.DefaultScopeDirs()...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daemon: allowlist migration (%s): %v\n", reason, err)
	}
	for _, why := range res.Skipped {
		if _, seen := allowMigrationSkipLogged.LoadOrStore(why, true); !seen {
			fmt.Fprintf(os.Stderr, "daemon: allowlist migration (%s): skipped, %s\n", reason, why)
		}
	}
	if len(res.IDs) > 0 {
		fmt.Fprintf(os.Stderr, "daemon: allowlist migration (%s): rewrote %d saved allow and gate rules to the current text (%d file blocks, %d DB rows)\n",
			reason, len(res.IDs), res.Files, res.Rows)
	}
}

func (d *Daemon) startRulesAutoApply() {
	if d == nil || d.database == nil {
		return
	}
	dirs := rulesync.DefaultScopeDirs()
	onChange := d.onRulesDiskChange

	p := rulewatch.NewMtimePoller(dirs, rulewatch.DefaultPollInterval)
	p.Start(onChange)
	d.rulesMtimePoller = p

	projectDir := rulesync.ProjectRulesDir()
	if st, err := os.Stat(projectDir); err == nil && st.IsDir() {
		if w, werr := rulewatch.New(projectDir); werr == nil {
			w.Start(onChange)
			d.rulesFSWatcher = w
		}
	}
}

func (d *Daemon) stopRulesAutoApply() {
	if d == nil {
		return
	}
	if d.rulesMtimePoller != nil {
		d.rulesMtimePoller.Stop()
		d.rulesMtimePoller = nil
	}
	if d.rulesFSWatcher != nil {
		d.rulesFSWatcher.Stop()
		d.rulesFSWatcher = nil
	}
}
