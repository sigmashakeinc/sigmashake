package terminal

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"
)

const (
	HibernateReasonNotFound    = "not_found"
	HibernateReasonNotLive     = "not_live"
	HibernateReasonNotAgent    = "not_agent"
	HibernateReasonUnsupported = "unsupported"
	HibernateReasonNoResume    = "no_resume"
	HibernateReasonNotRunning  = "not_running"
	HibernateReasonBusy        = "busy"
	HibernateReasonWaiting     = "waiting"
	HibernateReasonActive      = "active"
	HibernateReasonNotExited   = "not_exited"
	HibernateReasonNotClosed   = "not_closed"
	HibernateReasonFailed      = "failed"
)

const (
	hibernateDormantWait      = 3 * time.Second
	hibernateDormantPoll      = 20 * time.Millisecond
	hibernateMemCacheTTL      = 5 * time.Second
	hibernateRegistryFile     = "hibernated.json"
	hibernateRegistryVersion  = 1
	hibernateRegistryMaxBytes = 1 << 20
	hibernateReapGrace        = 500 * time.Millisecond
)

type HibernateError struct {
	Code string
	Msg  string
}

func (e *HibernateError) Error() string { return e.Msg }

func hibErr(code, msg string) error { return &HibernateError{Code: code, Msg: msg} }

func HibernateReasonCode(err error) string {
	var he *HibernateError
	if errors.As(err, &he) {
		return he.Code
	}
	return HibernateReasonFailed
}

type HibernateMem struct {
	RSSBytes  uint64
	SwapBytes uint64
}

func (m HibernateMem) Total() uint64 { return m.RSSBytes + m.SwapBytes }

type HibernateSeams struct {
	Supported    func() bool
	LiveAgent    func(*Session) string
	Busy         func(*Session) (busy, waiting bool)
	Transcript   func(s *Session, sessionID string) bool
	ExitTUI      func(*Session) error
	Mem          func(*Session) (HibernateMem, bool)
	SnapshotTree func(*Session) func() int
	Now          func() time.Time
	Sleep        func(time.Duration)
}

var (
	hibernateSeamMu sync.RWMutex
	hibernateSeamV  HibernateSeams
)

func SetHibernateSeamsForTest(sm HibernateSeams) (restore func()) {
	hibernateSeamMu.Lock()
	old := hibernateSeamV
	next := old
	if sm.Supported != nil {
		next.Supported = sm.Supported
	}
	if sm.LiveAgent != nil {
		next.LiveAgent = sm.LiveAgent
	}
	if sm.Busy != nil {
		next.Busy = sm.Busy
	}
	if sm.Transcript != nil {
		next.Transcript = sm.Transcript
	}
	if sm.ExitTUI != nil {
		next.ExitTUI = sm.ExitTUI
	}
	if sm.Mem != nil {
		next.Mem = sm.Mem
	}
	if sm.SnapshotTree != nil {
		next.SnapshotTree = sm.SnapshotTree
	}
	if sm.Now != nil {
		next.Now = sm.Now
	}
	if sm.Sleep != nil {
		next.Sleep = sm.Sleep
	}
	hibernateSeamV = next
	hibernateSeamMu.Unlock()
	return func() {
		hibernateSeamMu.Lock()
		hibernateSeamV = old
		hibernateSeamMu.Unlock()
	}
}

func resolveHibernateSeams() HibernateSeams {
	hibernateSeamMu.RLock()
	sm := hibernateSeamV
	hibernateSeamMu.RUnlock()
	if sm.Supported == nil {
		sm.Supported = func() bool { return runtime.GOOS == "linux" }
	}
	if sm.LiveAgent == nil {
		sm.LiveAgent = func(s *Session) string { return claudeLiveAgentFresh(s) }
	}
	if sm.Busy == nil {
		sm.Busy = claudeAutoBusyDetail
	}
	if sm.Transcript == nil {
		sm.Transcript = func(s *Session, sid string) bool {
			return claudeTranscriptPresent(s.claudeTranscriptDirs(), sid)
		}
	}
	if sm.ExitTUI == nil {
		sm.ExitTUI = func(s *Session) error { return s.exitClaudeTUI(false) }
	}
	if sm.Mem == nil {
		sm.Mem = sessionTreeMem
	}
	if sm.SnapshotTree == nil {
		sm.SnapshotTree = snapshotSessionTree
	}
	if sm.Now == nil {
		sm.Now = time.Now
	}
	if sm.Sleep == nil {
		sm.Sleep = time.Sleep
	}
	return sm
}

