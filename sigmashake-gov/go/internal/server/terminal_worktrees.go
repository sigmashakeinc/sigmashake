package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/diskauto"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	worktreesAuditTool     = "terminal.worktrees"
	worktreesViewTTL       = 90 * time.Second
	worktreesPlanTTL       = 10 * time.Minute
	worktreesReadTimeout   = 90 * time.Second
	worktreesApplyTimeout  = 10 * time.Minute
	worktreesRemoveTimeout = 300 * time.Second
	worktreesLiveNote      = "Automatic removal waits while the stream is live."
	worktreesCapMin        = 10
	worktreesCapMax        = 200
	worktreesNoRepo        = "No open terminal session is in a git repository."
)

var worktreesNow = time.Now

var worktreesRepos = func(r *Router) []string { return r.diskCleanupRepos() }

var worktreesPitstopURL = diskauto.PitstopURL

var worktreesPassHeld = func() bool {
	return worktreesPitstopCache.Held(context.Background(), worktreesPitstopURL)
}

var worktreesPitstopCache diskauto.PitstopCache

type worktreesViewBody struct {
	Repos     []diskauto.WorktreeRepoView `json:"repos"`
	Cap       *diskauto.WorktreeCap       `json:"cap"`
	CapError  string                      `json:"cap_error,omitempty"`
	CapCheck  *binCheck                   `json:"cap_check,omitempty"`
	Note      string                      `json:"note,omitempty"`
	FetchedAt int64                       `json:"fetched_at"`
}

func worktreesBinSource(p, devkitBin string) string {
	if devkitBin != "" && filepath.Clean(filepath.Dir(p)) == filepath.Clean(devkitBin) {
		return binSourceDevkit
	}
	return binSourcePath
}

func worktreesCapCheck(c *diskauto.WorktreeCap, capErr string) *binCheck {
	devkitBin := ""
	if devkitBinDirFn != nil {
		devkitBin = devkitBinDirFn()
	}
	if capErr != "" {
		code := binCodeMissing
		if !strings.Contains(strings.ToLower(capErr), "wt not found") {
			code = binClassify([]byte(capErr))
		}
		return &binCheck{Code: code, Message: binMessage(code, "wt", ""), Fix: binFix(code)}
	}
	if c == nil || c.Bin == "" {
		return nil
	}
	out := &binCheck{Path: c.Bin, Source: worktreesBinSource(c.Bin, devkitBin), Code: binCodeOK}
	for _, t := range c.Tried {
		code := binCodeFailed
		if t == c.Bin {
			code = binCodeOK
		}
		out.Tried = append(out.Tried, binTry{Path: t, Source: worktreesBinSource(t, devkitBin), Code: code})
	}
	return out
}

type worktreesStoredPlan struct {
	id      string
	items   []diskauto.WorktreeItem
	expires time.Time
}

type worktreesFlight struct {
	done    chan struct{}
	body    *worktreesViewBody
	err     error
	key     string
	gen     uint64
	waiters atomic.Int32
}

var worktreesViewCache struct {
	mu     sync.Mutex
	body   *worktreesViewBody
	key    string
	at     time.Time
	gen    uint64
	flight *worktreesFlight
}

var worktreesState struct {
	mu      sync.Mutex
	plan    *worktreesStoredPlan
	running bool
}

func (r *Router) registerTerminalWorktrees() {
	r.mux.HandleFunc("GET /api/terminal/worktrees", r.handleTerminalWorktreesGet)
	r.mux.HandleFunc("POST /api/terminal/worktrees/plan", r.handleTerminalWorktreesPlan)
	r.mux.HandleFunc("POST /api/terminal/worktrees/cleanup", r.handleTerminalWorktreesCleanup)
	r.mux.HandleFunc("POST /api/terminal/worktrees/remove", r.handleTerminalWorktreesRemove)
	r.mux.HandleFunc("PUT /api/terminal/worktrees/cap", r.handleTerminalWorktreesCap)
}

func (r *Router) worktreesOptions() (opts diskauto.Options, ok bool) {
	return r.worktreesOptionsWith(worktreesSessions(r))
}

