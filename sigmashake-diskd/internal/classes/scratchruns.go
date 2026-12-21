package classes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sigmashakeinc/diskd/internal/board"
	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
	"github.com/sigmashakeinc/diskd/internal/proc"
)

const scratchRunsName = "scratch-runs"

const (
	ScratchRunsAge    = 72 * time.Hour
	ScratchRunsMinAge = time.Hour
	srBlindAge        = 7 * idleDay
	srBoardEnv        = board.EnvURL
	srBoardTimeout    = 5 * time.Second
	srBoardPage       = 500
	srBoardMaxPages   = 200
	srBoardMaxBody    = 16 << 20
	srDefaultClaimTTL = 7200 * time.Second
	srGitFileMax      = 4096
	srCurrentPrefix   = "mono-run-current"
	srUnitLive        = 12 * time.Hour
	srSubIdle         = 24 * time.Hour
)

var (
	srTakeOpen = proc.TakeOpen
	srBoard    = boardLiveClaims
)

func NewScratchRuns() core.Class { return scratchRuns{} }

type scratchRuns struct{}

func (scratchRuns) Name() string { return scratchRunsName }

func (scratchRuns) Run(ctx context.Context, g *guard.Guard, o core.Options, enough func() bool) (core.Result, error) {
	r, err := newSlRun(scratchRunsName, ctx, g, o, enough)
	if err != nil {
		return core.Result{Class: scratchRunsName}, err
	}
	if root := slBase(o.RunScratch); root != "" && o.InVolume(root) {
		(&srRun{slRun: r, root: root, home: slBase(o.Home)}).run()
	}
	return r.finish()
}

type srRun struct {
	*slRun
	root          string
	home          string
	realRoot      string
	age, blindAge time.Duration
	blind         string
	claims        []string
	active        []string
	busy          *busyChecker
}

func (r *srRun) run() {
	entries, err := os.ReadDir(r.root)
	if err != nil {
		r.readErr(r.root, err)
		return
	}
	real, rerr := filepath.EvalSymlinks(r.root)
	if rerr != nil {
		r.fail(r.root, rerr)
		return
	}
	r.realRoot = filepath.Clean(real)
	r.age = r.o.RunScratchAge
	if r.age <= 0 {
		r.age = ScratchRunsAge
	}
	r.age = max(r.age, ScratchRunsMinAge)
	r.readSources()
	r.blindAge = r.age
	if r.blind != "" {
		r.blindAge = max(r.age, srBlindAge)
		r.logf("scratch-runs: %s. Entries that changed in the last %d days stay", r.blind, int(srBlindAge/idleDay))
	}
	for _, e := range oldestFirst(r.root, entries) {
		if r.stop() {
			return
		}
		r.judge(filepath.Join(r.root, e.Name()), e.Name())
	}
}

func (r *srRun) readSources() {
	var why []string
	ids, err := activeWorkIDs(r.home)
	if err != nil {
		why = append(why, "cannot read the active work id: "+err.Error())
	}
	r.active = ids
	claims, berr := srBoard(r.ctx, r.now)
	if berr != nil {
		why = append(why, "cannot read the board: "+berr.Error())
	}
	r.claims = claims
	r.blind = strings.Join(why, "; ")
}

func oldestFirst(root string, entries []os.DirEntry) []os.DirEntry {
	type aged struct {
		e  os.DirEntry
		mt time.Time
		ok bool
	}
	list := make([]aged, len(entries))
	for i, e := range entries {
		list[i].e = e
		if fi, err := os.Lstat(filepath.Join(root, e.Name())); err == nil {
			list[i].mt, list[i].ok = fi.ModTime(), true
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].ok != list[j].ok {
			return list[i].ok
		}
		return list[i].mt.Before(list[j].mt)
	})
	out := make([]os.DirEntry, len(list))
	for i := range list {
		out[i] = list[i].e
	}
	return out
}

func (r *srRun) judge(p, name string) {
	if isSeatsDir(p, name) {
		r.judgeSeats(p)
		return
	}
	if why, kept := r.keepBeforeScan(p, name); kept {
		r.keep(p, why)
		return
	}
	if r.splits(p) {
		r.judgeUnit(p)
		return
	}
	r.judgeWhole(p)
}

func (r *srRun) splits(p string) bool {
	if r.blind != "" || r.age <= srSubIdle {
		return false
	}
	fi, err := os.Lstat(p)
	if err != nil || !fi.IsDir() {
		return false
	}
	_, gerr := os.Lstat(filepath.Join(p, ".git"))
	return errors.Is(gerr, fs.ErrNotExist)
}

