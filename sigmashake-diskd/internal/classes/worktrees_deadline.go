package classes

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/proc"
)

type WtDeadline struct {
	DeleteAt     time.Time
	Rule         string
	KeptReason   string
	ArchiveFirst bool
}

type WtFacts struct {
	Now                    time.Time
	Newest                 time.Time
	Rule                   string
	Dirt                   bool
	LandedAge, UnlandedAge time.Duration
	Kind                   string
	Hold                   string
}

func (p wtPolicy) minIdle(rule string) time.Duration {
	if rule == "" {
		return p.unlanded
	}
	return p.landed
}

func WtDeadlineOf(f WtFacts) WtDeadline {
	switch {
	case f.Hold != "":
		return WtDeadline{KeptReason: f.Hold}
	case f.Newest.IsZero():
		return WtDeadline{KeptReason: "the idle time of the worktree is unknown"}
	}
	wait := wtPolicy{landed: f.LandedAge, unlanded: f.UnlandedAge, kind: f.Kind}.minIdle(f.Rule)
	at := f.Newest.Add(wait)
	if at.Before(f.Now) {
		at = f.Now
	}
	return WtDeadline{DeleteAt: at, Rule: wtDeadlineRule(f, wait), ArchiveFirst: f.Rule == ""}
}

func wtDeadlineRule(f WtFacts, wait time.Duration) string {
	after := "removed after " + wtHours(wait) + " idle"
	if wait <= 0 {
		after = "removed with no idle time"
	}
	var text string
	switch {
	case f.Rule == "":
		text = "not landed: archived, then " + after
	case f.Dirt:
		text = "landed, dirt covered by the proof (" + f.Rule + "): " + after
	default:
		text = "landed and clean: " + after
	}
	if f.Kind != "" {
		text += " (" + f.Kind + ")"
	}
	return text
}

func wtHours(d time.Duration) string {
	if d%time.Hour == 0 {
		return fmt.Sprintf("%d h", int64(d/time.Hour))
	}
	return d.String()
}

type wtAssess struct {
	cand   *wtCand
	pol    wtPolicy
	newest time.Time
	why    string
	fatal  error
}

func (t *wtTick) assess(ctx context.Context, e wtEntry, fresh bool) wtAssess {
	if why := t.evaluateScreen(ctx, e); why != "" {
		return wtAssess{why: why}
	}
	a := wtAssess{pol: t.policy(ctx, e)}
	if why, fatal := t.assessBusy(e.path, fresh); fatal != nil || why != "" {
		a.why, a.fatal = why, fatal
		return a
	}
	l, rule, dirt, why := t.assessLook(ctx, e.path)
	if why != "" {
		a.why = why
		return a
	}
	a.newest = l.newest
	a.cand = &wtCand{path: e.path, head: l.head, branch: e.branch, rule: rule, dirt: dirt, kind: a.pol.kind, admin: l.admin,
		newest: l.key, idle: max(t.o.Now.Sub(l.newest), 0), minIdle: a.pol.minIdle(rule), busySkipped: wtProbeRenames}
	return a
}

func (t *wtTick) assessBusy(path string, fresh bool) (why string, fatal error) {
	if wtProbeRenames {
		return "", nil
	}
	if fresh {
		return t.busyNow(path)
	}
	return t.busy(path)
}

func (t *wtTick) assessLook(ctx context.Context, path string) (l wtLook, rule string, dirt bool, why string) {
	l, why = t.evaluateLook(ctx, path, 0)
	if why != "" {
		return l, "", false, why
	}
	if l.st == nil {
		return l, "", false, "the status of the worktree is not known"
	}
	if rule, _, dirt, why = t.classify(ctx, path, l.st); why != "" {
		return l, "", false, why
	}
	if why = t.evaluateGuards(ctx, path, rule, dirt); why != "" {
		return l, "", false, why
	}
	return l, rule, dirt, t.archiveBlocked(ctx, path, rule, l.st)
}

func (t *wtTick) archiveBlocked(ctx context.Context, path, rule string, st *wtStatus) string {
	if rule != "" || !st.dirty() {
		return ""
	}
	for _, rel := range st.untracked {
		if strings.HasSuffix(rel, "/") {
			return wtNestedRepoWhy
		}
	}
	return t.snapshotSize(ctx, path)
}

type wtMemo struct {
	res WtCmdResult
	err error
}

func wtMemoRunner(run WtRunner) WtRunner {
	var mu sync.Mutex
	seen := map[string]wtMemo{}
	return func(ctx context.Context, dir, name string, args ...string) (WtCmdResult, error) {
		if name != "git" {
			return run(ctx, dir, name, args...)
		}
		extra, _ := ctx.Value(wtEnvKey{}).([]string)
		key := strings.Join(append([]string{dir, name, strings.Join(extra, "\x01")}, args...), "\x00")
		mu.Lock()
		m, ok := seen[key]
		mu.Unlock()
		if ok {
			return m.res, m.err
		}
		res, err := run(ctx, dir, name, args...)
		if err == nil && ctx.Err() == nil {
			mu.Lock()
			seen[key] = wtMemo{res: res}
			mu.Unlock()
		}
		return res, err
	}
}

func (t *wtTick) deadline(ctx context.Context, e wtEntry) WtDeadline {
	a := t.assess(ctx, e, false)
	f := WtFacts{Now: t.o.Now, Newest: a.newest, LandedAge: a.pol.landed, UnlandedAge: a.pol.unlanded, Kind: a.pol.kind, Hold: a.why}
	if a.fatal != nil {
		f.Hold = a.fatal.Error()
	}
	if a.cand != nil {
		f.Rule, f.Dirt = a.cand.rule, a.cand.dirt
	}
	return WtDeadlineOf(f)
}

func (t *wtTick) holdWhy(path string) string {
	for _, h := range t.o.Holds {
		if wtHoldCovers(path, h) {
			if h.Reason == "" {
				return "held by the caller: " + h.Path
			}
			return h.Reason
		}
	}
	return ""
}

func wtHoldCovers(tree string, h core.Hold) bool {
	if !filepath.IsAbs(h.Path) {
		return false
	}
	for _, root := range proc.Roots(tree) {
		root = wtHoldNorm(root)
		prefix := root
		if !strings.HasSuffix(prefix, string(filepath.Separator)) {
			prefix += string(filepath.Separator)
		}
		for _, p := range proc.Roots(h.Path) {
			p = wtHoldNorm(p)
			if p == root || strings.HasPrefix(p, prefix) {
				return true
			}
		}
	}
	return false
}

func wtHoldNorm(p string) string {
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		p = strings.ToLower(p)
	}
	return p
}

const wtSeatFile = ".wt-seat.json"

func wtSeatWhy(path, branch string) string {
	data, err := os.ReadFile(filepath.Join(path, wtSeatFile))
	switch {
	case err != nil && wtMissing(err):
		return ""
	case err != nil:
		return "wt cannot read the seat profile, so it refuses to remove the worktree: " + err.Error()
	}
	var p struct {
		Branch string `json:"branch"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return "the seat profile is not valid JSON, so wt refuses to remove the worktree"
	}
	if p.Branch != branch {
		on := fmt.Sprintf("is on branch %q", branch)
		if branch == "" {
			on = "has a detached HEAD"
		}
		return fmt.Sprintf("wt refuses to remove a seat worktree whose profile names branch %q while the worktree %s: switch it to that branch first", p.Branch, on)
	}
	return ""
}