func (r *Router) worktreesOptionsWith(sessions []worktreesSession) (opts diskauto.Options, ok bool) {
	repos := worktreesRepos(r)
	if len(repos) > diskauto.MaxRepos {
		repos = repos[:diskauto.MaxRepos]
	}
	return diskauto.Options{Home: config.Home(), Repos: repos, Holds: worktreesHolds(sessions)}, len(repos) > 0
}

func worktreesInvalidateView() {
	worktreesViewCache.mu.Lock()
	worktreesViewCache.body, worktreesViewCache.at = nil, time.Time{}
	worktreesViewCache.gen++
	worktreesViewCache.mu.Unlock()
}

func (r *Router) worktreesFetchView(ctx context.Context) (*worktreesViewBody, error) {
	return r.worktreesFetchViewWith(ctx, worktreesSessions(r))
}

func (r *Router) worktreesFetchViewWith(ctx context.Context, sessions []worktreesSession) (*worktreesViewBody, error) {
	return r.worktreesFetchViewOpt(ctx, sessions, false)
}

func (r *Router) worktreesFetchViewOpt(ctx context.Context, sessions []worktreesSession, fresh bool) (*worktreesViewBody, error) {
	opts, ok := r.worktreesOptionsWith(sessions)
	if !ok {
		return &worktreesViewBody{Repos: []diskauto.WorktreeRepoView{}, Note: worktreesNoRepo, FetchedAt: worktreesNow().UnixMilli()}, nil
	}
	key := strings.Join(opts.Repos, "\x00")
	body, f, joined, now := worktreesJoinView(key, fresh)
	if body != nil {
		return body, nil
	}
	if joined {
		return worktreesWaitFlight(ctx, f)
	}
	return worktreesLeadFlight(opts, key, f, now)
}

func worktreesJoinView(key string, fresh bool) (body *worktreesViewBody, f *worktreesFlight, joined bool, now time.Time) {
	c := &worktreesViewCache
	c.mu.Lock()
	defer c.mu.Unlock()
	now = worktreesNow()
	if !fresh && c.body != nil && c.key == key && now.Sub(c.at) < worktreesViewTTL {
		return c.body, nil, false, now
	}
	if f := c.flight; f != nil && f.key == key && f.gen == c.gen {
		f.waiters.Add(1)
		return nil, f, true, now
	}
	f = &worktreesFlight{done: make(chan struct{}), key: key, gen: c.gen}
	c.flight = f
	return nil, f, false, now
}

func worktreesWaitFlight(ctx context.Context, f *worktreesFlight) (*worktreesViewBody, error) {
	select {
	case <-f.done:
		return f.body, f.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func worktreesLeadFlight(opts diskauto.Options, key string, f *worktreesFlight, now time.Time) (*worktreesViewBody, error) {
	c := &worktreesViewCache
	defer func() {
		c.mu.Lock()
		if c.flight == f {
			c.flight = nil
		}
		if f.err == nil && f.body != nil && c.gen == f.gen {
			c.body, c.key, c.at = f.body, key, now
		}
		c.mu.Unlock()
		close(f.done)
	}()
	f.err = errors.New("the view did not finish")
	fctx, cancel := context.WithTimeout(context.Background(), worktreesReadTimeout)
	defer cancel()
	v, err := diskauto.WorktreesView(fctx, opts)
	if err != nil {
		f.err = err
		return nil, err
	}
	f.body = &worktreesViewBody{Repos: v.Repos, Cap: v.Cap, CapError: v.CapError, CapCheck: worktreesCapCheck(v.Cap, v.CapError), FetchedAt: now.UnixMilli()}
	if f.body.Repos == nil {
		f.body.Repos = []diskauto.WorktreeRepoView{}
	}
	f.err = nil
	return f.body, nil
}

func (r *Router) handleTerminalWorktreesGet(w http.ResponseWriter, req *http.Request) {
	sessions := worktreesSessions(r)
	body, err := r.worktreesFetchViewOpt(req.Context(), sessions, req.URL.Query().Get("fresh") == "1")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not read the worktrees: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, worktreesRespond(body, sessions))
}

func worktreesConflict(w http.ResponseWriter, code, msg string) {
	writeJSON(w, http.StatusConflict, map[string]any{"error": msg, "code": code})
}

func (r *Router) handleTerminalWorktreesPlan(w http.ResponseWriter, req *http.Request) {
	opts, ok := r.worktreesOptions()
	if !ok {
		worktreesConflict(w, "no_repo", worktreesNoRepo)
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), worktreesReadTimeout)
	defer cancel()
	plan, err := diskauto.WorktreesPlan(ctx, opts)
	if err != nil {
		r.worktreesAudit(req, "plan", map[string]any{"outcome": "error", "error": err.Error()})
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not plan the cleanup: " + err.Error()})
		return
	}
	expires := worktreesNow().Add(worktreesPlanTTL)
	worktreesState.mu.Lock()
	worktreesState.plan = &worktreesStoredPlan{id: plan.PlanID, items: append([]diskauto.WorktreeItem(nil), plan.Items...), expires: expires}
	worktreesState.mu.Unlock()
	r.worktreesAudit(req, "plan", map[string]any{
		"outcome": "ok", "plan_id": plan.PlanID, "items": len(plan.Items), "kept": len(plan.Kept), "errors": len(plan.Errors),
	})
	items, kept, errs := plan.Items, plan.Kept, plan.Errors
	if items == nil {
		items = []diskauto.WorktreeItem{}
	}
	if kept == nil {
		kept = []diskauto.WorktreeKept{}
	}
	if errs == nil {
		errs = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"plan_id": plan.PlanID, "items": items, "kept": kept, "limit": plan.Limit, "errors": errs,
		"expires_at": expires.UTC().Format(time.RFC3339), "ttl_seconds": int(worktreesPlanTTL / time.Second),
	})
}