func hibernateNow() time.Time {
	hibernateSeamMu.RLock()
	now := hibernateSeamV.Now
	hibernateSeamMu.RUnlock()
	if now == nil {
		return time.Now()
	}
	return now()
}

func HibernateSupported() bool { return resolveHibernateSeams().Supported() }

func HibernateMemorySupported() bool {
	switch runtime.GOOS {
	case "linux", "darwin", "windows":
		return true
	}
	return false
}

type hibernateEntry struct {
	At      time.Time
	pending bool
}

type hibernateMemEntry struct {
	at  time.Time
	mem HibernateMem
	ok  bool
}

type hibernateState struct {
	mu    sync.Mutex
	opMu  sync.Mutex
	path  string
	ids   map[string]*hibernateEntry
	input map[string]time.Time
	mem   map[string]hibernateMemEntry
}

var hibernateStates sync.Map

func hibernateStateFor(h *Hub) *hibernateState {
	if h == nil {
		return nil
	}
	if v, ok := hibernateStates.Load(h); ok {
		return v.(*hibernateState)
	}
	st := &hibernateState{
		ids:   map[string]*hibernateEntry{},
		input: map[string]time.Time{},
		mem:   map[string]hibernateMemEntry{},
	}
	if h.st != nil && h.st.root != "" {
		st.path = filepath.Join(h.st.root, hibernateRegistryFile)
		st.load()
	}
	actual, _ := hibernateStates.LoadOrStore(h, st)
	return actual.(*hibernateState)
}

type hibernateFile struct {
	Version  int                `json:"version"`
	Sessions []hibernateFileRow `json:"sessions"`
}

type hibernateFileRow struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
}

func (st *hibernateState) load() {
	f, err := os.Open(st.path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("[terminal/hibernate] open registry: %v", err)
		}
		return
	}
	defer f.Close()
	var doc hibernateFile
	dec := json.NewDecoder(io.LimitReader(f, hibernateRegistryMaxBytes))
	if err := dec.Decode(&doc); err != nil {
		log.Printf("[terminal/hibernate] read registry: %v", err)
		return
	}
	for _, row := range doc.Sessions {
		if row.ID != "" {
			st.ids[row.ID] = &hibernateEntry{At: row.At}
		}
	}
}

func (st *hibernateState) saveLocked() {
	if st.path == "" {
		return
	}
	doc := hibernateFile{Version: hibernateRegistryVersion, Sessions: make([]hibernateFileRow, 0, len(st.ids))}
	for id, e := range st.ids {
		doc.Sessions = append(doc.Sessions, hibernateFileRow{ID: id, At: e.At})
	}
	sort.Slice(doc.Sessions, func(i, j int) bool { return doc.Sessions[i].ID < doc.Sessions[j].ID })
	data, err := json.Marshal(doc)
	if err != nil {
		log.Printf("[terminal/hibernate] encode registry: %v", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(st.path), 0o700); err != nil {
		log.Printf("[terminal/hibernate] registry dir: %v", err)
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(st.path), hibernateRegistryFile+".tmp-*")
	if err != nil {
		log.Printf("[terminal/hibernate] registry temp file: %v", err)
		return
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmpName)
		log.Printf("[terminal/hibernate] write registry: %v %v", werr, cerr)
		return
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		_ = os.Remove(tmpName)
		log.Printf("[terminal/hibernate] chmod registry: %v", err)
		return
	}
	if err := os.Rename(tmpName, st.path); err != nil {
		_ = os.Remove(tmpName)
		log.Printf("[terminal/hibernate] rename registry: %v", err)
	}
}