func (r *srRun) judgeUnit(p string) {
	var note string
	if ipGOOS != "windows" {
		var kept bool
		if note, kept = r.keepIfBusy(p); kept {
			return
		}
	}
	live, err := treeChanged(p, r.now, srUnitLive, false)
	switch {
	case err != nil:
		r.keep(p, "cannot read the whole tree: "+err.Error())
		return
	case live:
		r.keep(p, fmt.Sprintf("changed in the last %s", srUnitLive))
		return
	}
	if changed, err := treeChanged(p, r.now, r.age, false); err == nil && !changed {
		r.judgeWhole(p)
		return
	}
	if ipGOOS == "windows" {
		var kept bool
		if note, kept = r.keepIfBusy(p); kept {
			return
		}
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		r.keep(p, "cannot list the unit: "+err.Error())
		return
	}
	for _, e := range oldestFirst(p, entries) {
		if r.stop() {
			return
		}
		if e.Type().IsDir() {
			r.judgeSub(filepath.Join(p, e.Name()), note)
		}
	}
}

func (r *srRun) judgeSub(sub, note string) {
	if cerr := r.g.Check(sub); cerr != nil {
		r.keep(sub, cerr.Error())
		return
	}
	scan, serr := scanScratchEntry(sub, r.now, srSubIdle)
	if why, kept := r.keepAfterScan(scan, serr, srSubIdle); kept {
		r.keep(sub, why)
		return
	}
	if why, kept := clonesKept(sub, scan.repos); kept {
		r.keep(sub, why)
		return
	}
	exempt, eerr := trackedExempt(sub, scan.repos)
	if eerr != nil {
		r.keep(sub, "cannot list the tracked files: "+eerr.Error())
		return
	}
	r.removeTree(scratchRunsName, sub, fmt.Sprintf("part of a run scratch unit, idle for %s or more%s", srSubIdle, note), scan.newest, exempt)
}

func (r *srRun) judgeWhole(p string) {
	age := r.age
	if r.blind != "" {
		age = r.blindAge
	}
	scan, serr := scanScratchEntry(p, r.now, age)
	if why, kept := r.keepAfterScan(scan, serr, age); kept {
		r.keep(p, why)
		return
	}
	if why, kept := clonesKept(p, scan.repos); kept {
		r.keep(p, why)
		return
	}
	exempt, eerr := trackedExempt(p, scan.repos)
	if eerr != nil {
		r.keep(p, "cannot list the tracked files: "+eerr.Error())
		return
	}
	why, note := r.inUse(p)
	if why != "" {
		r.keep(p, why)
		return
	}
	r.removeUnit(p, note, scan.newest, exempt)
}

func (r *srRun) keepBeforeScan(p, name string) (why string, kept bool) {
	if cerr := r.g.Check(p); cerr != nil {
		return cerr.Error(), true
	}
	if why := r.escapes(p); why != "" {
		return why, true
	}
	if id := matchActive(r.active, name); id != "" {
		return "it belongs to the active work id " + id, true
	}
	if claim := claimNames(r.claims, name); claim {
		return "a live claim on the board names it", true
	}
	return "", false
}

func (r *srRun) keepAfterScan(scan scratchScan, serr error, age time.Duration) (why string, kept bool) {
	switch {
	case serr != nil:
		return "cannot read the whole tree: " + serr.Error(), true
	case scan.recent:
		return r.recentReason(age), true
	case scan.gitfile != "":
		return "a git worktree or submodule is registered: " + scan.gitfile, true
	}
	return "", false
}

func clonesKept(p string, repos []string) (why string, kept bool) {
	if why, kept := unpushedClone(repos); kept {
		return why, true
	}
	if why := bareBesideWhy(p, repos); why != "" {
		return why, true
	}
	return "", false
}

func unpushedClone(repos []string) (why string, kept bool) {
	for _, repo := range repos {
		if ok, why := ClonePushed(repo); !ok {
			return "the clone " + repo + " holds work that origin does not have: " + why, true
		}
	}
	return "", false
}

func trackedExempt(p string, repos []string) (func(rel string) bool, error) {
	if len(repos) == 0 {
		return nil, nil
	}
	tracked := map[string]struct{}{}
	var gitDirs []string
	for _, repo := range repos {
		gitDir, err := trackClone(p, repo, tracked)
		if err != nil {
			return nil, err
		}
		gitDirs = append(gitDirs, gitDir)
	}
	return exemptFunc(tracked, gitDirs), nil
}

func trackClone(p, repo string, tracked map[string]struct{}) (string, error) {
	rel, err := filepath.Rel(p, repo)
	if err != nil {
		return "", err
	}
	base := filepath.ToSlash(rel)
	out, gerr := runGit(repo, "", "ls-files", "-z")
	if gerr != nil {
		return "", gerr
	}
	for _, f := range strings.Split(out, "\x00") {
		for ; f != "" && f != "." && f != "/"; f = path.Dir(f) {
			tracked[path.Join(base, f)] = struct{}{}
		}
	}
	return path.Join(base, ".git"), nil
}