func worktreesTakePlan(id string) (p *worktreesStoredPlan, code, msg string) {
	s := &worktreesState
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil, "apply_running", "A cleanup is running now. Wait until it ends."
	}
	if s.plan == nil || s.plan.id != id || !worktreesNow().Before(s.plan.expires) {
		return nil, "plan_unknown", "The plan is unknown or it expired. Plan the cleanup again."
	}
	p = s.plan
	s.plan, s.running = nil, true
	return p, "", ""
}

func worktreesItemRepos(items []diskauto.WorktreeItem) []string {
	seen := map[string]bool{}
	repos := []string{}
	for _, it := range items {
		if !seen[it.Repo] {
			seen[it.Repo] = true
			repos = append(repos, it.Repo)
		}
	}
	return repos
}

func worktreesEndApply(p *worktreesStoredPlan, keep bool) {
	s := &worktreesState
	s.mu.Lock()
	s.running = false
	if keep && s.plan == nil {
		s.plan = p
	}
	s.mu.Unlock()
}

func (r *Router) handleTerminalWorktreesCleanup(w http.ResponseWriter, req *http.Request) {
	planID, ok := worktreesReadCleanupBody(w, req)
	if !ok {
		return
	}
	p, code, msg := worktreesTakePlan(planID)
	if p == nil {
		worktreesConflict(w, code, msg)
		return
	}
	res := diskauto.WorktreeApplyResult{}
	var err error
	if len(p.items) > 0 {
		res, err = r.worktreesApplyItems(p.items)
	}
	r.worktreesFinishCleanup(w, req, p, res, err)
}

func worktreesReadCleanupBody(w http.ResponseWriter, req *http.Request) (string, bool) {
	var body struct {
		PlanID  string `json:"plan_id"`
		Confirm *bool  `json:"confirm"`
	}
	if !acceptReadBody(w, req, &body) {
		return "", false
	}
	if body.PlanID == "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "plan_id is required")
		return "", false
	}
	if body.Confirm == nil || !*body.Confirm {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "confirm must be true")
		return "", false
	}
	return body.PlanID, true
}

func (r *Router) worktreesApplyItems(items []diskauto.WorktreeItem) (diskauto.WorktreeApplyResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), worktreesApplyTimeout)
	defer cancel()
	return diskauto.WorktreesApply(ctx, diskauto.Options{Home: config.Home(), Repos: worktreesItemRepos(items), Holds: worktreesHolds(worktreesSessions(r))}, items)
}