func (st *hibernateState) add(id string, at time.Time, pending bool) {
	st.mu.Lock()
	st.ids[id] = &hibernateEntry{At: at, pending: pending}
	st.saveLocked()
	st.mu.Unlock()
}

func (st *hibernateState) finish(id string) {
	st.mu.Lock()
	if e, ok := st.ids[id]; ok {
		e.pending = false
	}
	st.mu.Unlock()
}

func (st *hibernateState) remove(id string) {
	st.mu.Lock()
	if _, ok := st.ids[id]; ok {
		delete(st.ids, id)
		st.saveLocked()
	}
	st.mu.Unlock()
}

func (st *hibernateState) entry(id string) (hibernateEntry, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	e, ok := st.ids[id]
	if !ok {
		return hibernateEntry{}, false
	}
	return *e, true
}

func (st *hibernateState) prune(present map[string]bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	changed := false
	for id, e := range st.ids {
		if !present[id] && !e.pending {
			delete(st.ids, id)
			changed = true
		}
	}
	for id := range st.input {
		if !present[id] {
			delete(st.input, id)
		}
	}
	for id := range st.mem {
		if !present[id] {
			delete(st.mem, id)
		}
	}
	if changed {
		st.saveLocked()
	}
}

func (s *Session) Hibernated() bool {
	st := hibernateStateFor(s.hub)
	if st == nil {
		return false
	}
	e, ok := st.entry(s.ID)
	if !ok {
		return false
	}
	if s.isDormant() {
		return true
	}
	if !e.pending {
		st.remove(s.ID)
	}
	return false
}

func (h *Hub) HibernatedIDs() (ids []string, at map[string]time.Time) {
	st := hibernateStateFor(h)
	at = map[string]time.Time{}
	if st == nil {
		return []string{}, at
	}
	present := map[string]bool{}
	for _, s := range h.List() {
		present[s.ID] = true
	}
	st.prune(present)
	ids = []string{}
	for _, s := range h.List() {
		if s.Hibernated() {
			ids = append(ids, s.ID)
			if e, ok := st.entry(s.ID); ok {
				at[s.ID] = e.At
			}
		}
	}
	sort.Strings(ids)
	return ids, at
}

func (s *Session) NoteInput() {
	st := hibernateStateFor(s.hub)
	if st == nil {
		return
	}
	now := hibernateNow()
	st.mu.Lock()
	st.input[s.ID] = now
	st.mu.Unlock()
}

func (s *Session) lastInput() time.Time {
	st := hibernateStateFor(s.hub)
	if st == nil {
		return time.Time{}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.input[s.ID]
}

func (s *Session) idleSince() time.Time {
	t := s.LastOutput()
	if in := s.lastInput(); in.After(t) {
		t = in
	}
	if t.IsZero() {
		t = s.Activity()
	}
	return t
}

func (s *Session) ClientCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.clients)
}

func (s *Session) HumanClientCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.humanClientsLocked()
}

func (s *Session) humanClientsLocked() int {
	n := 0
	for _, c := range s.clients {
		if !c.observer {
			n++
		}
	}
	return n
}

func (st *hibernateState) memCached(s *Session, sm HibernateSeams, now time.Time) (HibernateMem, bool) {
	st.mu.Lock()
	if c, ok := st.mem[s.ID]; ok && now.Sub(c.at) < hibernateMemCacheTTL && now.Sub(c.at) >= 0 {
		st.mu.Unlock()
		return c.mem, c.ok
	}
	st.mu.Unlock()
	mem, ok := sm.Mem(s)
	st.mu.Lock()
	st.mem[s.ID] = hibernateMemEntry{at: now, mem: mem, ok: ok}
	st.mu.Unlock()
	return mem, ok
}

