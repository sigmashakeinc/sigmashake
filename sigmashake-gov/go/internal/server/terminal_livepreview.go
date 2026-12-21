package server

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	livePreviewStarting = "starting"
	livePreviewRunning  = "running"
	livePreviewExited   = "exited"
	livePreviewNone     = "none"

	livePreviewNoScript   = "no live or dev script"
	livePreviewTitlePfx   = "preview: "
	livePreviewCols       = 120
	livePreviewRows       = 30
	livePreviewPkgMax     = 1 << 20
	livePreviewExitMarker = "ssg-preview-exit"
	livePreviewReasonMax  = 200
	livePreviewKindGeng   = "geng"
	livePreviewGengFile   = "geng.project.json"
	livePreviewGengMax    = 4096
)

var livePreviewProjectRe = lazyRe(`^(sigmashake-[a-z0-9]+(?:-[a-z0-9]+)*)(\..+)?$`)

var livePreviewANSIRe = lazyRe(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()*+][0-~]|\x1b.`)

var livePreviewTaggedURLRe = lazyRe(`preview:\s*(http://(?:127\.0\.0\.1|localhost):\d+\S*)`)

var livePreviewAnyURLRe = lazyRe(`http://(?:127\.0\.0\.1|localhost):\d+\S*`)

var livePreviewExitRe = lazyRe(`\[` + livePreviewExitMarker + `:(\d{1,3})\]`)

var livePreviewPortInUseRe = lazyRe(`(?i)EADDRINUSE|address already in use`)

func livePreviewKey(cwd string) (key, project string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" || !filepath.IsAbs(cwd) {
		return "", ""
	}
	parts := strings.Split(filepath.ToSlash(filepath.Clean(cwd)), "/")
	for i, c := range parts {
		m := livePreviewProjectRe().FindStringSubmatch(c)
		if m == nil || m[1] == "sigmashake-mono" {
			continue
		}
		return filepath.FromSlash(strings.Join(parts[:i+1], "/")), m[1]
	}
	return "", ""
}

func livePreviewScript(dir string) string {
	f, err := os.Open(filepath.Join(dir, "package.json"))
	if err != nil {
		return ""
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, livePreviewPkgMax))
	if err != nil {
		return ""
	}
	var pkg struct {
		Scripts map[string]json.RawMessage `json:"scripts"`
	}
	if json.Unmarshal(raw, &pkg) != nil {
		return ""
	}
	for _, name := range []string{"live", "dev"} {
		var body string
		if json.Unmarshal(pkg.Scripts[name], &body) == nil && strings.TrimSpace(body) != "" {
			return name
		}
	}
	return ""
}

func livePreviewIsGeng(key string) bool {
	if key == "" {
		return false
	}
	raw, ok := livePreviewReadMarker(filepath.Join(key, livePreviewGengFile))
	return ok && livePreviewMarkerIsGeng(raw)
}

func livePreviewReadMarker(path string) ([]byte, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > livePreviewGengMax {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, livePreviewGengMax+1))
	if err != nil || len(raw) > livePreviewGengMax {
		return nil, false
	}
	return raw, true
}

func livePreviewMarkerIsGeng(raw []byte) bool {
	var marker struct {
		Geng json.RawMessage `json:"geng"`
	}
	if json.Unmarshal(raw, &marker) != nil {
		return false
	}
	var version float64
	return json.Unmarshal(marker.Geng, &version) == nil && version == 1
}

func livePreviewLaunchLine(f terminal.ShellFamily, script string) string {
	run := "bun run " + script
	if f == terminal.ShellPowerShell {
		return "try { " + run + " } finally { Write-Output (\"`n[" + livePreviewExitMarker + ":\" + $LASTEXITCODE + \"]\"); exit $LASTEXITCODE }"
	}
	return "sh -c 'trap : INT; " + run + "; rc=$?; printf \"\\n[" + livePreviewExitMarker + ":%s]\\n\" \"$rc\"; exit \"$rc\"'; exit"
}

func livePreviewStrip(out []byte) string {
	return livePreviewANSIRe().ReplaceAllString(string(out), "")
}

func livePreviewLoopback(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil {
		return false
	}
	if h := u.Hostname(); h != "127.0.0.1" && h != "localhost" {
		return false
	}
	port, err := strconv.Atoi(u.Port())
	return err == nil && port > 0 && port < 65536
}