func (r *Router) worktreesFinishCleanup(w http.ResponseWriter, req *http.Request, p *worktreesStoredPlan, res diskauto.WorktreeApplyResult, err error) {
	switch {
	case errors.Is(err, diskauto.ErrWorktreesBusy):
		worktreesEndApply(p, true)
		r.worktreesAudit(req, "cleanup", map[string]any{"outcome": "busy", "plan_id": p.id, "items": len(p.items)})
		worktreesConflict(w, "worktrees_busy", "Another run holds the worktrees lock. Try again later.")
		return
	case err != nil:
		worktreesEndApply(p, false)
		worktreesInvalidateView()
		r.worktreesAudit(req, "cleanup", map[string]any{
			"outcome": "error", "plan_id": p.id, "items": len(p.items), "removed": len(res.Removed), "error": err.Error(),
		})
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "the cleanup failed: " + err.Error()})
		return
	}
	worktreesEndApply(p, false)
	worktreesInvalidateView()
	r.worktreesAudit(req, "cleanup", map[string]any{
		"outcome": "ok", "plan_id": p.id, "items": len(p.items),
		"removed": len(res.Removed), "kept": len(res.Kept), "errors": len(res.Errors),
	})
	if res.Removed == nil {
		res.Removed = []diskauto.WorktreeItem{}
	}
	if res.Errors == nil {
		res.Errors = []string{}
	}
	var kept any = res.Kept
	if res.Kept == nil {
		kept = []any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"plan_id": p.id, "removed": res.Removed, "kept": kept, "errors": res.Errors})
}

func (r *Router) handleTerminalWorktreesCap(w http.ResponseWriter, req *http.Request) {
	var body struct {
		MaxWorktrees *int `json:"max_worktrees"`
	}
	if !acceptReadBody(w, req, &body) {
		return
	}
	if body.MaxWorktrees == nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "max_worktrees is required")
		return
	}
	n := *body.MaxWorktrees
	if n < worktreesCapMin || n > worktreesCapMax {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "max_worktrees must be from 10 to 200")
		return
	}
	opts, ok := r.worktreesOptions()
	if !ok {
		worktreesConflict(w, "no_repo", worktreesNoRepo)
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), worktreesReadTimeout)
	defer cancel()
	c, err := diskauto.SetWorktreeCap(ctx, opts, n)
	var ce *diskauto.WorktreeCapError
	switch {
	case errors.As(err, &ce):
		outcome := "failed"
		if ce.Refused() {
			outcome = "refused"
		}
		r.worktreesAudit(req, "cap", map[string]any{"outcome": outcome, "max_worktrees": n, "error": ce.Text})
		writeJSON(w, http.StatusConflict, map[string]any{"error": ce.Text, "code": "cap_refused", "refused": ce.Refused()})
		return
	case err != nil:
		r.worktreesAudit(req, "cap", map[string]any{"outcome": "error", "max_worktrees": n, "error": err.Error()})
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not save the cap: " + err.Error()})
		return
	}
	worktreesInvalidateView()
	r.worktreesAudit(req, "cap", map[string]any{"outcome": "ok", "max_worktrees": n, "saved": c.MaxWorktrees})
	writeJSON(w, http.StatusOK, c)
}

func (r *Router) worktreesAudit(req *http.Request, action string, fields map[string]any) {
	if r.db == nil {
		return
	}
	at := worktreesNow().UTC()
	fields["action"] = action
	fields["remote_addr"] = req.RemoteAddr
	fields["user_agent"] = cutUserAgent(req.UserAgent())
	fields["at"] = at.Format(time.RFC3339)
	input, _ := json.Marshal(fields)
	zero := int64(0)
	source, client := "daemon", "ssg-worktrees"
	entry := db.AuditEntry{
		ID:             randomUUID(),
		Tool:           worktreesAuditTool,
		Input:          string(input),
		Decision:       "log",
		Timestamp:      at.Unix(),
		DurationNS:     &zero,
		RulesEvaluated: &zero,
		Source:         &source,
		Client:         &client,
	}
	if host := acceptPeerHost(req.RemoteAddr); host != "" {
		entry.ClientIP = &host
	}
	if err := r.db.LogAudit(context.Background(), entry); err != nil {
		acceptLogf("[terminal/worktrees] %s audit: from=%s: write failed: %v", action, req.RemoteAddr, err)
	}
}

