package server

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/emergency"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	emergencyGateTTL   = 5 * time.Second
	emergencyPathRetry = 2 * time.Second
	emergencyBodyMax   = 4 << 10
	emergencyLogEvery  = time.Minute
)

var emergencyTickEvery = 2 * time.Second

var emergencyGates = []string{"build", "test", "push"}

type emergencySession struct {
	ID       string
	Claude   bool
	Live     bool
	Activity time.Time
}

type emergencyTicket struct {
	Term   string
	Waited time.Duration
}

type emergencyDeps struct {
	now         func() time.Time
	sessions    func() []emergencySession
	transcript  func(id string) (string, bool)
	gateQueue   func() []emergencyTicket
	promptWaits func() map[string]time.Time
	dir         string
}

type emergencyRuntime struct {
	deps    emergencyDeps
	tracker *emergency.Tracker
	pause   *emergency.Pause

	tickMu     sync.Mutex
	writer     emergency.Writer
	tails      map[string]*emergencyTail
	gate       []emergencyTicket
	gateAt     time.Time
	lastLogAt  time.Time
	passes     int
	loopMu     sync.Mutex
	loopStop   chan struct{}
	loopDone   chan struct{}
	loopActive bool
}

type emergencyTail struct {
	tail     emergency.Tail
	follower emergency.PathFollower
	read     bool
}

func newEmergencyRuntime(deps emergencyDeps) *emergencyRuntime {
	e := &emergencyRuntime{
		deps:    deps,
		tracker: emergency.NewTracker(deps.now, emergency.NewLedger(deps.now)),
		pause:   emergency.NewPause(deps.now),
		writer:  emergency.Writer{Dir: deps.dir},
		tails:   map[string]*emergencyTail{},
	}
	e.tracker.Restore(emergency.LoadState(deps.dir))
	return e
}

func emergencyStoreDir() string {
	if testing.Testing() && os.Getenv("SIGMASHAKE_TEST_DIR") == "" && os.Getenv("SIGMASHAKE_HOME") == "" {
		return ""
	}
	return filepath.Join(config.Dir(), "terminal")
}

func (r *Router) emergencyDeps() emergencyDeps {
	return emergencyDeps{
		now:         time.Now,
		sessions:    r.emergencySessions,
		transcript:  emergencyTranscriptLookup(newEmergencySpawner(r)),
		gateQueue:   emergencyGateQueue,
		promptWaits: r.emergencyPromptWaits,
		dir:         emergencyStoreDir(),
	}
}

var newEmergencySpawner = newChatSpawner

func emergencyTranscriptLookup(sp *chatSpawner) func(id string) (string, bool) {
	return sp.TranscriptPath
}

func (r *Router) emergencyRT() *emergencyRuntime {
	r.emergencyOnce.Do(func() {
		if r.emergencyVal == nil {
			r.emergencyVal = newEmergencyRuntime(r.emergencyDeps())
		}
	})
	return r.emergencyVal
}

func (r *Router) startEmergencyLoopOutsideTests() {
	if testing.Testing() {
		return
	}
	r.emergencyRT().Start()
}

func (r *Router) stopEmergencyLoop() {
	if r != nil {
		r.emergencyRT().Stop()
	}
}

func (r *Router) emergencySessions() []emergencySession {
	if r.termHub == nil {
		return nil
	}
	list := r.termHub.List()
	out := make([]emergencySession, 0, len(list))
	for _, s := range list {
		act := s.Activity()
		if t := s.LastOutput(); t.After(act) {
			act = t
		}
		if t := s.OperatorInputAt(); t.After(act) {
			act = t
		}
		out = append(out, emergencySession{
			ID: s.ID, Claude: s.AgentSnapshot() == "claude", Live: !s.IsDormant(), Activity: act,
		})
	}
	return out
}

func (r *Router) emergencyPromptWaits() map[string]time.Time {
	starts := map[string]time.Time{}
	if r.acceptEngine == nil {
		return starts
	}
	note := func(id string, at time.Time) {
		if id == "" || at.IsZero() {
			return
		}
		if cur, ok := starts[id]; !ok || at.Before(cur) {
			starts[id] = at
		}
	}
	for _, h := range r.acceptEngine.Held() {
		note(h.SessionID, h.HeldAt)
	}
	for id, a := range r.acceptEngine.Activity() {
		if a.NeedsYou != nil && a.NeedsYou.Since > 0 {
			note(id, time.UnixMilli(a.NeedsYou.Since))
		}
	}
	return starts
}

