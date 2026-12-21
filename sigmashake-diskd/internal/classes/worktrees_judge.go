package classes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sigmashakeinc/diskd/internal/proc"
)

var (
	wtClaims   = boardLiveClaims
	wtTakeOpen = proc.TakeOpen
)

type wtVerdict struct {
	c     *wtCand
	why   string
	fatal error
}

func wtIdleWhy(age time.Duration) string {
	return fmt.Sprintf("changed in the last %s (newest of HEAD, index and dirty files)", age)
}

func wtSessionCwds(home string) ([]string, error) {
	var all []string
	for _, dir := range wtDataDirs(home) {
		cwds, err := wtManifestCwds(filepath.Join(dir, "terminal", "workspaces.json"))
		if err != nil {
			return nil, err
		}
		all = append(all, cwds...)
	}
	return all, nil
}

func wtDataDirs(home string) []string {
	dirs := []string{filepath.Join(home, ".sigmashake")}
	if d := os.Getenv("SIGMASHAKE_TEST_DIR"); d != "" {
		dirs = append(dirs, filepath.Join(d, ".sigmashake"))
	}
	if d := os.Getenv("SIGMASHAKE_HOME"); d != "" {
		if abs, err := filepath.Abs(d); err == nil {
			dirs = append(dirs, abs)
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(dirs)))
}

func wtManifestCwds(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if wtMissing(err) {
		data, err = os.ReadFile(path + ".bak")
		if wtMissing(err) {
			return nil, nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("read the terminal manifest: %w", err)
	}
	var mf struct {
		Version    int `json:"version"`
		Workspaces []struct {
			Sessions []struct {
				Cwd string `json:"cwd"`
			} `json:"sessions"`
		} `json:"workspaces"`
	}
	if err := json.Unmarshal(data, &mf); err != nil {
		return nil, fmt.Errorf("parse the terminal manifest: %w", err)
	}
	if mf.Version < 1 {
		return nil, fmt.Errorf("the terminal manifest has version %d, and diskd knows version 1 or later", mf.Version)
	}
	var cwds []string
	for _, ws := range mf.Workspaces {
		for _, s := range ws.Sessions {
			switch {
			case s.Cwd == "":
			case !filepath.IsAbs(s.Cwd):
				return nil, fmt.Errorf("the terminal manifest has a session cwd that is not absolute: %q", s.Cwd)
			default:
				cwds = append(cwds, s.Cwd)
			}
		}
	}
	return cwds, nil
}

func wtMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func (t *wtTick) loadLive(ctx context.Context) {
	t.liveOnce.Do(func() {
		if t.o.RunID != "" {
			t.claims, t.claimErr = wtRunClaims(ctx, t.o.Now, t.o.RunID)
		} else {
			t.claims, t.claimErr = wtClaims(ctx, t.o.Now)
		}
		var cwds []string
		cwds, t.cwdErr = wtSessionCwds(t.o.Home)
		for _, c := range cwds {
			t.cwdForms = append(t.cwdForms, proc.Roots(c))
		}
		t.units, t.unitsErr = wtActiveUnits(ctx)
	})
}

func (t *wtTick) liveWhy(ctx context.Context, path string) string {
	if why := t.holdWhy(path); why != "" {
		return why
	}
	t.loadLive(ctx)
	if t.cwdErr != nil {
		return "the SS Terminal sessions cannot be listed: " + t.cwdErr.Error()
	}
	if t.sessionInside(path) {
		return "an SS Terminal session has its cwd inside"
	}
	if t.claimErr == nil && claimNames(t.claims, filepath.Base(path)) {
		return "a live claim on the board names it"
	}
	if t.unitsErr != nil {
		return "the active systemd user units cannot be listed: " + t.unitsErr.Error()
	}
	if claimNames(t.units, filepath.Base(path)) {
		return "an active systemd user unit names it"
	}
	return ""
}

func (t *wtTick) sessionInside(path string) bool {
	for _, p := range proc.Roots(path) {
		for _, forms := range t.cwdForms {
			for _, c := range forms {
				if rel, err := filepath.Rel(p, c); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					return true
				}
			}
		}
	}
	return false
}

func (t *wtTick) ages(ctx context.Context) (landed, unlanded time.Duration) {
	t.loadLive(ctx)
	landed, unlanded = wtLandedAge, wtUnlandedAge
	if t.o.RunID != "" {
		landed, unlanded = 0, 0
	}
	if t.claimErr != nil {
		landed, unlanded = max(landed, srBlindAge), max(unlanded, srBlindAge)
	}
	return landed, unlanded
}