type worktreesSession struct {
	ID         string
	Title      string
	Cwd        string
	Dormant    bool
	ClaudePids []int
	ClaudeCwds []string
	PaneScope  string
}

var worktreesSessions = func(r *Router) []worktreesSession {
	if r.termHub == nil {
		return nil
	}
	titles := r.termHub.DisplayTitles()
	list := r.termHub.List()
	out := make([]worktreesSession, 0, len(list))
	for _, s := range list {
		title := rowDisplayTitle(titles, s.ID)
		if title == "" {
			title = s.TitleSnapshot()
		}
		out = append(out, worktreesSessionOf(s, title))
	}
	return out
}

func worktreesSessionOf(s *terminal.Session, title string) worktreesSession {
	ws := worktreesSession{ID: s.ID, Title: title, Cwd: s.Cwd(), Dormant: s.IsDormant()}
	if ws.Dormant {
		return ws
	}
	ws.ClaudePids = s.ClaudePids()
	for _, pid := range ws.ClaudePids {
		if dir := terminal.ProcessCwd(pid); dir != "" {
			ws.ClaudeCwds = append(ws.ClaudeCwds, dir)
		}
	}
	ws.PaneScope = s.PaneScopeUnit()
	return ws
}

func worktreesRealPath(p string) string {
	c := filepath.Clean(p)
	if p == "" || !filepath.IsAbs(c) {
		return ""
	}
	if real, err := filepath.EvalSymlinks(c); err == nil {
		return real
	}
	return c
}

func worktreesFold(p string) string {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(p)
	}
	return p
}

func worktreesWithin(dir, path string) bool {
	dir, path = worktreesFold(filepath.Clean(dir)), worktreesFold(filepath.Clean(path))
	if path == dir {
		return true
	}
	if !strings.HasSuffix(dir, string(filepath.Separator)) {
		dir += string(filepath.Separator)
	}
	return strings.HasPrefix(path, dir)
}

func worktreesSessionName(s worktreesSession) string {
	if s.Title != "" {
		return s.Title
	}
	return s.ID
}

func worktreesUsedBy(names []string) string {
	text := "used by SS Terminal window '" + names[0] + "'"
	if n := len(names) - 1; n > 0 {
		text += " and " + strconv.Itoa(n) + " more"
	}
	return text
}

func worktreesHolds(sessions []worktreesSession) []diskauto.Hold {
	holds := []diskauto.Hold{}
	for _, s := range sessions {
		reason := worktreesUsedBy([]string{worktreesSessionName(s)})
		for _, dir := range append([]string{s.Cwd}, s.ClaudeCwds...) {
			real := worktreesRealPath(dir)
			if real == "" {
				continue
			}
			holds = append(holds, diskauto.Hold{Path: real, Reason: reason})
			if raw := filepath.Clean(dir); raw != real {
				holds = append(holds, diskauto.Hold{Path: raw, Reason: reason})
			}
		}
	}
	return holds
}

type worktreeSessionBody struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Dormant bool   `json:"dormant"`
	Via     string `json:"via,omitempty"`
}

const (
	worktreeViaCwd     = "cwd"
	worktreeViaClaude  = "claude"
	worktreeViaCreated = "created"
)

type worktreeRowBody struct {
	diskauto.WorktreeRow
	Sessions    []worktreeSessionBody `json:"sessions"`
	Deletable   bool                  `json:"deletable"`
	DeleteBlock string                `json:"delete_block"`
}

type worktreeRepoBody struct {
	diskauto.WorktreeRepoView
	Rows []worktreeRowBody `json:"rows"`
}

type worktreesResponse struct {
	Repos      []worktreeRepoBody    `json:"repos"`
	Cap        *diskauto.WorktreeCap `json:"cap"`
	CapError   string                `json:"cap_error,omitempty"`
	CapCheck   *binCheck             `json:"cap_check,omitempty"`
	Note       string                `json:"note,omitempty"`
	NextPassAt *int64                `json:"next_pass_at"`
	FetchedAt  int64                 `json:"fetched_at"`
}

type worktreeDir struct{ real, raw string }

type worktreeWindow struct {
	body      worktreeSessionBody
	real, raw string
	claude    []worktreeDir
	pids      []int
	scope     string
}