func (s *Session) hibernateCheck(sm HibernateSeams) error {
	if s.AgentSnapshot() != claudeAgentID {
		return hibErr(HibernateReasonNotAgent, "not a claude pane: hibernate would lose the state of the shell")
	}
	s.mu.Lock()
	live := s.pty != nil && !s.killed
	s.mu.Unlock()
	if !live || s.isDormant() {
		return hibErr(HibernateReasonNotLive, "the pane has no running process")
	}
	if !sm.Supported() {
		return hibErr(HibernateReasonUnsupported, "hibernate needs Linux: this OS cannot prove that claude is idle")
	}
	return s.hibernateCheckClaude(sm)
}

func (s *Session) hibernateCheckClaude(sm HibernateSeams) error {
	sid := s.AgentSessionIDSnapshot()
	if !ValidAgentSessionID(sid) || !sm.Transcript(s, sid) {
		return hibErr(HibernateReasonNoResume, "the conversation has no transcript: it cannot be resumed")
	}
	if sm.LiveAgent(s) != claudeAgentID {
		return hibErr(HibernateReasonNotRunning, "claude does not run in this pane")
	}
	busy, waiting := sm.Busy(s)
	if waiting {
		return hibErr(HibernateReasonWaiting, "claude waits for an answer in a dialog: not hibernated")
	}
	if busy {
		return hibErr(HibernateReasonBusy, "claude is working (a turn or a tool call): not hibernated")
	}
	return nil
}

type HibernateCandidate struct {
	ID             string
	Title          string
	Agent          string
	AgentSessionID string
	IdleSeconds    float64
	Attached       int
	Busy           string
	Mem            HibernateMem
	MemKnown       bool
	Hibernatable   bool
	Reason         string
	ReasonCode     string
}

func (h *Hub) HibernateCandidates(idleAfter time.Duration) []HibernateCandidate {
	sm := resolveHibernateSeams()
	st := hibernateStateFor(h)
	now := sm.Now()
	sessions := h.List()
	present := make(map[string]bool, len(sessions))
	for _, s := range sessions {
		present[s.ID] = true
	}
	st.prune(present)

	out := make([]HibernateCandidate, 0, len(sessions))
	for _, s := range sessions {
		if s.isDormant() {
			continue
		}
		idle := now.Sub(s.idleSince())
		if idle < idleAfter {
			continue
		}
		c := HibernateCandidate{
			ID:             s.ID,
			Title:          s.TitleSnapshot(),
			Agent:          s.AgentSnapshot(),
			AgentSessionID: s.AgentSessionIDSnapshot(),
			IdleSeconds:    max(idle.Seconds(), 0),
			Attached:       s.ClientCount(),
		}
		c.Mem, c.MemKnown = st.memCached(s, sm, now)
		if err := s.hibernateCheck(sm); err != nil {
			c.ReasonCode = HibernateReasonCode(err)
			c.Reason = err.Error()
			switch c.ReasonCode {
			case HibernateReasonBusy:
				c.Busy = "working"
			case HibernateReasonWaiting:
				c.Busy = "waiting"
			}
		} else {
			c.Hibernatable = true
			c.Busy = "idle"
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := out[i].Mem.Total(), out[j].Mem.Total(); a != b {
			return a > b
		}
		return out[i].IdleSeconds > out[j].IdleSeconds
	})
	return out
}

type HibernateResult struct {
	FreedBytes uint64
	MemKnown   bool
	Reaped     int
}