func (t *wtTick) snapInUse(dir string) (bool, error) {
	t.snapOnce.Do(func() { t.snap, t.snapErr = wtTakeOpen() })
	if t.snapErr != nil {
		return false, t.snapErr
	}
	return t.snap.Under(dir), nil
}

func (t *wtTick) freshInUse(dir string) (bool, error) {
	snap, err := wtTakeOpen()
	if err != nil {
		return false, err
	}
	return snap.Under(dir), nil
}

type wtLook struct {
	head, admin string
	commit      string
	key         time.Time
	newest      time.Time
	st          *wtStatus
}

func (t *wtTick) evaluate(ctx context.Context, e wtEntry) wtVerdict {
	if why := t.evaluateScreen(ctx, e); why != "" {
		return wtVerdict{why: why}
	}
	pol := t.policy(ctx, e)
	if v, stop := t.evaluateEarly(e, pol.landed); stop {
		return v
	}
	l, why := t.evaluateLook(ctx, e.path, pol.landed)
	if why != "" {
		return wtVerdict{why: why}
	}
	idle := t.o.Now.Sub(l.newest)
	rule, unlanded, dirt := "", "not landed (an earlier pass proved it)", false
	if l.st != nil {
		if rule, unlanded, dirt, why = t.classify(ctx, e.path, l.st); why != "" {
			return wtVerdict{why: why}
		}
	}
	if rule == "" && idle < pol.unlanded {
		t.cache.note(e.path, l.commit, l.head, l.key)
		return wtVerdict{why: fmt.Sprintf("%s, so the work is not landed, and the worktree is idle %s, under %s",
			unlanded, idle.Round(time.Hour), pol.unlanded)}
	}
	if why := t.evaluateGuards(ctx, e.path, rule, dirt); why != "" {
		return wtVerdict{why: why}
	}
	minIdle := pol.minIdle(rule)
	return wtVerdict{c: &wtCand{path: e.path, head: l.head, branch: e.branch, rule: rule, dirt: dirt, kind: pol.kind, admin: l.admin,
		newest: l.key, idle: idle, minIdle: minIdle, busySkipped: wtProbeRenames}}
}

func (t *wtTick) evaluateEarly(e wtEntry, landedAge time.Duration) (v wtVerdict, stop bool) {
	if admin := wtAdminDir(e.path); admin != "" {
		if n, err := wtAdminMtime(admin); err == nil && t.o.Now.Sub(n) < landedAge {
			return wtVerdict{why: wtIdleWhy(landedAge)}, true
		}
	}
	if !wtProbeRenames {
		if why, fatal := t.busy(e.path); fatal != nil || why != "" {
			return wtVerdict{why: why, fatal: fatal}, true
		}
	}
	return wtVerdict{}, false
}

func (t *wtTick) evaluateLook(ctx context.Context, path string, landedAge time.Duration) (l wtLook, why string) {
	l.head, l.admin, why = t.identify(ctx, path)
	if why != "" {
		return l, why
	}
	var err error
	if l.key, err = wtAdminMtime(l.admin); err != nil {
		return l, "mtime unreadable: " + err.Error()
	}
	l.newest = l.key
	if t.o.Now.Sub(l.key) < landedAge {
		return l, wtIdleWhy(landedAge)
	}
	if l.commit, _, why = t.origin(ctx); why != "" {
		return l, why
	}
	if t.cache.hit(path, l.commit, l.head, l.key) {
		return l, ""
	}
	if l.st, why = t.status(ctx, path); why != "" {
		return l, why
	}
	if l.newest, err = wtClock(path, l.key, l.st); err != nil {
		return l, "mtime unreadable: " + err.Error()
	}
	if t.o.Now.Sub(l.newest) < landedAge {
		return l, wtIdleWhy(landedAge)
	}
	return l, ""
}

func (t *wtTick) evaluateScreen(ctx context.Context, e wtEntry) string {
	if why := t.screen(e); why != "" {
		return why
	}
	if why := t.liveWhy(ctx, e.path); why != "" {
		return why
	}
	return wtSeatWhy(e.path, e.branch)
}

func (t *wtTick) evaluateGuards(ctx context.Context, path, rule string, dirt bool) string {
	if why := t.protectedIgnored(ctx, path); why != "" {
		return why
	}
	if rule == "" || dirt {
		return t.untrackedProtected(ctx, path)
	}
	return ""
}