func worktreesDirOf(dir string) (worktreeDir, bool) {
	real := worktreesRealPath(dir)
	if real == "" {
		return worktreeDir{}, false
	}
	return worktreeDir{real: real, raw: filepath.Clean(dir)}, true
}

func worktreesWindows(sessions []worktreesSession) []worktreeWindow {
	out := make([]worktreeWindow, 0, len(sessions))
	for _, s := range sessions {
		w := worktreeWindow{
			body: worktreeSessionBody{ID: s.ID, Title: worktreesSessionName(s), Dormant: s.Dormant},
			pids: s.ClaudePids, scope: s.PaneScope,
		}
		if d, ok := worktreesDirOf(s.Cwd); ok {
			w.real, w.raw = d.real, d.raw
		}
		for _, c := range s.ClaudeCwds {
			if d, ok := worktreesDirOf(c); ok {
				w.claude = append(w.claude, d)
			}
		}
		if w.real == "" && len(w.claude) == 0 && len(w.pids) == 0 && w.scope == "" {
			continue
		}
		out = append(out, w)
	}
	return out
}

type worktreeTree struct{ real, raw string }

func worktreesTreeOf(rowPath string) worktreeTree {
	return worktreeTree{real: worktreesRealPath(rowPath), raw: filepath.Clean(rowPath)}
}

func (t worktreeTree) holds(d worktreeDir) bool {
	return d.real != "" && ((t.real != "" && worktreesWithin(t.real, d.real)) || worktreesWithin(t.raw, d.raw))
}

func worktreesJoin(rowPath string, windows []worktreeWindow) []worktreeSessionBody {
	used := []worktreeSessionBody{}
	tree := worktreesTreeOf(rowPath)
	for _, w := range windows {
		if via := worktreesHoldVia(tree, w); via != "" {
			b := w.body
			b.Via = via
			used = append(used, b)
		}
	}
	return used
}

func worktreesHoldVia(tree worktreeTree, w worktreeWindow) string {
	if tree.holds(worktreeDir{real: w.real, raw: w.raw}) {
		return worktreeViaCwd
	}
	for _, d := range w.claude {
		if tree.holds(d) {
			return worktreeViaClaude
		}
	}
	return ""
}

var worktreesCreators = func() (map[string]string, bool) {
	list, ok := diskauto.WorktreeCreators(config.Home())
	out := make(map[string]string, len(list))
	for _, c := range list {
		if c.PaneScope != "" {
			out[worktreesFold(filepath.Clean(c.Path))] = c.PaneScope
		}
	}
	return out, ok
}

type worktreeLinks struct {
	windows  []worktreeWindow
	creators map[string]string
}

func worktreesLinksOf(sessions []worktreesSession) worktreeLinks {
	l := worktreeLinks{windows: worktreesWindows(sessions)}
	if slices.ContainsFunc(l.windows, func(w worktreeWindow) bool { return w.scope != "" }) {
		l.creators, _ = worktreesCreators()
	}
	return l
}

func (l worktreeLinks) creatorScope(rowPath string) string {
	if len(l.creators) == 0 {
		return ""
	}
	if sc := l.creators[worktreesFold(filepath.Clean(rowPath))]; sc != "" {
		return sc
	}
	if real := worktreesRealPath(rowPath); real != "" {
		return l.creators[worktreesFold(real)]
	}
	return ""
}

type worktreesLinked struct {
	linked, held []worktreeSessionBody
	owned        bool
}

func worktreesLinkRow(row diskauto.WorktreeRow, l worktreeLinks) worktreesLinked {
	out := worktreesLinked{linked: []worktreeSessionBody{}, held: []worktreeSessionBody{}}
	tree := worktreesTreeOf(row.Path)
	creator := l.creatorScope(row.Path)
	lockLive := worktreesLockLive(row)
	for _, w := range l.windows {
		via, owns := worktreesWindowVia(tree, creator, lockLive, row.LockClaudePid, w)
		if owns {
			out.owned = true
		}
		if via == "" {
			continue
		}
		b := w.body
		b.Via = via
		out.linked = append(out.linked, b)
		if via != worktreeViaCreated {
			out.held = append(out.held, b)
		}
	}
	return out
}