func exemptFunc(tracked map[string]struct{}, gitDirs []string) func(rel string) bool {
	return func(rel string) bool {
		if _, ok := tracked[rel]; ok {
			return true
		}
		for _, g := range gitDirs {
			if rel == g || strings.HasPrefix(rel, g+"/") {
				return true
			}
		}
		return false
	}
}

func (r *srRun) recentReason(age time.Duration) string {
	if r.blind != "" && age > r.age {
		return fmt.Sprintf("changed in the last %d days, and %s", int(age/idleDay), r.blind)
	}
	return fmt.Sprintf("changed in the last %s", age)
}

func (r *srRun) escapes(p string) string {
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		if _, lerr := os.Lstat(p); lerr == nil {
			return "cannot resolve the path: " + err.Error()
		}
		return "the path is gone"
	}
	real = filepath.Clean(real)
	rel, rerr := filepath.Rel(r.realRoot, real)
	if rerr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "the path resolves outside the scratch dir: " + real
	}
	return ""
}

func (r *srRun) keepIfBusy(p string) (note string, kept bool) {
	why, note := r.inUse(p)
	if why != "" {
		r.keep(p, why)
		return "", true
	}
	return note, false
}

func (r *srRun) inUse(p string) (why, note string) {
	if r.busy == nil {
		r.busy = newBusyChecker(srTakeOpen, r.o.DryRun)
	}
	why, note, stuck := r.busy.why(p)
	if stuck != nil {
		r.fail(p, stuck)
		r.canceled = true
		return "the in-use check could not restore the entry: " + stuck.Error(), ""
	}
	return why, note
}

func (r *srRun) removeUnit(p, note string, newest time.Time, exempt func(rel string) bool) {
	r.removeTree(scratchRunsName, p, fmt.Sprintf("run scratch idle for %s or more%s", r.age, note), newest, exempt)
}

func (r *slRun) removeTree(label, p, reason string, newest time.Time, exempt func(rel string) bool) {
	if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
		return
	}
	verr := r.g.VetTree(r.ctx, p, exempt)
	if verr != nil && !errors.Is(verr, fs.ErrPermission) {
		r.account(p, "", 0, verr)
		return
	}
	if !r.o.DryRun {
		r.logf("make %d dirs writable in %s", makeWritable(p), p)
	}
	freed, err := r.g.RemoveTreeExemptCtx(r.ctx, p, exempt)
	r.account(p, reason, freed, err)
	verb := "removed"
	if r.o.DryRun {
		verb = "would remove"
	}
	if err == nil || errors.Is(err, guard.ErrPartial) {
		r.logf("%s: %s %s %d bytes, age %s", label, verb, p, freed, r.now.Sub(newest).Round(time.Minute))
	}
}

func makeWritable(p string) int {
	n := 0
	_ = filepath.WalkDir(p, func(q string, d fs.DirEntry, werr error) error {
		if d == nil || !d.IsDir() {
			return nil
		}
		if werr != nil && q == p {
			return nil
		}
		fi, err := os.Lstat(q)
		if err != nil || !fi.IsDir() {
			return nil
		}
		if mode := fi.Mode().Perm(); mode&0o700 != 0o700 {
			if os.Chmod(q, mode|0o700) == nil {
				n++
			}
		}
		return nil
	})
	return n
}

type scratchScan struct {
	recent  bool
	newest  time.Time
	gitfile string
	repos   []string
}

func scanScratchEntry(p string, now time.Time, age time.Duration) (scratchScan, error) {
	var s scratchScan
	err := filepath.WalkDir(p, func(q string, d fs.DirEntry, werr error) error {
		return s.visit(p, q, d, werr, now, age)
	})
	return s, err
}

func (s *scratchScan) visit(p, q string, d fs.DirEntry, werr error, now time.Time, age time.Duration) error {
	if werr != nil {
		return werr
	}
	info, ierr := d.Info()
	if ierr != nil {
		return ierr
	}
	if recent(info, now, age, false) {
		s.recent = true
		return filepath.SkipAll
	}
	if info.ModTime().After(s.newest) {
		s.newest = info.ModTime()
	}
	if d.Name() != ".git" {
		return nil
	}
	return s.noteGit(p, q, d, info)
}

func (s *scratchScan) noteGit(p, q string, d fs.DirEntry, info fs.FileInfo) error {
	switch {
	case info.Mode().IsRegular():
		if why := registeredGitFile(q); why != "" {
			s.gitfile = why
			return filepath.SkipAll
		}
	case d.IsDir() && !underNodeModules(p, q):
		s.repos = append(s.repos, filepath.Dir(q))
	}
	return nil
}

