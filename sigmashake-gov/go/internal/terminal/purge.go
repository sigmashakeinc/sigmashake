package terminal

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/netallow"
)

var sessionEndHook atomic.Pointer[func(id string)]

func SetSessionEndHook(f func(id string)) { sessionEndHook.Store(&f) }

func runSessionEndHook(id string) {
	if f := sessionEndHook.Load(); f != nil {
		(*f)(id)
	}
}

type PurgeFile struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Kept  string `json:"kept,omitempty"`
}

type PurgeReport struct {
	Sessions   []string       `json:"sessions"`
	Files      []PurgeFile    `json:"files"`
	FreedBytes int64          `json:"freedBytes"`
	DryRun     bool           `json:"dryRun"`
	Kept       []PurgeKept    `json:"kept"`
	KeptBy     map[string]int `json:"keptBy"`
}

type PurgeKept struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

func purgeKeptReport(kept map[string]string) ([]PurgeKept, map[string]int) {
	list := make([]PurgeKept, 0, len(kept))
	by := map[string]int{}
	for id, why := range kept {
		list = append(list, PurgeKept{ID: id, Reason: why})
		by[why]++
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list, by
}

const (
	purgeTokensDefaultURL = "http://127.0.0.1:7913/api/ingested"
	purgeSweepQuiet       = 10 * time.Minute
	purgeCloseQuiet       = 30 * time.Second
	purgeRetryBudget      = 10 * time.Minute
	purgeBackoffFirst     = 2 * time.Second
	purgeBackoffMax       = time.Minute
)

var (
	purgeTokensURL = purgeTokensDefaultURL
	purgeHTTP      = &http.Client{
		Timeout: 3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	purgeSleep           = time.Sleep
	purgeListClaudeProcs = platformPurgeClaudeProcs
	purgeClaudePids      = platformPurgeClaudePids
)

type purgeProc struct {
	pid  int
	argv []string
}

type purgeSnapshot struct {
	id         string
	uuids      []string
	dirs       []string
	scope      string
	claudePids []int
}

func purgeUUID(name string) bool {
	return ValidAgentSessionID(name) && claudeUUIDPattern().MatchString(name)
}

func (h *Hub) purgeSnapshotOf(s *Session) *purgeSnapshot {
	snap := &purgeSnapshot{id: s.ID, scope: purgePaneScope(s)}
	hook, _ := claudeHookLookup(s.ID)
	for _, u := range []string{s.AgentSessionIDSnapshot(), hook.sessionID} {
		if purgeUUID(u) && !slices.Contains(snap.uuids, u) {
			snap.uuids = append(snap.uuids, u)
		}
	}
	snap.dirs = s.claudeTranscriptDirs()
	if hook.slot != "" {
		if a, err := ActiveClaudeAccountStore().Get(hook.slot); err == nil && validClaudeConfigDir(a.ConfigDir) {
			snap.dirs = append(snap.dirs, a.ConfigDir)
		}
	}
	snap.claudePids = purgeClaudePids(s)
	return snap
}

func purgePaneScope(s *Session) string {
	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	if sc, ok := pty.(paneScoper); ok {
		return sc.PaneScope()
	}
	return ""
}

func (h *Hub) purgeStopTree(snap *purgeSnapshot) {
	if scope := snap.scope; scope != "" && scope != paneSelfScope() && paneStopUnits([]string{scope}) {
		return
	}
	purgeSignalPids(h, snap)
}

func (s *Session) isKilled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.killed
}

func (h *Hub) Kill(id string) bool {
	snap, ok := h.killAndForget(id)
	if !ok {
		return false
	}
	if len(snap.uuids) > 0 {
		h.goBackground(func() { h.purgeAfterClose(snap) })
	}
	return true
}

func (h *Hub) killAndForget(id string) (snap *purgeSnapshot, ok bool) {
	snap, _, ok = h.killAndForgetIf(id, nil)
	return snap, ok
}

func (h *Hub) killAndForgetIf(id string, g *killGuard) (snap *purgeSnapshot, why string, ok bool) {
	h.mu.RLock()
	s := h.sessions[id]
	h.mu.RUnlock()
	if s == nil {
		return nil, "", false
	}
	snap = h.purgeSnapshotOf(s)
	if g != nil {
		switch s.killWith(*g) {
		case killKept:
			return nil, keptChanged, false
		case killWoke:
			return nil, keptWoke, false
		}
	}
	h.mu.Lock()
	s, ok = h.sessions[id]
	if ok {
		delete(h.sessions, id)
	}
	h.mu.Unlock()
	if !ok {
		return nil, "", false
	}
	s.kill()
	forgetClaudeHookState(id)
	netallow.ForgetDefault(id)
	runSessionEndHook(id)
	h.killAndCleanPersist(id)
	h.forgetSessionInWorkspaces(id)
	h.bumpSessionsRev()
	h.purgeStopTree(snap)
	hibernateStateFor(h).remove(id)
	return snap, "", true
}

func (h *Hub) purgeAfterClose(snap *purgeSnapshot) {
	var waited time.Duration
	for attempt := 0; ; attempt++ {
		files, retry := h.purgeRun(snap.dirs, snap.uuids, purgeCloseQuiet, nil, false)
		deleted, freed, why := purgeSummarize(files)
		if !retry {
			if deleted > 0 {
				log.Printf("[terminal/purge] session %s: deleted %d conversation file(s), %d bytes", short8(snap.id), deleted, freed)
			}
			return
		}
		pause := purgeBackoff(attempt)
		if waited+pause > purgeRetryBudget {
			log.Printf("[terminal/purge] session %s: kept %d conversation file(s): %s", short8(snap.id), len(files)-deleted, why)
			return
		}
		purgeSleep(pause)
		waited += pause
	}
}

func purgeBackoff(attempt int) time.Duration {
	if attempt > 5 {
		return purgeBackoffMax
	}
	return min(purgeBackoffFirst<<attempt, purgeBackoffMax)
}

func purgeSummarize(files []PurgeFile) (deleted int, freed int64, why string) {
	why = "unknown"
	for _, f := range files {
		switch {
		case f.Kept == "":
			deleted++
			freed += f.Bytes
		case why == "unknown":
			why = f.Kept
		}
	}
	return deleted, freed, why
}

func (h *Hub) PurgeNotLive(dryRun bool) PurgeReport {
	rep := PurgeReport{Sessions: []string{}, Files: []PurgeFile{}, DryRun: dryRun}
	ids, kept := h.purgeNotLiveSessions()
	skip := map[string]bool{}
	for _, id := range ids {
		if dryRun {
			skip[id] = true
		} else if ok, why := h.purgeEnd(id); !ok {
			if why != "" {
				kept[id] = why
			}
			continue
		}
		rep.Sessions = append(rep.Sessions, id)
	}
	rep.Kept, rep.KeptBy = purgeKeptReport(kept)
	files, _ := h.purgeRun(h.purgeKnownDirs(), nil, purgeSweepQuiet, skip, dryRun)
	rep.Files = append(rep.Files, files...)
	sort.Slice(rep.Files, func(i, j int) bool { return rep.Files[i].Path < rep.Files[j].Path })
	_, rep.FreedBytes, _ = purgeSummarize(rep.Files)
	return rep
}

func (h *Hub) purgeNotLiveSessions() (ids []string, kept map[string]string) {
	kept = map[string]string{}
	sessions := h.List()
	if h.SweepActive() {
		for _, s := range sessions {
			kept[s.ID] = keptBootRestore
		}
		return nil, kept
	}
	var hand []purgeFirst
	for _, s := range sessions {
		switch class, why := h.purgeClassify(s); class {
		case purgeEndNow:
			ids = append(ids, s.ID)
		case purgeEndIfIdle:
			if cpu, ok := purgeShellCPU(s); ok {
				hand = append(hand, purgeFirst{s: s, cpu: cpu})
			} else {
				kept[s.ID] = keptCPUUnread
			}
		default:
			kept[s.ID] = why
		}
	}
	more, why := h.purgeSecondSample(hand)
	for id, w := range why {
		kept[id] = w
	}
	return append(ids, more...), kept
}

type purgeClass int

const (
	purgeStays purgeClass = iota
	purgeEndNow
	purgeEndIfIdle
)

func (h *Hub) purgeClassify(s *Session) (purgeClass, string) {
	if s.HumanClientCount() > 0 {
		return purgeStays, keptClient
	}
	if s.Recovering() {
		return purgeStays, keptRestore
	}
	if shown, known := h.purgeShown(s.ID); !known {
		return purgeStays, keptShownUnknown
	} else if shown {
		return purgeStays, keptShown
	}
	switch {
	case purgeRanAgent(s):
		if purgeAgentEnded(s) {
			return purgeEndNow, ""
		}
		return purgeStays, keptAgentLive
	case s.isDormant():
		return purgeEndNow, ""
	}
	if why := purgeHandWhy(s); why != "" {
		return purgeStays, why
	}
	return purgeEndIfIdle, ""
}

func (h *Hub) purgeShown(id string) (shown, known bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	live := 0
	for _, ws := range h.workspaces {
		for leaf := range ws.leafIDs() {
			if leaf == id {
				return true, true
			}
			if _, held := h.sessions[leaf]; held {
				live++
			}
		}
	}
	return false, live > 0
}

type purgeFirst struct {
	s   *Session
	cpu uint64
}

func (h *Hub) purgeSecondSample(first []purgeFirst) (ids []string, kept map[string]string) {
	if len(first) == 0 {
		return nil, nil
	}
	purgeSleep(purgeSampleGap)
	kept = map[string]string{}
	for _, f := range first {
		cpu, ok := purgeShellCPU(f.s)
		switch {
		case !ok:
			kept[f.s.ID] = keptCPUUnread
		case cpu != f.cpu:
			kept[f.s.ID] = keptCPUUsed
		default:
			if why := h.purgeWhy(f.s); why != "" {
				kept[f.s.ID] = why
			} else {
				ids = append(ids, f.s.ID)
			}
		}
	}
	return ids, kept
}

func purgeAgentEnded(s *Session) bool {
	_, exited := s.ClaudeExitedSnapshot()
	return s.isDormant() || exited
}

func (h *Hub) purgeWhy(s *Session) string {
	_, why := h.purgeClassify(s)
	return why
}

func (h *Hub) purgeEnd(id string) (ok bool, why string) {
	purgeBeforeKill(id)
	s := h.Get(id)
	if s == nil {
		return false, ""
	}
	expect := killExpect{dormant: s.isDormant()}
	if why := h.purgeWhy(s); why != "" {
		return false, why
	}
	purgeAfterCheck(id)
	g := killGuard{humanClient: true, expect: &expect}
	_, why, ok = h.killAndForgetIf(id, &g)
	return ok, why
}

func purgeRanAgent(s *Session) bool {
	return s.AgentSnapshot() != "" || ValidAgentSessionID(s.AgentSessionIDSnapshot())
}

func (h *Hub) purgeDefaultDir() string {
	if h.claudeHome != "" {
		return filepath.Join(h.claudeHome, ".claude")
	}
	return ActiveClaudeAccountStore().claudeHome
}

func (h *Hub) purgeKnownDirs() []string {
	var dirs []string
	add := func(d string) {
		if validClaudeConfigDir(d) && !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	add(h.purgeDefaultDir())
	if accts, err := ActiveClaudeAccountStore().List(); err == nil {
		for _, a := range accts {
			add(a.ConfigDir)
		}
	}
	for _, s := range h.List() {
		for _, d := range s.claudeTranscriptDirs() {
			add(d)
		}
	}
	return dirs
}

func (h *Hub) purgeHeld(skip map[string]bool) map[string]bool {
	held := map[string]bool{}
	h.mu.RLock()
	sessions := make([]*Session, 0, len(h.sessions))
	for id, s := range h.sessions {
		if !skip[id] {
			sessions = append(sessions, s)
		}
	}
	h.mu.RUnlock()
	for _, s := range sessions {
		held[s.AgentSessionIDSnapshot()] = true
		if hook, ok := claudeHookLookup(s.ID); ok {
			held[hook.sessionID] = true
		}
		if info, ok := s.ClaudeExitedSnapshot(); ok {
			held[info.ConversationID] = true
		}
	}
	return held
}

func purgeRunning(procs []purgeProc, cfgs []string) map[string]bool {
	live := map[string]bool{}
	pids := map[int]bool{}
	for _, p := range procs {
		pids[p.pid] = true
		for _, a := range p.argv {
			if u, ok := purgeArgUUID(a); ok {
				live[u] = true
			}
		}
	}
	seen := map[string]bool{}
	for _, cfg := range cfgs {
		real, err := filepath.EvalSymlinks(cfg)
		if err != nil || !validClaudeConfigDir(cfg) || seen[real] {
			continue
		}
		seen[real] = true
		purgeSessionFiles(real, pids, live)
	}
	return live
}

func purgeArgUUID(a string) (string, bool) {
	if i := strings.IndexByte(a, '='); i > 0 && strings.HasPrefix(a, "--") {
		a = a[i+1:]
	}
	return NormalizeResumeSessionID(a)
}

func purgeSessionFiles(cfg string, pids map[int]bool, live map[string]bool) {
	dir := filepath.Join(cfg, "sessions")
	for _, e := range purgeReadDir(dir) {
		name, isJSON := strings.CutSuffix(e.Name(), ".json")
		pid, err := strconv.Atoi(name)
		if !isJSON || err != nil || !pids[pid] {
			continue
		}
		if sid := purgeSessionFileID(filepath.Join(dir, e.Name())); sid != "" {
			live[sid] = true
		}
	}
}

func purgeSessionFileID(path string) string {
	raw, err := readCapped(path)
	if err != nil {
		return ""
	}
	var f claudeSessionFile
	if json.Unmarshal(raw, &f) != nil {
		return ""
	}
	return f.SessionID
}

type purgeDirs struct{ projects, env, history, todos []string }

func purgeBases(cfgs []string) purgeDirs {
	var b purgeDirs
	seen := map[string]bool{}
	add := func(list *[]string, cfg, name string) {
		real, err := filepath.EvalSymlinks(filepath.Join(cfg, name))
		if err != nil || seen[real] {
			return
		}
		if fi, err := os.Stat(real); err != nil || !fi.IsDir() {
			return
		}
		seen[real] = true
		*list = append(*list, real)
	}
	for _, cfg := range cfgs {
		if !validClaudeConfigDir(cfg) {
			continue
		}
		add(&b.projects, cfg, "projects")
		add(&b.env, cfg, "session-env")
		add(&b.history, cfg, "file-history")
		add(&b.todos, cfg, "todos")
	}
	return b
}

func purgeIndex(b purgeDirs, only []string) map[string][]string {
	idx := map[string][]string{}
	scan := func(dirs []string, uuidOf func(fs.DirEntry) string) {
		for _, dir := range dirs {
			for _, e := range purgeReadDir(dir) {
				if u := uuidOf(e); u != "" && (only == nil || slices.Contains(only, u)) {
					idx[u] = append(idx[u], filepath.Join(dir, e.Name()))
				}
			}
		}
	}
	scan(purgeProjectDirs(b.projects), purgeProjectEntryUUID)
	scan(slices.Concat(b.env, b.history), purgeFlatEntryUUID)
	scan(b.todos, purgeTodoEntryUUID)
	return idx
}

func purgeProjectDirs(projects []string) []string {
	var dirs []string
	for _, p := range projects {
		for _, pe := range purgeReadDir(p) {
			if pe.IsDir() {
				dirs = append(dirs, filepath.Join(p, pe.Name()))
			}
		}
	}
	return dirs
}

func purgeNameUUID(name string) string {
	if purgeUUID(name) {
		return name
	}
	return ""
}

func purgeProjectEntryUUID(e fs.DirEntry) string {
	switch {
	case e.IsDir():
		return purgeNameUUID(e.Name())
	case e.Type().IsRegular():
		if name, ok := strings.CutSuffix(e.Name(), ".jsonl"); ok {
			return purgeNameUUID(name)
		}
	}
	return ""
}

func purgeFlatEntryUUID(e fs.DirEntry) string {
	if e.IsDir() || e.Type().IsRegular() {
		return purgeNameUUID(e.Name())
	}
	return ""
}

func purgeTodoEntryUUID(e fs.DirEntry) string {
	name, ok := strings.CutSuffix(e.Name(), ".json")
	if !ok || !e.Type().IsRegular() || len(name) < 36 {
		return ""
	}
	if rest := name[36:]; rest != "" && rest[0] != '-' {
		return ""
	}
	return purgeNameUUID(name[:36])
}

func purgeReadDir(dir string) []fs.DirEntry {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	return entries
}

func purgeMeasure(path string) (size int64, newest time.Time, jsonl []string) {
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		size += info.Size()
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		if strings.HasSuffix(p, ".jsonl") {
			jsonl = append(jsonl, p)
		}
		return nil
	})
	return size, newest, jsonl
}