func livePreviewTrimURL(raw string) string {
	return strings.TrimRight(raw, ".,;:)]}'\">")
}

func livePreviewScanURL(out []byte) string {
	text := livePreviewStrip(out)
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if m := livePreviewTaggedURLRe().FindStringSubmatch(line); m != nil {
			if u := livePreviewTrimURL(m[1]); livePreviewLoopback(u) {
				return u
			}
		}
	}
	for _, u := range livePreviewAnyURLRe().FindAllString(text, -1) {
		if u = livePreviewTrimURL(u); livePreviewLoopback(u) {
			return u
		}
	}
	return ""
}

func livePreviewScanExit(out []byte) (int, bool) {
	all := livePreviewExitRe().FindAllStringSubmatch(livePreviewStrip(out), -1)
	if len(all) == 0 {
		return 0, false
	}
	code, err := strconv.Atoi(all[len(all)-1][1])
	return code, err == nil
}

func livePreviewClip(line string) string {
	line = strings.TrimSpace(line)
	if r := []rune(line); len(r) > livePreviewReasonMax {
		return strings.TrimSpace(string(r[:livePreviewReasonMax]))
	}
	return line
}

func livePreviewExitReason(out []byte) (portInUse bool, reason string) {
	text := livePreviewStrip(out)
	if marks := livePreviewExitRe().FindAllStringIndex(text, -1); len(marks) > 0 {
		text = text[:marks[len(marks)-1][0]]
	}
	last := ""
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if livePreviewPortInUseRe().MatchString(line) {
			return true, livePreviewClip(line)
		}
		last = line
	}
	return false, livePreviewClip(last)
}

type livePreviewSession struct {
	ID        string
	Cwd       string
	PreviewOf string
	Live      bool
}

type livePreviewHost interface {
	Sessions() []livePreviewSession
	Start(key, project, script string) (string, error)
	Output(id string) (out []byte, live, known bool)
	Stop(id string)
	Changed()
}

type livePreviewEntry struct {
	key       string
	project   string
	script    string
	sessionID string
	state     string
	url       string
	exitCode  *int
	reason    string
	kind      string
	known     map[string]bool
}

type livePreviewJSON struct {
	Key       string  `json:"key"`
	Project   string  `json:"project"`
	Script    *string `json:"script"`
	SessionID *string `json:"sessionId"`
	State     string  `json:"state"`
	URL       *string `json:"url"`
	ExitCode  *int    `json:"exitCode"`
	Reason    string  `json:"reason,omitempty"`
	Kind      string  `json:"kind,omitempty"`
}

type livePreviewListJSON struct {
	Previews []livePreviewJSON `json:"previews"`
	Held     bool              `json:"held,omitempty"`
}

type livePreviewManager struct {
	mu          sync.Mutex
	host        livePreviewHost
	script      func(dir string) string
	allowed     func() bool
	entries     map[string]*livePreviewEntry
	kickMu      sync.Mutex
	kicking     bool
	dirty       bool
	panicLogged atomic.Bool
}

var livePreviewLogf = log.Printf

func (m *livePreviewManager) tick() {
	defer func() {
		if rec := recover(); rec != nil && m.panicLogged.CompareAndSwap(false, true) {
			livePreviewLogf("[terminal/livepreview] the tick hook recovered a panic; it logs no later panic: %v", rec)
		}
	}()
	m.reconcile()
}

func newLivePreviewManager(host livePreviewHost) *livePreviewManager {
	return &livePreviewManager{
		host:    host,
		script:  livePreviewScript,
		allowed: func() bool { return true },
		entries: map[string]*livePreviewEntry{},
	}
}

func (e *livePreviewEntry) json() livePreviewJSON {
	out := livePreviewJSON{Key: e.key, Project: e.project, State: e.state, ExitCode: e.exitCode, Reason: e.reason, Kind: e.kind}
	if e.script != "" {
		s := e.script
		out.Script = &s
	}
	if e.sessionID != "" {
		s := e.sessionID
		out.SessionID = &s
	}
	if e.url != "" {
		u := e.url
		out.URL = &u
	}
	return out
}