func worktreesLockLive(row diskauto.WorktreeRow) bool {
	return row.LockClaudePid > 0 && !row.LockStale && slices.Contains(row.States, "locked")
}

func worktreesWindowVia(tree worktreeTree, creator string, lockLive bool, lockPid int, w worktreeWindow) (via string, owns bool) {
	via = worktreesHoldVia(tree, w)
	if lockLive && slices.Contains(w.pids, lockPid) {
		owns = true
		if via == "" {
			via = worktreeViaClaude
		}
	}
	if via == "" && creator != "" && creator == w.scope {
		via = worktreeViaCreated
	}
	return via, owns
}

type worktreesStateBlock struct{ state, text string }

var worktreesBlocksFirst = []worktreesStateBlock{
	{"prunable", "Git marks this worktree as prunable. Its folder is gone."},
	{"locked", "This worktree is locked."},
}

var worktreesBlocksLast = []worktreesStateBlock{
	{"in_use", "A process runs in this worktree."},
	{"live_run", "A live run uses this worktree."},
}

func worktreesStateText(states []string, blocks []worktreesStateBlock) string {
	for _, b := range blocks {
		if slices.Contains(states, b.state) {
			return b.text
		}
	}
	return ""
}

func worktreesTitles(used []worktreeSessionBody) []string {
	names := make([]string, len(used))
	for i, u := range used {
		names[i] = u.Title
	}
	return names
}

func worktreesDeleteBlock(row diskauto.WorktreeRow, used []worktreeSessionBody) string {
	if slices.Contains(row.States, "primary") || row.KeptReason == "primary checkout" {
		return "This is the main checkout of the repo. It cannot be deleted."
	}
	if text := worktreesStateText(row.States, worktreesBlocksFirst); text != "" {
		return text
	}
	if len(used) > 0 {
		return worktreesUsedBy(worktreesTitles(used))
	}
	return worktreesStateText(row.States, worktreesBlocksLast)
}

func worktreesInUse(row diskauto.WorktreeRow, used []worktreeSessionBody) bool {
	return len(used) > 0 || worktreesStateText(row.States, worktreesBlocksLast) != ""
}

func worktreesWithoutState(states []string, name string) []string {
	out := make([]string, 0, len(states))
	for _, s := range states {
		if s != name {
			out = append(out, s)
		}
	}
	return out
}

func worktreesDecorateRow(row diskauto.WorktreeRow, l worktreeLinks) worktreeRowBody {
	j := worktreesLinkRow(row, l)
	if j.owned {
		row.States = worktreesWithoutState(row.States, "locked")
	}
	block := worktreesDeleteBlock(row, j.held)
	if worktreesInUse(row, j.held) && (row.DeleteAt != 0 || row.KeptReason == "") {
		row.DeleteAt, row.DeleteRule, row.KeptReason = 0, "", block
	}
	return worktreeRowBody{WorktreeRow: row, Sessions: j.linked, Deletable: block == "", DeleteBlock: block}
}

func worktreesPassInfo() (next *int64, note string) {
	st := diskauto.BuildStatus(diskauto.StatusInput{Home: config.Home(), Now: worktreesNow()})
	if st.NextRunAt != nil {
		ms := st.NextRunAt.UnixMilli()
		next = &ms
	}
	if st.Enabled && worktreesPassHeld() {
		note = worktreesLiveNote
	}
	return next, note
}

func worktreesRespond(body *worktreesViewBody, sessions []worktreesSession) worktreesResponse {
	links := worktreesLinksOf(sessions)
	repos := make([]worktreeRepoBody, 0, len(body.Repos))
	for _, rv := range body.Repos {
		rows := make([]worktreeRowBody, 0, len(rv.Rows))
		for _, row := range rv.Rows {
			rows = append(rows, worktreesDecorateRow(row, links))
		}
		repos = append(repos, worktreeRepoBody{WorktreeRepoView: rv, Rows: rows})
	}
	next, note := worktreesPassInfo()
	if body.Note != "" {
		note = body.Note
	}
	return worktreesResponse{
		Repos: repos, Cap: body.Cap, CapError: body.CapError, CapCheck: body.CapCheck,
		Note: note, NextPassAt: next, FetchedAt: body.FetchedAt,
	}
}