func (t *wtTick) classify(ctx context.Context, path string, st *wtStatus) (rule, unlanded string, dirt bool, why string) {
	rule, why = t.landed(ctx, path)
	if why != "" {
		return "", "", false, why
	}
	if st.dirty() {
		return t.classifyDirty(ctx, path, st, rule)
	}
	if rule != "" {
		return rule, "", false, ""
	}
	rule, unlanded, why = t.classifyPatch(ctx, path)
	if rule != "" || why != "" {
		return rule, "", false, why
	}
	proof, why := t.landedDirt(ctx, path, st)
	if why != "" || proof != "" {
		return proof, "", false, why
	}
	return "", unlanded, false, ""
}

func (t *wtTick) classifyDirty(ctx context.Context, path string, st *wtStatus, rule string) (string, string, bool, string) {
	proof, why := t.landedDirt(ctx, path, st)
	switch {
	case why != "":
		return "", "", false, why
	case proof == "":
		return "", wtDirtyWhy, false, ""
	case rule == "":
		rule = proof
	}
	return rule, "", true, ""
}

func (t *wtTick) classifyPatch(ctx context.Context, path string) (rule, unlanded, why string) {
	if ok, why := t.patchLanded(ctx, path); why != "" {
		return "", "", why
	} else if ok {
		return "patch-id", "", ""
	}
	ok, why := t.contentLanded(ctx, path)
	switch {
	case why != "":
		return "", "", why
	case ok:
		return "content", "", ""
	}
	return "", "HEAD is not in origin/main", ""
}

func (t *wtTick) patchLanded(ctx context.Context, dir string) (bool, string) {
	commit, _, why := t.origin(ctx)
	if why != "" {
		return false, why
	}
	r, err := t.git(ctx, dir, "rev-list", "--merges", "--count", commit+"..HEAD")
	if f := wtFailure(r, err); f != "" {
		return false, "git rev-list failed: " + f
	}
	if strings.TrimSpace(string(r.Stdout)) != "0" {
		return false, ""
	}
	r, err = t.git(ctx, dir, "cherry", commit, "HEAD")
	if f := wtFailure(r, err); f != "" {
		return false, "git cherry failed: " + f
	}
	for _, line := range strings.Split(string(r.Stdout), "\n") {
		if strings.HasPrefix(line, "+") {
			return false, ""
		}
	}
	return true, ""
}

const wtCacheFile = "worktree-verdicts.json"

type wtCacheEntry struct {
	Origin string `json:"origin"`
	Head   string `json:"head"`
	Mtime  int64  `json:"mtime"`
}

type wtCache struct {
	path string
	mu   sync.Mutex
	old  map[string]wtCacheEntry
	now  map[string]wtCacheEntry
}

func loadWtCache(stateDir string) *wtCache {
	if stateDir == "" {
		return nil
	}
	c := &wtCache{path: filepath.Join(stateDir, wtCacheFile), old: map[string]wtCacheEntry{}, now: map[string]wtCacheEntry{}}
	if data, err := os.ReadFile(c.path); err == nil {
		if json.Unmarshal(data, &c.old) != nil {
			c.old = map[string]wtCacheEntry{}
		}
	}
	return c
}

func (c *wtCache) hit(path, origin, head string, newest time.Time) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.old[path]
	if !ok || e.Origin != origin || e.Head != head || e.Mtime != newest.UnixNano() {
		return false
	}
	c.now[path] = e
	return true
}

func (c *wtCache) note(path, origin, head string, newest time.Time) {
	if c == nil || origin == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now[path] = wtCacheEntry{Origin: origin, Head: head, Mtime: newest.UnixNano()}
}

func (c *wtCache) save() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	data, err := json.Marshal(c.now)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(c.path), wtCacheFile+".*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), c.path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

func wtWithoutPrimary(list []wtEntry, repo string) []wtEntry {
	if len(list) > 0 {
		list = list[1:]
	}
	primary := proc.Roots(repo)
	todo := list[:0:0]
	for _, e := range list {
		if !wtIsPrimary(e.path, primary) {
			todo = append(todo, e)
		}
	}
	return todo
}

func (t *wtTick) inRoots(path string) bool {
	if wtInRoots(path, t.o) {
		return true
	}
	forms := proc.Roots(path)
	p := forms[len(forms)-1]
	for _, repo := range t.repos {
		if repo != "" && wtIsSiblingOf(p, repo, filepath.Base(repo)+".") {
			return true
		}
	}
	return false
}