func (s *Session) Hibernate(minIdle time.Duration) (HibernateResult, error) {
	var res HibernateResult
	h := s.hub
	st := hibernateStateFor(h)
	if st == nil {
		return res, hibErr(HibernateReasonFailed, "the pane has no hub")
	}
	sm := resolveHibernateSeams()

	st.opMu.Lock()
	defer st.opMu.Unlock()
	s.ensureLiveMu.Lock()
	defer s.ensureLiveMu.Unlock()

	if err := s.hibernateCheck(sm); err != nil {
		return res, err
	}
	if s.hibernateRecentlyActive(sm, minIdle) {
		return res, hibErr(HibernateReasonActive, "the pane had output or input a short time ago: not hibernated")
	}
	before, memKnown := sm.Mem(s)

	release := s.holdClientInput()
	defer release()
	h.persistDirty()
	reap := sm.SnapshotTree(s)

	if err := sm.ExitTUI(s); err != nil {
		return res, hibernateExitError(err)
	}
	if sm.LiveAgent(s) == claudeAgentID {
		return res, hibErr(HibernateReasonNotExited, "claude did not exit: not hibernated")
	}

	s.hibernateMarkIdle()

	st.add(s.ID, sm.Now(), true)

	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	if pty == nil {
		st.remove(s.ID)
		return res, hibErr(HibernateReasonNotLive, "the pane has no running process")
	}
	_ = pty.Close()

	if !s.waitDormant(sm) {
		st.remove(s.ID)
		return res, hibErr(HibernateReasonNotClosed, "the PTY did not close in time: the pane stays as it is")
	}
	res.Reaped = reap()
	st.finish(s.ID)
	st.mu.Lock()
	delete(st.mem, s.ID)
	st.mu.Unlock()
	s.flushManifestNow()

	if memKnown {
		res.FreedBytes, res.MemKnown = before.Total(), true
	}
	return res, nil
}

func (s *Session) hibernateRecentlyActive(sm HibernateSeams, minIdle time.Duration) bool {
	return minIdle > 0 && sm.Now().Sub(s.idleSince()) < minIdle
}

func hibernateExitError(err error) error {
	if errors.Is(err, ErrClaudeBusy) {
		return hibErr(HibernateReasonBusy, "claude is working (a turn or a tool call): not hibernated")
	}
	if errors.Is(err, ErrClaudeNotExited) {
		return hibErr(HibernateReasonNotExited, "claude did not exit: not hibernated")
	}
	return hibErr(HibernateReasonFailed, "exit claude: "+err.Error())
}

func (s *Session) hibernateMarkIdle() {
	cwd := procCwd(s)
	s.snapshotMu.Lock()
	s.agentBusy = false
	if cwd != "" {
		s.savedCwd = cwd
	}
	s.dirty = true
	s.snapshotMu.Unlock()
}

func (s *Session) waitDormant(sm HibernateSeams) bool {
	for waited := time.Duration(0); ; waited += hibernateDormantPoll {
		if s.isDormant() {
			return true
		}
		if waited >= hibernateDormantWait {
			return false
		}
		sm.Sleep(hibernateDormantPoll)
	}
}

type hibernateFakePty struct {
	mu      sync.Mutex
	s       *Session
	written []byte
	closed  bool
}

func (p *hibernateFakePty) Read(_ []byte) (int, error) { return 0, io.EOF }
func (p *hibernateFakePty) Resize(_, _ uint16) error   { return nil }

func (p *hibernateFakePty) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.written = append(p.written, b...)
	return len(b), nil
}

func (p *hibernateFakePty) Close() error {
	p.mu.Lock()
	first := !p.closed
	p.closed = true
	p.mu.Unlock()
	if first {
		go p.s.markExited()
	}
	return nil
}

func (h *Hub) AddFakeAgentSessionForTest(id, agent, agentSessionID string, lastOutput time.Time) (*Session, func() []byte) {
	s := newDormantSession(id, "fake "+id, 80, 24, "", time.Now(), "")
	s.hub = h
	s.Agent = agent
	s.AgentSessionID = agentSessionID
	s.dormant = false
	s.lastOutput = lastOutput
	pty := &hibernateFakePty{s: s}
	s.pty = pty
	h.mu.Lock()
	h.sessions[id] = s
	h.mu.Unlock()
	return s, func() []byte {
		pty.mu.Lock()
		defer pty.mu.Unlock()
		return append([]byte(nil), pty.written...)
	}
}