func (m *livePreviewManager) begin(e *livePreviewEntry) {
	e.script, e.sessionID, e.url, e.exitCode, e.reason = m.script(e.key), "", "", nil, ""
	e.kind = ""
	if livePreviewIsGeng(e.key) {
		e.kind = livePreviewKindGeng
	}
	if e.script == "" {
		e.state, e.reason = livePreviewNone, livePreviewNoScript
		return
	}
	id, err := m.host.Start(e.key, e.project, e.script)
	if err != nil {
		e.state, e.reason = livePreviewExited, err.Error()
		if isTermCapError(err) {
			e.reason = "live session cap reached; close a session to start the " + e.project + " preview"
		}
		return
	}
	e.sessionID, e.state = id, livePreviewStarting
}

func (m *livePreviewManager) refresh(e *livePreviewEntry) {
	if e.state != livePreviewStarting && e.state != livePreviewRunning {
		return
	}
	out, live, known := m.host.Output(e.sessionID)
	if code, ended := livePreviewScanExit(out); ended {
		e.state, e.url, e.exitCode = livePreviewExited, "", &code
		if code != 0 {
			e.reason = m.exitReasonLocked(e, out)
		}
		return
	}
	if !known || !live {
		e.state, e.url = livePreviewExited, ""
		return
	}
	if e.url == "" {
		if u := livePreviewScanURL(out); u != "" {
			e.url, e.state = u, livePreviewRunning
		}
	}
}

func (m *livePreviewManager) exitReasonLocked(e *livePreviewEntry, out []byte) string {
	portInUse, reason := livePreviewExitReason(out)
	if !portInUse {
		return reason
	}
	reason = "port in use: " + reason
	keys := make([]string, 0, len(m.entries))
	for key := range m.entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		o := m.entries[key]
		if o == e || o.project != e.project {
			continue
		}
		if o.state == livePreviewStarting || o.state == livePreviewRunning {
			return reason + " (the " + e.project + " preview of " + o.key + " runs)"
		}
	}
	return reason
}

type livePreviewDemand struct {
	live     map[string][]string
	present  map[string]bool
	projects map[string]string
}

func (m *livePreviewManager) demand() livePreviewDemand {
	d := livePreviewDemand{live: map[string][]string{}, present: map[string]bool{}, projects: map[string]string{}}
	if !m.allowed() {
		return d
	}
	for _, s := range m.host.Sessions() {
		if s.PreviewOf != "" {
			continue
		}
		key, project := livePreviewKey(s.Cwd)
		if key == "" {
			continue
		}
		d.present[key] = true
		d.projects[key] = project
		if s.Live {
			d.live[key] = append(d.live[key], s.ID)
		}
	}
	return d
}

func hasNewID(ids []string, known map[string]bool) bool {
	for _, id := range ids {
		if !known[id] {
			return true
		}
	}
	return false
}

func idSet(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

func (m *livePreviewManager) signatureLocked() string {
	keys := make([]string, 0, len(m.entries))
	for key := range m.entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, key := range keys {
		e := m.entries[key]
		code := ""
		if e.exitCode != nil {
			code = strconv.Itoa(*e.exitCode)
		}
		b.WriteString(strings.Join([]string{e.key, e.sessionID, e.state, e.url, code, e.reason, e.kind}, "\x1f"))
		b.WriteByte('\x1e')
	}
	return b.String()
}

func (m *livePreviewManager) reconcile() {
	if m.host == nil {
		return
	}
	if m.reconcileOnce() {
		m.host.Changed()
	}
}

func (m *livePreviewManager) reconcileOnce() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	before := m.signatureLocked()
	m.reconcileLocked()
	return m.signatureLocked() != before
}

func (m *livePreviewManager) reconcileLocked() {
	d := m.demand()
	for key, e := range m.entries {
		if !d.present[key] {
			if e.sessionID != "" {
				m.host.Stop(e.sessionID)
			}
			delete(m.entries, key)
		}
	}
	for key, ids := range d.live {
		e := m.entries[key]
		if e == nil {
			e = &livePreviewEntry{key: key, project: d.projects[key]}
			m.entries[key] = e
			m.begin(e)
		} else {
			m.refresh(e)
			if (e.state == livePreviewExited || e.state == livePreviewNone) && hasNewID(ids, e.known) {
				m.restartLocked(e)
			}
		}
		e.known = idSet(ids)
	}
	m.reapOrphansLocked()
}

func (m *livePreviewManager) restartLocked(e *livePreviewEntry) {
	if e.sessionID != "" {
		m.host.Stop(e.sessionID)
	}
	m.begin(e)
}