func registeredGitFile(file string) string {
	f, err := os.Open(file)
	if err != nil {
		return file + " (cannot read it: " + err.Error() + ")"
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, srGitFileMax))
	if err != nil {
		return file + " (cannot read it: " + err.Error() + ")"
	}
	dir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
	dir = strings.TrimSpace(dir)
	if !ok || dir == "" {
		return file + " (no gitdir line)"
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(filepath.Dir(file), filepath.FromSlash(dir))
	}
	if _, serr := os.Stat(dir); serr == nil {
		return file + " -> " + dir
	} else if !errors.Is(serr, fs.ErrNotExist) {
		return file + " (cannot test " + dir + ": " + serr.Error() + ")"
	}
	return ""
}

func activeWorkIDs(home string) ([]string, error) {
	if home == "" {
		return nil, nil
	}
	base := filepath.Join(home, ".sigmashake")
	entries, err := os.ReadDir(base)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), srCurrentPrefix) || e.IsDir() {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(base, e.Name()))
		if rerr != nil {
			if errors.Is(rerr, fs.ErrNotExist) {
				continue
			}
			return nil, rerr
		}
		if f := strings.Fields(string(data)); len(f) > 0 {
			ids = append(ids, f[0])
		}
	}
	return ids, nil
}

func matchActive(ids []string, name string) string {
	n := strings.ToLower(name)
	for _, id := range ids {
		l := strings.ToLower(id)
		if n == l || (strings.HasPrefix(n, l) && strings.ContainsRune("-._", rune(n[len(l)]))) {
			return id
		}
	}
	return ""
}

func claimNames(texts []string, name string) bool {
	n := strings.ToLower(name)
	for _, t := range texts {
		t = strings.ToLower(t)
		for off := 0; off <= len(t)-len(n); {
			i := strings.Index(t[off:], n)
			if i < 0 {
				break
			}
			start, end := off+i, off+i+len(n)
			if (start == 0 || !nameByte(t[start-1])) && (end == len(t) || !nameByte(t[end])) {
				return true
			}
			off = start + 1
		}
	}
	return false
}

type boardPost struct {
	ID        int64    `json:"id"`
	TS        int64    `json:"ts"`
	Kind      string   `json:"kind"`
	Subject   string   `json:"subject"`
	Body      *string  `json:"body"`
	WorkID    *string  `json:"work_id"`
	Paths     []string `json:"paths"`
	TTL       *int64   `json:"ttl_s"`
	ExpiresAt *int64   `json:"expires_at"`
}

func (b boardPost) live(now time.Time) bool {
	if b.Kind != "claim" {
		return false
	}
	var exp int64
	switch {
	case b.ExpiresAt != nil:
		exp = *b.ExpiresAt
	case b.TTL != nil:
		exp = b.TS + *b.TTL*1000
	default:
		exp = b.TS + srDefaultClaimTTL.Milliseconds()
	}
	return exp > now.UnixMilli()
}

func (b boardPost) text() string {
	parts := []string{b.Subject}
	if b.Body != nil {
		parts = append(parts, *b.Body)
	}
	if b.WorkID != nil {
		parts = append(parts, *b.WorkID)
	}
	return strings.Join(append(parts, b.Paths...), "\n")
}

func boardBase() (*url.URL, error) { return board.Base() }

func boardLiveClaims(ctx context.Context, now time.Time) ([]string, error) {
	base, err := boardBase()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, srBoardTimeout)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	var texts []string
	var cursor int64
	for page := 0; ; page++ {
		if page >= srBoardMaxPages {
			return nil, errors.New("the board has too many claim pages")
		}
		posts, err := boardPage(ctx, client, base, cursor)
		if err != nil {
			return nil, err
		}
		for _, b := range posts {
			if b.live(now) {
				texts = append(texts, b.text())
			}
			cursor = max(cursor, b.ID)
		}
		if len(posts) < srBoardPage {
			return texts, nil
		}
	}
}

func boardPage(ctx context.Context, client *http.Client, base *url.URL, cursor int64) ([]boardPost, error) {
	return boardPageKind(ctx, client, base, cursor, "claim")
}

func boardGet(ctx context.Context, client *http.Client, u string) ([]boardPost, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the board answered %s", resp.Status)
	}
	var out struct {
		Posts []boardPost `json:"posts"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, srBoardMaxBody)).Decode(&out); err != nil {
		return nil, fmt.Errorf("read the board answer: %w", err)
	}
	return out.Posts, nil
}

func sameDir(a, b string) bool {
	a, b = slBase(a), slBase(b)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	ra, ea := filepath.EvalSymlinks(a)
	rb, eb := filepath.EvalSymlinks(b)
	return ea == nil && eb == nil && ra == rb
}

func underNodeModules(top, q string) bool {
	rel, err := filepath.Rel(top, q)
	if err != nil {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == "node_modules" {
			return true
		}
	}
	return false
}