type purgeCtx struct {
	held, running map[string]bool
	quiet         time.Duration
	procsOK       bool
	dryRun        bool
}

func (h *Hub) purgeRun(cfgs, only []string, quiet time.Duration, skip map[string]bool, dryRun bool) (files []PurgeFile, retry bool) {
	idx := purgeIndex(purgeBases(cfgs), only)
	if len(idx) == 0 {
		return nil, false
	}
	procs, procsOK := purgeListClaudeProcs(h.claudeProcRoot)
	c := purgeCtx{
		held:    h.purgeHeld(skip),
		running: purgeRunning(procs, slices.Concat(cfgs, h.purgeKnownDirs())),
		procsOK: procsOK,
		quiet:   quiet,
		dryRun:  dryRun,
	}
	uuids := make([]string, 0, len(idx))
	for u := range idx {
		uuids = append(uuids, u)
	}
	sort.Strings(uuids)
	for _, u := range uuids {
		f, again := c.conversation(u, idx[u])
		files = append(files, f...)
		retry = retry || again
	}
	return files, retry
}

func (c purgeCtx) conversation(uuid string, paths []string) (files []PurgeFile, retry bool) {
	jsonl := make([]string, 0, len(paths))
	var newest time.Time
	for _, p := range paths {
		size, mt, js := purgeMeasure(p)
		files = append(files, PurgeFile{Path: p, Bytes: size})
		jsonl = append(jsonl, js...)
		if mt.After(newest) {
			newest = mt
		}
	}
	why, retry := c.keepReason(uuid, newest, jsonl)
	for i := range files {
		switch {
		case why != "":
			files[i].Kept = why
		case !c.dryRun:
			if err := os.RemoveAll(files[i].Path); err != nil {
				files[i].Kept = "the delete failed"
			}
		}
	}
	return files, retry
}

func (c purgeCtx) keepReason(uuid string, newest time.Time, jsonl []string) (why string, retry bool) {
	switch {
	case c.held[uuid]:
		return "another session holds this conversation", false
	case !c.procsOK:
		return "the process list could not be read", true
	case c.running[uuid]:
		return "a running claude process uses this conversation", true
	case time.Since(newest) < c.quiet:
		return "a file of this conversation changed in the last " + c.quiet.String(), true
	}
	for _, f := range jsonl {
		ok, err := purgeTokensIngested(f)
		if err != nil {
			return "sigmashake-tokens is not reachable", true
		}
		if !ok {
			return "sigmashake-tokens has not ingested this conversation yet", true
		}
	}
	return "", false
}

func purgeTokensIngested(path string) (bool, error) {
	if testing.Testing() && purgeTokensURL == purgeTokensDefaultURL {
		return false, nil
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, purgeTokensURL+"?"+url.Values{"path": {path}}.Encode(), nil)
	if err != nil {
		return false, err
	}
	resp, err := purgeHTTP.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("tokens answered %d", resp.StatusCode)
	}
	var body struct {
		Ingested bool `json:"ingested"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body); err != nil {
		return false, err
	}
	return body.Ingested, nil
}