func (m *livePreviewManager) reapOrphansLocked() {
	owned := make(map[string]bool, len(m.entries))
	for _, e := range m.entries {
		if e.sessionID != "" {
			owned[e.sessionID] = true
		}
	}
	for _, s := range m.host.Sessions() {
		if s.PreviewOf != "" && !owned[s.ID] {
			m.host.Stop(s.ID)
		}
	}
}

func (m *livePreviewManager) snapshot() []livePreviewJSON {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]livePreviewJSON, 0, len(m.entries))
	for _, e := range m.entries {
		out = append(out, e.json())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

type livePreviewRestartResult int

const (
	livePreviewRestarted livePreviewRestartResult = iota
	livePreviewUnknown
	livePreviewBusy
)

func (m *livePreviewManager) restart(key string) (livePreviewJSON, livePreviewRestartResult) {
	m.reconcile()
	row, res := m.restartEntry(key)
	if res == livePreviewRestarted && m.host != nil {
		m.host.Changed()
	}
	return row, res
}

func (m *livePreviewManager) restartEntry(key string) (livePreviewJSON, livePreviewRestartResult) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entries[key]
	if e == nil {
		return livePreviewJSON{}, livePreviewUnknown
	}
	if e.state == livePreviewStarting || e.state == livePreviewRunning {
		return e.json(), livePreviewBusy
	}
	m.restartLocked(e)
	return e.json(), livePreviewRestarted
}

func (m *livePreviewManager) kick(r *Router) {
	if m.host == nil {
		return
	}
	m.kickMu.Lock()
	if m.kicking {
		m.dirty = true
		m.kickMu.Unlock()
		return
	}
	m.kicking = true
	m.kickMu.Unlock()
	release := func() {
		m.kickMu.Lock()
		m.kicking, m.dirty = false, false
		m.kickMu.Unlock()
	}
	if !r.tokenomicsGo(func(context.Context) {
		finished := false
		defer func() {
			if !finished {
				release()
			}
		}()
		for {
			m.reconcile()
			m.kickMu.Lock()
			if !m.dirty {
				m.kicking = false
				m.kickMu.Unlock()
				finished = true
				return
			}
			m.dirty = false
			m.kickMu.Unlock()
		}
	}) {
		release()
	}
}

var livePreviewManagers sync.Map

var livePreviewIdle = newLivePreviewManager(nil)

func (r *Router) livePreview() *livePreviewManager {
	if v, ok := livePreviewManagers.Load(r); ok {
		return v.(*livePreviewManager)
	}
	if testing.Testing() {
		return livePreviewIdle
	}
	v, _ := livePreviewManagers.LoadOrStore(r, newLivePreviewManager(&routerLivePreviewHost{r: r}))
	return v.(*livePreviewManager)
}

func (r *Router) livePreviewKick() {
	r.livePreview().kick(r)
}

func (r *Router) registerLivePreview() {
	r.mux.HandleFunc("GET /api/terminal/previews", r.handleLivePreviewList)
	r.mux.HandleFunc("POST /api/terminal/previews/restart", r.handleLivePreviewRestart)
	if !testing.Testing() {
		m := r.livePreview()
		r.termHub.AddTickHook(func() {
			m.tick()
		})
	}
}

func (r *Router) handleLivePreviewList(w http.ResponseWriter, _ *http.Request) {
	m := r.livePreview()
	m.reconcile()
	writeJSON(w, http.StatusOK, livePreviewListJSON{Previews: m.snapshot(), Held: livePreviewHeld()})
}

func livePreviewHeld() bool {
	return terminalPreviewHeld(os.Executable, os.Getenv("SSG_MAS"))
}

type livePreviewRestartRequest struct {
	Key string `json:"key"`
}

func (r *Router) handleLivePreviewRestart(w http.ResponseWriter, req *http.Request) {
	var body livePreviewRestartRequest
	if err := decodeJSONBody(w, req, &body); err != nil || strings.TrimSpace(body.Key) == "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, `body must be {"key":"<project dir>"}`)
		return
	}
	row, res := r.livePreview().restart(body.Key)
	switch res {
	case livePreviewUnknown:
		writeTerminalError(w, http.StatusNotFound, errCodeTermNotFound, "no preview for that project")
	case livePreviewBusy:
		writeJSON(w, http.StatusConflict, map[string]any{"error": "the preview is still running", "preview": row})
	default:
		writeJSON(w, http.StatusOK, row)
	}
}