func worktreesFindRow(body *worktreesViewBody, repo, path string) (viewRepo, viewPath string, ok bool) {
	repo, path = filepath.Clean(repo), filepath.Clean(path)
	for _, rv := range body.Repos {
		if filepath.Clean(rv.Repo) != repo {
			continue
		}
		for _, row := range rv.Rows {
			if filepath.Clean(row.Path) == path {
				return rv.Repo, row.Path, true
			}
		}
	}
	return "", "", false
}

type worktreesRemoveBody struct {
	Repo    string `json:"repo"`
	Path    string `json:"path"`
	Head    string `json:"head"`
	Confirm *bool  `json:"confirm"`
}

func worktreesReadRemoveBody(w http.ResponseWriter, req *http.Request) (worktreesRemoveBody, bool) {
	var body worktreesRemoveBody
	if !acceptReadBody(w, req, &body) {
		return body, false
	}
	if body.Confirm == nil || !*body.Confirm {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "confirm must be true")
		return body, false
	}
	if body.Repo == "" || body.Path == "" || body.Head == "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "repo, path and head are required")
		return body, false
	}
	return body, true
}

func (r *Router) handleTerminalWorktreesRemove(w http.ResponseWriter, req *http.Request) {
	body, ok := worktreesReadRemoveBody(w, req)
	if !ok {
		return
	}
	sessions := worktreesSessions(r)
	opts, ok := r.worktreesOptionsWith(sessions)
	if !ok {
		worktreesConflict(w, "no_repo", worktreesNoRepo)
		return
	}
	view, err := r.worktreesFetchViewWith(req.Context(), sessions)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not read the worktrees: " + err.Error()})
		return
	}
	repo, path, found := worktreesFindRow(view, body.Repo, body.Path)
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "This worktree is not in the view. Refresh the list.", "code": "worktree_unknown"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), worktreesRemoveTimeout)
	defer cancel()
	res, err := diskauto.WorktreesRemoveOne(ctx, opts, diskauto.WorktreeItem{Repo: repo, Path: path, Head: body.Head})
	r.worktreesFinishRemove(w, req, map[string]any{"repo": repo, "path": path, "head": body.Head}, res, err)
}

func (r *Router) worktreesFinishRemove(w http.ResponseWriter, req *http.Request, base map[string]any, res diskauto.WorktreeRemoveResult, err error) {
	var refusal *diskauto.WorktreeRefusal
	switch {
	case errors.Is(err, diskauto.ErrWorktreesBusy):
		base["outcome"] = "busy"
		r.worktreesAudit(req, "remove", base)
		worktreesConflict(w, "worktrees_busy", "Another run holds the worktrees lock. Try again later.")
		return
	case errors.Is(err, diskauto.ErrWorktreesNoRepo):
		base["outcome"] = "no_repo"
		r.worktreesAudit(req, "remove", base)
		worktreesConflict(w, "no_repo", worktreesNoRepo)
		return
	case errors.Is(err, diskauto.ErrWorktreesDryRun):
		base["outcome"] = "dry_run"
		r.worktreesAudit(req, "remove", base)
		worktreesConflict(w, "dry_run", "The engine ran as a dry run. Nothing was removed.")
		return
	case errors.As(err, &refusal):
		worktreesInvalidateView()
		base["outcome"], base["reason"] = "refused", refusal.Reason
		r.worktreesAudit(req, "remove", base)
		worktreesConflict(w, "worktree_kept", refusal.Reason)
		return
	case err != nil:
		worktreesInvalidateView()
		base["outcome"], base["error"] = "error", err.Error()
		r.worktreesAudit(req, "remove", base)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "the removal failed: " + err.Error()})
		return
	}
	worktreesInvalidateView()
	base["outcome"], base["removed"], base["archived"], base["archive"] = "ok", res.Removed, res.Archived, res.ArchiveLocation
	r.worktreesAudit(req, "remove", base)
	writeJSON(w, http.StatusOK, map[string]any{
		"removed": res.Removed, "archived": res.Archived, "archive": res.ArchiveLocation, "detail": res.Detail,
	})
}