var gateStatusJSON = func(gate string) []byte {
	if runtime.GOOS == "windows" {
		return nil
	}
	script := gateScriptPath()
	if script == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), gateStatusTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", script, "--status-json")
	winhide.Hide(cmd)
	cmd.Env = append(os.Environ(), "BUILD_GATE_NAME="+gate)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return out
}

func parseGateQueue(data []byte) []emergencyTicket {
	var raw struct {
		Queue []struct {
			Term    string  `json:"term"`
			WaitedS float64 `json:"waited_s"`
		} `json:"queue"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return nil
	}
	var out []emergencyTicket
	for _, q := range raw.Queue {
		if q.Term == "" || q.WaitedS < 0 {
			continue
		}
		out = append(out, emergencyTicket{Term: q.Term, Waited: time.Duration(q.WaitedS * float64(time.Second))})
	}
	return out
}

func emergencyGateQueue() []emergencyTicket {
	var out []emergencyTicket
	for _, g := range emergencyGates {
		//goperf:ignore GP003 the count is the sum of every gate queue, not known before the loop
		out = append(out, parseGateQueue(gateStatusJSON(g))...)
	}
	return out
}

func (e *emergencyRuntime) Tick() {
	e.tickMu.Lock()
	defer e.tickMu.Unlock()
	defer func() {
		if p := recover(); p != nil {
			log.Printf("[terminal/emergency] pass failed: %v", p)
		}
	}()
	e.passes++
	sessions := e.deps.sessions()
	infos := make(map[string]emergency.Info, len(sessions))
	for _, s := range sessions {
		info := emergency.Info{Live: s.Live, Activity: s.Activity}
		if s.Claude && s.Live {
			if mod := e.scan(s.ID); mod.After(info.Activity) {
				info.Activity = mod
			}
		}
		infos[s.ID] = info
	}
	for id := range e.tails {
		if in, ok := infos[id]; !ok || !in.Live {
			delete(e.tails, id)
		}
	}
	e.tracker.Sweep(infos)
	e.publishLocked()
}

func (e *emergencyRuntime) scan(id string) time.Time {
	t := e.tails[id]
	if t == nil {
		t = &emergencyTail{}
		e.tails[id] = t
	}
	now := e.deps.now()
	path := t.follower.Path(now, emergencyPathRetry, func() (string, bool) { return e.deps.transcript(id) })
	if path == "" {
		return time.Time{}
	}
	data, mod, ok := t.tail.Read(path)
	if !ok {
		t.follower.Lost()
		return time.Time{}
	}
	if len(data) > 0 || !t.read {
		e.tracker.Observe(id, emergency.ScanPrompts(data))
	}
	t.read = true
	return mod
}

func (e *emergencyRuntime) publishLocked() {
	now := e.deps.now()
	honored := e.tracker.Honored()
	ids := make([]string, len(honored))
	for i, h := range honored {
		ids[i] = h.ID
	}
	ps := e.pause.Eval(ids, e.pauseInputs(now, ids))
	if _, err := e.writer.Maybe(now, emergency.NewSnapshot(now, honored, ps)); err != nil {
		e.logErr(now, "write emergency.json", err)
	}
	if e.tracker.Dirty() {
		if err := emergency.SaveState(e.deps.dir, e.tracker.Export()); err != nil {
			e.logErr(now, "save emergency state", err)
		}
	}
}

func (e *emergencyRuntime) logErr(now time.Time, what string, err error) {
	if !e.lastLogAt.IsZero() && now.Sub(e.lastLogAt) < emergencyLogEvery {
		return
	}
	e.lastLogAt = now
	log.Printf("[terminal/emergency] %s: %v", what, err)
}

func (e *emergencyRuntime) pauseInputs(now time.Time, ids []string) emergency.PauseInputs {
	var in emergency.PauseInputs
	if len(ids) == 0 {
		return in
	}
	honored := make(map[string]bool, len(ids))
	for _, id := range ids {
		honored[id] = true
	}
	in.GateWait = map[string]time.Duration{}
	for _, tk := range e.gateTickets(now) {
		if honored[tk.Term] && tk.Waited >= in.GateWait[tk.Term] {
			in.GateWait[tk.Term] = tk.Waited
		}
	}
	in.PromptWait = map[string]time.Duration{}
	for id, start := range e.deps.promptWaits() {
		if honored[id] {
			in.PromptWait[id] = max(now.Sub(start), 0)
		}
	}
	return in
}

func (e *emergencyRuntime) gateTickets(now time.Time) []emergencyTicket {
	if e.gateAt.IsZero() || now.Sub(e.gateAt) >= emergencyGateTTL {
		e.gate, e.gateAt = e.deps.gateQueue(), now
	}
	age := now.Sub(e.gateAt)
	out := make([]emergencyTicket, len(e.gate))
	for i, tk := range e.gate {
		out[i] = emergencyTicket{Term: tk.Term, Waited: tk.Waited + age}
	}
	return out
}

func (e *emergencyRuntime) Start() {
	e.loopMu.Lock()
	defer e.loopMu.Unlock()
	if e.loopActive {
		return
	}
	e.loopActive = true
	e.loopStop, e.loopDone = make(chan struct{}), make(chan struct{})
	every := emergencyTickEvery
	stop, done := e.loopStop, e.loopDone
	go func() {
		defer close(done)
		t := time.NewTicker(every)
		defer t.Stop()
		e.Tick()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				e.Tick()
			}
		}
	}()
}

func (e *emergencyRuntime) Stop() {
	e.loopMu.Lock()
	if !e.loopActive {
		e.loopMu.Unlock()
		return
	}
	e.loopActive = false
	close(e.loopStop)
	done := e.loopDone
	e.loopMu.Unlock()
	<-done
}

func (e *emergencyRuntime) Snapshot() emergency.Snapshot {
	return emergency.NewSnapshot(e.deps.now(), e.tracker.Honored(), e.pause.State())
}

func (e *emergencyRuntime) Ledger() *emergency.Ledger { return e.tracker.Ledger() }

func (e *emergencyRuntime) End(id string) bool {
	ok := e.tracker.End(id)
	if ok {
		e.publishNow()
	}
	return ok
}

func (e *emergencyRuntime) Resume() {
	e.pause.Resume()
	e.publishNow()
}

func (e *emergencyRuntime) publishNow() {
	if !e.tickMu.TryLock() {
		return
	}
	defer e.tickMu.Unlock()
	e.publishLocked()
}

func (e *emergencyRuntime) fillRows(rows []terminalSessionJSON) {
	snap := e.Snapshot()
	since := make(map[string]string, len(snap.Sessions))
	for _, s := range snap.Sessions {
		since[s.ID] = s.Since
	}
	for i := range rows {
		if at, ok := since[rows[i].ID]; ok {
			v := at
			rows[i].Emergency, rows[i].EmergencySince = true, &v
			continue
		}
		rows[i].Paused = snap.Pause.Active
	}
}

func (r *Router) registerTerminalEmergency() {
	r.mux.HandleFunc("GET /api/terminal/emergency", r.handleTerminalEmergency)
	r.mux.HandleFunc("POST /api/terminal/emergency/end", r.handleTerminalEmergencyEnd)
	r.mux.HandleFunc("POST /api/terminal/emergency/resume", r.handleTerminalEmergencyResume)
}

func (r *Router) handleTerminalEmergency(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, r.emergencyRT().Snapshot())
}

func emergencyOperatorOnly(w http.ResponseWriter, req *http.Request) bool {
	p, ok := gatePluginFromContext(req)
	if !ok || p.Scope == browserPluginScopeTerminal || p.Scope == browserPluginScopeWorkspace {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]any{
		"error": "the emergency routes are for the dashboard operator; a plugin credential of this scope cannot call them",
	})
	return false
}

func (r *Router) handleTerminalEmergencyEnd(w http.ResponseWriter, req *http.Request) {
	if !emergencyOperatorOnly(w, req) {
		return
	}
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, emergencyBodyMax)).Decode(&body); err != nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "invalid JSON body")
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermMissingID, "id is required")
		return
	}
	if !r.emergencyRT().End(id) {
		writeTerminalError(w, http.StatusNotFound, errCodeTermNotFound, "not an honored emergency")
		return
	}
	log.Printf("[terminal/emergency] ended by the operator: session %s", id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (r *Router) handleTerminalEmergencyResume(w http.ResponseWriter, req *http.Request) {
	if !emergencyOperatorOnly(w, req) {
		return
	}
	_, _ = io.Copy(io.Discard, http.MaxBytesReader(w, req.Body, emergencyBodyMax))
	r.emergencyRT().Resume()
	log.Printf("[terminal/emergency] pause resumed by the operator")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type ledgerPort struct {
	chatbridge.AskPort
	led *emergency.Ledger
}

func (p ledgerPort) Write(id, text string) error {
	p.led.Note(id, text)
	return p.AskPort.Write(id, text)
}

type ledgerLanePort struct {
	ledgerPort
	chatbridge.InputLaner
}

func (r *Router) govAskPort() chatbridge.AskPort {
	port := terminalAskPort(r)
	wrapped := ledgerPort{AskPort: port, led: r.emergencyRT().Ledger()}
	if lane, ok := port.(chatbridge.InputLaner); ok {
		return ledgerLanePort{ledgerPort: wrapped, InputLaner: lane}
	}
	return wrapped
}
