package terminal

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/netallow"
)

const (
	scrollbackCap = 1024 * 1024

	ReplayCapMin = 4096
	ReplayCapMax = scrollbackCap

	maxSessions = 64
)

var ErrMaxLiveSessions = errors.New("terminal hub: max sessions reached")

type ring struct {
	size             int
	buf              []byte
	wpos             int
	filled           bool
	total            uint64
	epoch            string
	start            vtState
	curCols, curRows uint16
}

func newRing(cap int) *ring { return &ring{size: cap, epoch: newRingEpoch()} }

func (r *ring) ensureBuf() {
	if r.buf == nil {
		r.buf = make([]byte, r.size)
	}
}

func newRingEpoch() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (r *ring) held() int {
	if r.filled {
		return len(r.buf)
	}
	return r.wpos
}

func (r *ring) startOffset() uint64 { return r.total - uint64(r.held()) }

func (r *ring) write(b []byte) {
	r.total += uint64(len(b))
	r.ensureBuf()
	for len(b) > 0 {
		n := min(len(b), len(r.buf)-r.wpos)
		if r.filled {
			r.start.feed(r.buf[r.wpos : r.wpos+n])
		}
		copy(r.buf[r.wpos:], b[:n])
		r.wpos += n
		b = b[n:]
		if r.wpos >= len(r.buf) {
			r.wpos = 0
			r.filled = true
		}
	}
}

func (r *ring) seedSize(cols, rows uint16) {
	if r.curCols != 0 || r.curRows != 0 || cols == 0 || rows == 0 {
		return
	}
	r.curCols, r.curRows = cols, rows
	if r.start.cols == 0 {
		r.start.cols, r.start.rows = cols, rows
	}
}

func (r *ring) snapshot() []byte {
	return r.snapshotInto(nil)
}

func (r *ring) snapshotInto(buf []byte) []byte {
	n := r.held()
	if cap(buf) < n || buf == nil {
		buf = make([]byte, n)
	}
	out := buf[:n]
	if !r.filled {
		copy(out, r.buf[:r.wpos])
		return out
	}
	c := copy(out, r.buf[r.wpos:])
	copy(out[c:], r.buf[:r.wpos])
	return out
}

func (r *ring) last(n int) []byte {
	if n <= 0 {
		return []byte{}
	}
	if n >= r.held() {
		return r.snapshot()
	}
	out := make([]byte, n)
	if n <= r.wpos {
		copy(out, r.buf[r.wpos-n:r.wpos])
		return out
	}
	tail := n - r.wpos
	copy(out, r.buf[len(r.buf)-tail:])
	copy(out[tail:], r.buf[:r.wpos])
	return out
}

const resyncPreamble = "\x1b[?2026l"

type client struct {
	pend       []byte
	lens       []int
	ch         chan []byte
	done       chan struct{}
	dropped    chan struct{}
	queued     int
	flushDelay time.Duration
	desynced   bool
	strict     bool
	lost       bool
	plain      bool
	observer   bool
	flushArmed bool
	eof        bool
}

func (c *client) backlog() int {
	c.trimLens()
	return c.queued + len(c.pend)
}

func (c *client) trimLens() {
	for len(c.lens) > len(c.ch) {
		c.queued -= c.lens[0]
		c.lens = c.lens[1:]
	}
}

type Session struct {
	ID             string
	Title          string
	Cols           uint16
	Rows           uint16
	Created        time.Time
	LastActivity   time.Time
	Agent          string
	ShellPref      string
	AgentSessionID string
	ClaudeAccount  string

	agentArgs         []string
	agentConfigDir    string
	agentBusy         bool
	agentContinued    bool
	agentBootID       string
	shellInf          inferenceShell
	agentOrigin       string
	agentModel        string
	agentUltracode    bool
	apiUsage          bool
	apiFB             claudeAPIFallbackState
	credSw            credSwitchState
	apiKeyAccepted    bool
	apiKeyPid         int
	apiSpawnAt        time.Time
	apiProofMark      uint64
	ringEndA          atomic.Uint64
	agentSkipPermsEnv bool
	agentFreshOnce    bool
	prompt            string
	closeOnDone       bool
	createEnv         map[string]string
	claudeAbsentTicks int
	claudeRebindTo    string
	claudeRebindSeen  int
	claudeLaunch      claudeServeLaunch
	agentLaunchAt     time.Time
	launchPrompt      string
	launchMode        string
	launchSID         string
	launchReplayed    bool
	claudeExited      *claudeExitedRecord
	claudeAR          claudeAutoRestartState
	claudeARSaved     *claudeAutoRestartRecord
	claudeARSavedLive bool

	OS   string
	Host string

	hub *Hub

	pty               Pty
	spawnedPty        Pty
	scrollMu          sync.Mutex
	pump              pumpGate
	scrollback        *ring
	scrollLazy        *store
	scrollSaveBlocked bool
	ringMetaArmed     bool

	mu                 sync.Mutex
	clients            []*client
	respawnKeepClients bool
	rcPath             string
	zdotDir            string
	killed             bool

	ensureLiveMu sync.Mutex

	quotaFailoverMu sync.Mutex

	snapshotMu       sync.Mutex
	dirty            bool
	savedEnd         atomic.Uint64
	dormant          bool
	lastOutput       time.Time
	awaitFirstOutput bool
	handshakeSettled bool
	restoreArm       bool
	heldRestoreArm   bool
	firstOutputCh    chan struct{}
	shellWaitHook    func()
	shellOnMark      atomic.Bool
	shellMarks       shellMarkState
	inputSeq         atomic.Uint64
	exitQuietSet     bool
	exitQuietAt      time.Time
	hookProbeAt      time.Time
	hookProbe        claudeProbe
	hookProbeMu      sync.Mutex
	savedCwd         string
	restoreCommand   string

	capWS string

	previewOf string

	homeWS string

	operatorInputAt time.Time

	operatorKeyAt time.Time

	operatorTextAt, operatorSubmitAt time.Time
	operatorDraftPending             bool
	operatorBackslash                bool
	operatorSaved                    *operatorTextRecord

	lastInputOrigin string

	Ungoverned bool

	agentRestoredAt             time.Time
	agentSessionIDFoundAt       time.Time
	agentDiscoveryExpiredLogged bool

	recovering bool

	quotaKind       QuotaKind
	quotaFromClaude bool
	resumeNudgeGen  uint64
	quotaLatchedAt  time.Time
	quotaTail       []byte
	quotaAttempted  []string
	quotaOrigin     string
	apiLimitSeen    map[string]bool
	agentResumed    *bool

	claudeFO claudeFailoverState

	claudeBg claudeBgGate

	permModeCache claudeModeCache

	inputMu    sync.Mutex
	inputHolds int
	inputQ     []byte

	redraw redrawState

	liveAgentMu      sync.Mutex
	liveAgentCache   string
	liveAgentCacheAt time.Time
	liveAgentPinned  bool
}

type Hub struct {
	persistBufMu  sync.Mutex
	persistBuf    []byte
	mu            sync.RWMutex
	sessions      map[string]*Session
	pendingSpawns int
	pendingByWS   map[string]int

	sessionsRev atomic.Int64

	createReqs createRequestBook

	wsMu              sync.RWMutex
	workspaces        map[string]*workspace
	wsOrder           []string
	activeWorkspaceID string
	deletedWS         map[string]time.Time

	dockMu sync.Mutex

	plMu           sync.RWMutex
	projectLayouts map[string]projectLayoutRecord

	st            *store
	stopSnapshot  chan struct{}
	snapLoopMu    sync.Mutex
	snapshotDone  chan struct{}
	snapshotEvery time.Duration
	onTick        func()

	arMu               sync.RWMutex
	autoRestoreAgents  *bool
	autoRestoreStarted bool
	bg                 sync.WaitGroup

	claudeProcRoot string
	claudeHome     string
	activity       *activityTracker
	activityOnce   sync.Once
	adoptHalt      atomic.Bool
	previewHalt    atomic.Bool
	bootedAt       time.Time

	bootID, priorBootID string
	reexeced            atomic.Bool
	sweepPending        atomic.Bool
	sweepFirstPass      atomic.Bool
	sweepResume         atomic.Bool
	restoreWG           sync.WaitGroup

	execMu          sync.Mutex
	execPausedUntil time.Time
	execResume      chan struct{}
	execInflight    int

	inheritMu   sync.Mutex
	inheritFDs  []int
	pausedPumps []*Session

	wd atomic.Pointer[paneWatchdog]

	tickHooks tickHookSet
}

func NewHub() *Hub {
	return &Hub{
		sessions:       make(map[string]*Session),
		workspaces:     make(map[string]*workspace),
		projectLayouts: make(map[string]projectLayoutRecord),
	}
}

func (s *Session) isDormant() bool {
	s.snapshotMu.Lock()
	dormant := s.dormant
	s.snapshotMu.Unlock()
	return dormant
}

const maxInputOriginRunes = 64

func (s *Session) SetInputOrigin(origin string) {
	if s == nil {
		return
	}
	origin = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, origin)
	origin = strings.TrimSpace(origin)
	if r := []rune(origin); len(r) > maxInputOriginRunes {
		origin = string(r[:maxInputOriginRunes])
	}
	s.snapshotMu.Lock()
	s.lastInputOrigin = origin
	s.snapshotMu.Unlock()
}

func (s *Session) LastInputOrigin() string {
	if s == nil {
		return ""
	}
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.lastInputOrigin
}

func (s *Session) IsDormant() bool {
	return s.isDormant()
}

func (s *Session) Recovering() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.recovering
}

func (s *Session) AgentResumed() *bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.agentResumed
}

func (s *Session) Governed() bool {
	s.snapshotMu.Lock()
	dormant, ungoverned := s.dormant, s.Ungoverned
	s.snapshotMu.Unlock()
	return !ungoverned && (!dormant || terminalGoverned())
}

func (s *Session) AgentSessionIDSnapshot() string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.AgentSessionID
}

func (s *Session) TitleSnapshot() string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.Title
}

func (s *Session) SetTitle(title string) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	s.Title = title
	s.dirty = true
}

func (s *Session) SetTitleIf(expect, title string) bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.Title != expect {
		return false
	}
	s.Title = title
	s.dirty = true
	return true
}

func (h *Hub) liveSessionCountLocked() int {
	n := 0
	for _, s := range h.sessions {
		if !s.isDormant() {
			n++
		}
	}
	return n
}

func (h *Hub) liveSessionCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.liveSessionCountLocked()
}

func (h *Hub) countByAgentKind(kind string) int {
	if h == nil || kind == "" {
		return 0
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	n := 0
	for _, s := range h.sessions {
		if s.AgentSnapshot() == kind {
			n++
		}
	}
	return n
}

var terminalGoverned = config.TerminalGoverned

const terminalUngovernedBanner = "[SSG] terminal governance is OFF ([terminal].govern = false in config.toml) — commands in this pane are not evaluated.\r\n"

const terminalOperatorOptOutBanner = "[SSG] terminal governance is OFF for this pane (operator opt-out) — commands here are not evaluated.\r\n"

func plainShell(shellPref string) (*launchArtifacts, error) {
	if runtime.GOOS == "windows" {
		shell, _, err := shellSelectionWindows(shellPref, "")
		if err != nil {
			return nil, err
		}
		return &launchArtifacts{shell: shell, args: []string{"-NoLogo", "-NoExit"}}, nil
	}
	shell, _ := shellSelectionPlainUnix(shellPref, "")
	return &launchArtifacts{shell: shell, args: []string{"-i"}}, nil
}

func (h *Hub) Create(title string, cols, rows uint16, agent, shell string) (*Session, error) {
	return h.create(title, cols, rows, agent, shell, nil, "", "", "", "", nil)
}

func (h *Hub) CreateWithGovern(title string, cols, rows uint16, agent, shell string, requestGoverned *bool) (*Session, error) {
	return h.create(title, cols, rows, agent, shell, requestGoverned, "", "", "", "", nil)
}

func (h *Hub) CreateWithClaudeAccount(title string, cols, rows uint16, agent, shell string, requestGoverned *bool, claudeAccount string) (*Session, error) {
	return h.CreateWithClaudeAccountIn("", title, cols, rows, agent, shell, requestGoverned, claudeAccount)
}

func (h *Hub) CreateWithClaudeAccountIn(wsID, title string, cols, rows uint16, agent, shell string, requestGoverned *bool, claudeAccount string) (*Session, error) {
	return h.CreateWithClaudeAccountEnvIn(wsID, title, cols, rows, agent, shell, requestGoverned, claudeAccount, nil, "")
}

func (h *Hub) CreateWithClaudeAccountEnvIn(wsID, title string, cols, rows uint16, agent, shell string, requestGoverned *bool, claudeAccount string, env map[string]string, dir string) (*Session, error) {
	if claudeAccount != "" {
		if agent != claudeAgentID {
			return nil, ErrClaudeAccountAgent
		}
		if !ValidClaudeAccountID(claudeAccount) {
			return nil, fmt.Errorf("%w: %q", ErrClaudeAccountInvalid, claudeAccount)
		}
	}
	return h.create(title, cols, rows, agent, shell, requestGoverned, claudeAccount, "", wsID, dir, env)
}

func (h *Hub) CreateResumingClaude(title string, cols, rows uint16, shell string, requestGoverned *bool, claudeAccount, resumeID string) (*Session, error) {
	return h.CreateResumingClaudeIn("", title, cols, rows, shell, requestGoverned, claudeAccount, resumeID)
}

func (h *Hub) CreateResumingClaudeIn(wsID, title string, cols, rows uint16, shell string, requestGoverned *bool, claudeAccount, resumeID string) (*Session, error) {
	return h.CreateResumingClaudeEnvIn(wsID, title, cols, rows, shell, requestGoverned, claudeAccount, resumeID, nil, "")
}

func (h *Hub) CreateResumingClaudeEnvIn(wsID, title string, cols, rows uint16, shell string, requestGoverned *bool, claudeAccount, resumeID string, env map[string]string, dir string) (*Session, error) {
	if !ValidAgentSessionID(resumeID) {
		return nil, ErrResumeSessionInvalid
	}
	if claudeAccount != "" && !ValidClaudeAccountID(claudeAccount) {
		return nil, fmt.Errorf("%w: %q", ErrClaudeAccountInvalid, claudeAccount)
	}
	return h.create(title, cols, rows, claudeAgentID, shell, requestGoverned, claudeAccount, resumeID, wsID, dir, env)
}

func createShellArtifacts(id, shell string, governed bool) (*launchArtifacts, error) {
	if governed {
		artifacts, err := governedShell(id, shell)
		if err != nil {
			return nil, fmt.Errorf("terminal hub: governed shell: %w", err)
		}
		return artifacts, nil
	}
	artifacts, err := plainShell(shell)
	if err != nil {
		return nil, fmt.Errorf("terminal hub: plain shell: %w", err)
	}
	return artifacts, nil
}

func (h *Hub) create(title string, cols, rows uint16, agent, shell string, requestGoverned *bool, claudeAccount, resumeID, wsID, dir string, createEnv map[string]string) (*Session, error) {
	if err := checkCreateDir(dir); err != nil {
		return nil, err
	}
	createEnv, err := ValidateCreateEnv(createEnv)
	if err != nil {
		return nil, err
	}
	capWS, err := h.bindCapWorkspace(wsID)
	if err != nil {
		return nil, err
	}
	s, err := h.createLocked(createParams{
		title: title, cols: cols, rows: rows, agent: agent, shell: shell,
		requestGoverned: requestGoverned, claudeAccount: claudeAccount,
		resumeID: resumeID, dir: dir, createEnv: createEnv, capWS: capWS,
	})
	if err != nil {
		return nil, err
	}
	h.publishCreated(s.ID)
	return s, nil
}

type createParams struct {
	title           string
	cols, rows      uint16
	agent, shell    string
	requestGoverned *bool
	claudeAccount   string
	resumeID        string
	dir             string
	createEnv       map[string]string
	capWS           string
	previewOf       string
}

func (h *Hub) createLocked(p createParams) (*Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	hubLive, wsLive := h.capCountsLocked(p.capWS)
	if err := checkLiveCap(hubLive, p.capWS, wsLive); err != nil {
		return nil, err
	}

	id := newSessionID()

	requestOptOut := p.requestGoverned != nil && !*p.requestGoverned

	governed := terminalGoverned() && !requestOptOut
	artifacts, err := createShellArtifacts(id, p.shell, governed)
	if err != nil {
		return nil, err
	}
	env, shellInf, err := createLaunchEnv(artifacts, id, p.agent, p.createEnv)
	if err != nil {
		return nil, err
	}
	pty, startDir, err := spawnCreatePty(artifacts, env, p.cols, p.rows, p.dir)
	if err != nil {
		return nil, err
	}
	warnUngovernedCreate(id, governed, requestOptOut)

	now := time.Now()
	s := &Session{
		ID:             id,
		Title:          p.title,
		Cols:           p.cols,
		Rows:           p.rows,
		Agent:          p.agent,
		AgentSessionID: mintCreateAgentSessionID(p.agent, p.resumeID),
		ClaudeAccount:  p.claudeAccount,
		ShellPref:      p.shell,
		shellInf:       shellInf,
		credSw:         credSwitchState{spawnedAt: claudeFailoverNow()},
		Created:        now,
		LastActivity:   now,
		OS:             runtime.GOOS,
		Host:           hostname(),
		pty:            pty,
		spawnedPty:     pty,
		scrollback:     newCreateRing(governed, requestOptOut),
		rcPath:         artifacts.rcPath,
		zdotDir:        artifacts.zdotDir,
		hub:            h,
		Ungoverned:     !governed,
		savedCwd:       startDir,
		capWS:          p.capWS,
		createEnv:      p.createEnv,
		previewOf:      p.previewOf,
	}

	h.sessions[id] = s

	s.startPump()
	return s, nil
}

func (h *Hub) publishCreated(id string) {
	if h.st != nil {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] Create writeManifest %s: %v", id, err)
		}
	}
	h.bumpSessionsRev()
}

func (h *Hub) Rev() int64 { return h.sessionsRev.Load() }

func (h *Hub) bumpSessionsRev() {
	h.sessionsRev.Add(1)
	h.syncDockOrder()
}

func (h *Hub) BumpSessionsRev() {
	h.bumpSessionsRev()
}

func (h *Hub) Get(id string) *Session {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.sessions[id]
}

func (h *Hub) List() []*Session {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ai, aj := out[i].LastActivity, out[j].LastActivity
		if ai.IsZero() {
			ai = out[i].Created
		}
		if aj.IsZero() {
			aj = out[j].Created
		}
		return ai.After(aj)
	})
	return out
}

func (s *Session) kill() {
	s.killIf(false)
}

type killResult int

const (
	killDone killResult = iota
	killAlready
	killKept
	killWoke
)

type killGuard struct {
	anyClient   bool
	humanClient bool
	expect      *killExpect
}

type killExpect struct{ dormant bool }

func (s *Session) killIf(unattachedOnly bool) killResult {
	return s.killWith(killGuard{anyClient: unattachedOnly})
}

func (s *Session) killWith(g killGuard) killResult {
	needState := g.expect != nil
	if needState {
		s.snapshotMu.Lock()
	}
	s.mu.Lock()
	release := func() {
		s.mu.Unlock()
		if needState {
			s.snapshotMu.Unlock()
		}
	}
	if s.killed {
		release()
		return killAlready
	}
	if res := s.guardLocked(g); res != killDone {
		release()
		return res
	}
	s.killed = true
	clients := s.clients
	s.clients = nil
	pty := s.pty
	rcPath := s.rcPath
	zdotDir := s.zdotDir
	release()

	if pty != nil {
		_ = pty.Close()
	}

	for _, c := range clients {
		close(c.ch)
	}

	if rcPath != "" {
		_ = os.Remove(rcPath)
	}
	if zdotDir != "" {
		_ = os.RemoveAll(zdotDir)
	}
	return killDone
}

func (s *Session) guardLocked(g killGuard) killResult {
	if g.anyClient && len(s.clients) > 0 || g.humanClient && s.humanClientsLocked() > 0 {
		return killKept
	}
	if g.expect != nil && s.woke(*g.expect) {
		return killWoke
	}
	return killDone
}

func (s *Session) woke(want killExpect) bool {
	return s.recovering || s.dormant != want.dormant
}

func (s *Session) Attach(done chan struct{}) (scrollback []byte, ch <-chan []byte, ok bool) {
	return s.AttachCapped(done, 0)
}

func capReplay(snap []byte, replayCap int) []byte {
	if replayCap < ReplayCapMin || replayCap > ReplayCapMax {
		return snap
	}
	window := replayCap - len(resyncPreamble)
	if len(snap) <= window {
		return snap
	}
	tail := snap[len(snap)-window:]
	if i := bytes.IndexByte(tail, '\n'); i >= 0 && i+1 < len(tail) {
		return tail[i+1:]
	}
	if i := bytes.IndexByte(tail, 0x1b); i >= 0 {
		return tail[i:]
	}
	return nil
}

func (s *Session) AttachCapped(done chan struct{}, replayCap int) (scrollback []byte, ch <-chan []byte, ok bool) {
	return s.attach(done, replayCap, true, false)
}

func (s *Session) AttachReadOnly(done chan struct{}, replayCap int) (scrollback []byte, ch <-chan []byte, ok bool) {
	return s.attach(done, replayCap, false, false)
}

func (s *Session) AttachObserver(done chan struct{}, replayCap int) (scrollback []byte, ch <-chan []byte, ok bool) {
	return s.attach(done, replayCap, false, true)
}

func (s *Session) attach(done chan struct{}, replayCap int, touch, observer bool) (scrollback []byte, ch <-chan []byte, ok bool) {
	info, ok := s.attachCore(done, replayCap, touch, nil, true, observer)
	return stripSizeMarkers(info.Replay), info.Live, ok
}

const (
	ReplayFull  = "full"
	ReplayDelta = "delta"
)

type Resume struct {
	Has   bool
	Since uint64
	Epoch string
}

type AttachInfo struct {
	Replay     []byte
	Mode       string
	Epoch      string
	Spawn      int
	From       uint64
	End        uint64
	RingStart  uint64
	EpochMatch bool
	Live       <-chan []byte
	Dropped    <-chan struct{}
}

func (s *Session) AttachResume(done chan struct{}, replayCap int, touch bool, rq *Resume) (AttachInfo, bool) {
	return s.attachCore(done, replayCap, touch, rq, false, false)
}

func (s *Session) attachCore(done chan struct{}, replayCap int, touch bool, rq *Resume, plain, observer bool) (AttachInfo, bool) {
	var info AttachInfo
	s.lockScroll()
	r := s.scrollback
	info.Epoch = r.epoch
	info.End = r.total
	info.RingStart = r.startOffset()
	info.EpochMatch = rq != nil && rq.Has && rq.Epoch == r.epoch
	fillReplay(&info, r, rq, replayCap)

	c, ok := s.registerClient(&info, done, rq, plain, observer)
	s.scrollMu.Unlock()
	if !ok {
		return AttachInfo{}, false
	}
	info.Live = c.ch

	if touch {
		s.touchActivity()
	}

	go func() {
		<-done
		s.detach(c)
	}()

	return info, true
}

func fillReplay(info *AttachInfo, r *ring, rq *Resume, replayCap int) {
	if info.EpochMatch && deltaFits(r, rq.Since, replayCap) {
		info.Mode = ReplayDelta
		info.From = rq.Since
		info.Replay = r.last(int(r.total - rq.Since))
		return
	}
	snap, st := replayWindow(r.snapshot(), r.start, r.startOffset() > 0, replayCap)
	info.Mode = ReplayFull
	info.From = r.total - uint64(len(snap))
	if len(snap) > 0 {
		pre := append([]byte(resyncPreamble), st.preamble()...)
		snap = append(pre, snap...)
	}
	info.Replay = snap
}

func deltaFits(r *ring, since uint64, replayCap int) bool {
	return since <= r.total && since >= r.startOffset() && r.total-since <= uint64(deltaCap(replayCap))
}

func (s *Session) registerClient(info *AttachInfo, done chan struct{}, rq *Resume, plain, observer bool) (*client, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.killed {
		return nil, false
	}
	info.Spawn = s.spawnIDLocked()
	c := &client{
		ch:    make(chan []byte, 256),
		done:  done,
		plain: plain,

		observer: observer,
	}
	if rq != nil {
		c.strict = true
		c.dropped = make(chan struct{})
		info.Dropped = c.dropped
	}
	s.clients = append(s.clients, c)
	return c, true
}

func (s *Session) spawnIDLocked() int { return ptyChildPid(s.pty) }

func ptyChildPid(pty any) int {
	if p, ok := pty.(interface{ Pid() int }); ok {
		if pid := p.Pid(); pid > 0 {
			return pid
		}
	}
	return 0
}

func (s *Session) RootPID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spawnIDLocked()
}

func deltaCap(replayCap int) int {
	if replayCap < ReplayCapMin || replayCap > ReplayCapMax {
		return ReplayCapMax
	}
	return replayCap
}

func (s *Session) lockScroll() {
	s.scrollMu.Lock()
	if s.scrollLazy != nil {
		s.loadScrollLocked()
	}
}

func (s *Session) scrollUnloaded() bool {
	s.scrollMu.Lock()
	defer s.scrollMu.Unlock()
	return s.scrollLazy != nil
}

func (s *Session) saveBlocked() bool {
	s.scrollMu.Lock()
	defer s.scrollMu.Unlock()
	return s.scrollSaveBlocked
}

func (s *Session) loadScrollLocked() {
	st := s.scrollLazy
	s.scrollLazy = nil
	data, err := st.loadScrollback(s.ID)
	if err != nil {
		log.Printf("[terminal/persist] cannot load scrollback for session %s: %v — keeping the blob on disk, no save of this ring", s.ID, err)
		s.scrollSaveBlocked = true
		return
	}
	if len(data) == 0 {
		return
	}
	s.scrollback.write(data)
	s.ringEndA.Store(s.scrollback.total)
	if epoch, end, ok := st.loadRingMeta(s.ID, data); ok {
		s.adoptRingIdentityLocked(epoch, end)
		s.ringMetaArmed = true
	}
	s.markSaved(s.scrollback.total)
}

func (s *Session) scrollState() (snap []byte, end uint64, epoch string) {
	return s.scrollStateInto(nil)
}

func (s *Session) scrollStateInto(buf []byte) (snap []byte, end uint64, epoch string) {
	s.lockScroll()
	defer s.scrollMu.Unlock()
	return s.scrollback.snapshotInto(buf), s.scrollback.total, s.scrollback.epoch
}

func (s *Session) ringEnd() uint64 {
	s.lockScroll()
	defer s.scrollMu.Unlock()
	return s.scrollback.total
}

func (s *Session) ScrollVersion() (end uint64, epoch string) {
	s.lockScroll()
	defer s.scrollMu.Unlock()
	return s.scrollback.total, s.scrollback.epoch
}

func (s *Session) ScrollRev() (rev string, ok bool) {
	s.scrollMu.Lock()
	defer s.scrollMu.Unlock()
	if s.scrollLazy != nil {
		return "", false
	}
	return s.ringRevLocked(), true
}

func (s *Session) ringRevLocked() string {
	return s.scrollback.epoch + ":" + strconv.FormatUint(s.scrollback.total, 10)
}

func (s *Session) markSaved(end uint64) {
	s.savedEnd.Store(end)
}

func (s *Session) savedEndOffset() uint64 {
	return s.savedEnd.Load()
}

func (s *Session) ringWriteLocked(b []byte) {
	if s.ringMetaArmed {
		s.ringMetaArmed = false
		s.dropRingMeta()
	}
	s.scrollback.write(b)
	s.ringEndA.Store(s.scrollback.total)
}

func (s *Session) dropRingMeta() {
	if h := s.hub; h != nil && h.st != nil {
		_ = os.Remove(h.st.ringMetaPath(s.ID))
	}
}

func (s *Session) armRingMeta(end uint64) {
	s.lockScroll()
	defer s.scrollMu.Unlock()
	if s.scrollback.total == end {
		s.ringMetaArmed = true
		return
	}
	s.ringMetaArmed = false
	s.dropRingMeta()
}

func (s *Session) adoptRingIdentityLocked(epoch string, end uint64) {
	if epoch == "" || end < uint64(s.scrollback.held()) {
		return
	}
	s.scrollback.epoch = epoch
	s.scrollback.total = end
	s.ringEndA.Store(end)
}

func (s *Session) touchActivity() {
	s.snapshotMu.Lock()
	s.LastActivity = time.Now()
	s.snapshotMu.Unlock()
}

func (s *Session) Activity() time.Time {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.LastActivity.IsZero() {
		return s.Created
	}
	return s.LastActivity
}

func (s *Session) seedLastOutputLocked(at time.Time) { s.lastOutput = at }

func (s *Session) LastOutput() time.Time {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.lastOutput
}

func (s *Session) detach(c *client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, cl := range s.clients {
		if cl == c {
			s.clients = append(s.clients[:i], s.clients[i+1:]...)
			return
		}
	}
}

func (s *Session) Peek(maxBytes int) (tail []byte, truncated bool) {
	if maxBytes <= 0 {
		return nil, false
	}

	const escapeLookback = 4096

	s.lockScroll()
	r := s.scrollback
	held := r.held()
	take := held
	if held-escapeLookback > maxBytes {
		take = maxBytes + escapeLookback
	}
	full := make([]byte, take)
	if take <= r.wpos {
		copy(full, r.buf[r.wpos-take:r.wpos])
	} else {
		older := take - r.wpos
		copy(full, r.buf[len(r.buf)-older:])
		copy(full[older:], r.buf[:r.wpos])
	}
	s.scrollMu.Unlock()

	cut := 0
	if len(full) > maxBytes {
		cut = len(full) - maxBytes
	}
	truncated = held > maxBytes
	cut = trimPartialEscapeAt(full, cut)
	if cut > len(full) {
		cut = len(full)
	}
	return stripSizeMarkers(trimPartialRune(full[cut:])), truncated
}

func (s *Session) PeekAll() []byte {
	tail, _ := s.Peek(scrollbackCap)
	return tail
}

func trimPartialRune(b []byte) []byte {
	i := 0
	for i < len(b) && !utf8.RuneStart(b[i]) {
		i++
	}
	return b[i:]
}

func ansiEscapeRanges(b []byte) [][2]int {
	var ranges [][2]int
	i := 0
	for i < len(b) {
		if b[i] != 0x1b {
			i++
			continue
		}
		start := i
		i++
		if i >= len(b) {
			ranges = append(ranges, [2]int{start, len(b)})
			break
		}
		i = ansiEscapeEnd(b, i)
		ranges = append(ranges, [2]int{start, i})
	}
	return ranges
}

func ansiEscapeEnd(b []byte, i int) int {
	switch b[i] {
	case '[':
		return ansiCSIEnd(b, i+1)
	case ']':
		return ansiOSCEnd(b, i+1)
	}
	return i + 1
}

func ansiCSIEnd(b []byte, i int) int {
	i = ansiSkipRange(b, i, 0x30, 0x3f)
	i = ansiSkipRange(b, i, 0x20, 0x2f)
	if i < len(b) && b[i] >= 0x40 && b[i] <= 0x7e {
		i++
	}
	return i
}

func ansiOSCEnd(b []byte, i int) int {
	for i < len(b) {
		if b[i] == 0x07 {
			return i + 1
		}
		if b[i] == 0x1b && i+1 < len(b) && b[i+1] == '\\' {
			return i + 2
		}
		i++
	}
	return i
}

func ansiSkipRange(b []byte, i int, lo, hi byte) int {
	for i < len(b) && b[i] >= lo && b[i] <= hi {
		i++
	}
	return i
}

func trimPartialEscapeAt(full []byte, cut int) int {
	for _, rg := range ansiEscapeRanges(full) {
		if cut > rg[0] && cut < rg[1] {
			return rg[1]
		}
	}
	return cut
}

var ErrSessionNotLive = fmt.Errorf("terminal: session has no live pty")

func (s *Session) Write(b []byte) (int, error) {
	s.inputSeq.Add(1)
	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	if pty == nil {
		return 0, ErrSessionNotLive
	}
	return pty.Write(b)
}

func (s *Session) CurrentPty() Pty {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.killed {
		return nil
	}
	return s.pty
}

func (s *Session) SpawnedPty() Pty { return s.spawnedPty }

func (s *Session) WriteToPty(pty Pty, b []byte) (int, error) {
	if pty == nil || s.CurrentPty() != pty {
		return 0, ErrSessionNotLive
	}
	s.inputSeq.Add(1)
	return pty.Write(b)
}

func (s *Session) Resize(cols, rows uint16) error {
	s.redraw.mu.Lock()
	defer s.redraw.mu.Unlock()
	s.redraw.gen++
	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	if pty != nil {
		s.seedRingSize()
	}
	s.mu.Lock()
	prevCols, prevRows := s.Cols, s.Rows
	s.Cols = cols
	s.Rows = rows
	s.mu.Unlock()
	if pty == nil {
		return ErrSessionNotLive
	}
	err := s.resizePtyMarked(pty, cols, rows)
	if err != nil {
		s.mu.Lock()
		if s.pty == pty {
			s.Cols, s.Rows = prevCols, prevRows
		}
		s.mu.Unlock()
	}
	return err
}

func (s *Session) seedRingSize() {
	s.lockScroll()
	defer s.scrollMu.Unlock()
	if s.scrollback.curCols != 0 || s.scrollback.curRows != 0 {
		return
	}
	cols, rows := s.Size()
	s.scrollback.seedSize(cols, rows)
}

func (s *Session) resizePtyMarked(pty Pty, cols, rows uint16) error {
	s.seedRingSize()
	prevCols, prevRows, wrote := s.noteSize(cols, rows)
	err := pty.Resize(cols, rows)
	if err != nil && wrote {
		s.noteSize(prevCols, prevRows)
	}
	return err
}

func (s *Session) noteSize(cols, rows uint16) (prevCols, prevRows uint16, wrote bool) {
	if cols == 0 || rows == 0 {
		return 0, 0, false
	}
	s.lockScroll()
	r := s.scrollback
	prevCols, prevRows = r.curCols, r.curRows
	if prevCols == cols && prevRows == rows {
		s.scrollMu.Unlock()
		return prevCols, prevRows, false
	}
	r.curCols, r.curRows = cols, rows
	s.publishMarkerLocked(sizeMarker(cols, rows))
	s.scrollMu.Unlock()
	s.snapshotMu.Lock()
	s.dirty = true
	s.snapshotMu.Unlock()
	return prevCols, prevRows, true
}

func (s *Session) noteSpawnSize() {
	s.redraw.mu.Lock()
	defer s.redraw.mu.Unlock()
	cols, rows := s.Size()
	if s.redraw.spawnSizeSeam != nil {
		s.redraw.spawnSizeSeam()
	}
	s.lockScroll()
	known := s.scrollback.curCols != 0 || s.scrollback.curRows != 0
	s.scrollMu.Unlock()
	if known {
		s.noteSize(cols, rows)
	}
}

func (s *Session) publishLocked(b []byte) {
	s.ringWriteLocked(b)
	s.mu.Lock()
	for _, c := range s.clients {
		s.sendToClient(c, b)
	}
	s.mu.Unlock()
}

func (s *Session) publishMarkerLocked(marker []byte) {
	s.ringWriteLocked(marker)
	s.mu.Lock()
	for _, c := range s.clients {
		if !c.plain {
			s.sendToClient(c, marker)
		}
	}
	s.mu.Unlock()
}

func (s *Session) sendToClient(c *client, data []byte) bool {
	if c.lost {
		return false
	}
	if len(c.pend) > 0 || len(c.ch) >= clientQueueMergeAt {
		return s.mergeToClient(c, data)
	}
	return s.enqueueToClient(c, data)
}

const (
	clientQueueMergeAt    = 32
	clientQueueFlushDelay = 2 * time.Millisecond
)

var clientQueueMaxBytes = 8 << 20

func (s *Session) enqueueToClient(c *client, data []byte) bool {
	c.trimLens()
	if c.strict {
		select {
		case c.ch <- data:
			c.lens, c.queued = append(c.lens, len(data)), c.queued+len(data)
			return true
		default:
			c.lost = true
			close(c.dropped)
			return false
		}
	}
	out := data
	if c.desynced {
		out = append(append([]byte(nil), resyncPreamble...), data...)
	}
	select {
	case c.ch <- out:
		c.lens, c.queued = append(c.lens, len(out)), c.queued+len(out)
		c.desynced = false
		return true
	default:
		c.desynced = true
		s.requestRedrawOnDrop()
		return false
	}
}

func (s *Session) mergeToClient(c *client, data []byte) bool {
	if c.backlog()+len(data) > clientQueueMaxBytes {
		c.pend = nil
		if c.strict {
			c.lost = true
			close(c.dropped)
		} else {
			c.desynced = true
			s.requestRedrawOnDrop()
		}
		return false
	}
	c.pend = append(c.pend, data...)
	if len(c.ch) < clientQueueMergeAt {
		s.flushClient(c)
	} else {
		s.armClientFlush(c)
	}
	return true
}

func (s *Session) flushClient(c *client) (moved bool) {
	for len(c.pend) > 0 && len(c.ch) < cap(c.ch) {
		n := min(len(c.pend), MaxCoalescedFrame)
		out := c.pend[:n:n]
		if c.pend = c.pend[n:]; len(c.pend) == 0 {
			c.pend = nil
		}
		s.enqueueToClient(c, out)
		moved = true
	}
	return moved
}

func (s *Session) sendEOF(c *client) {
	s.flushClient(c)
	if len(c.pend) == 0 {
		select {
		case c.ch <- nil:
			c.eof = false
			return
		default:
		}
	}
	c.eof = true
	s.armClientFlush(c)
}

const clientQueueFlushMaxDelay = 100 * time.Millisecond

func (s *Session) armClientFlush(c *client) {
	if c.flushArmed {
		return
	}
	c.flushArmed = true
	delay := c.flushDelay
	if delay < clientQueueFlushDelay {
		delay = clientQueueFlushDelay
	}
	time.AfterFunc(delay, func() { s.flushClientTimer(c) })
}

func (s *Session) flushClientTimer(c *client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.flushArmed = false
	if !slices.Contains(s.clients, c) {
		return
	}
	moved := s.flushClient(c)
	if c.eof && len(c.pend) == 0 {
		select {
		case c.ch <- nil:
			c.eof = false
			moved = true
		default:
		}
	}
	if len(c.pend) == 0 && !c.eof {
		c.flushDelay = 0
		return
	}
	if moved {
		c.flushDelay = 0
	} else {
		c.flushDelay = min(max(2*c.flushDelay, clientQueueFlushDelay), clientQueueFlushMaxDelay)
	}
	s.armClientFlush(c)
}

func (s *Session) readPump() {
	s.pumpEnter()
	defer s.pumpLeave()
	s.pumpLoop()
}

func (s *Session) startPump() {
	s.pumpEnter()
	go func() {
		defer s.pumpLeave()
		s.pumpLoop()
	}()
}

func (s *Session) pumpLoop() {
	buf := make([]byte, 32*1024)
	var apiTail []byte
	for {
		s.pumpBeforeRead()
		n, err := s.pty.Read(buf)
		s.pumpAfterRead()
		if n > 0 {
			data := make([]byte, n)
			copy(data, buf[:n])
			s.publishPumpData(data)
			s.observePumpData(data, apiTail)
			apiTail = nextQuotaTail(apiTail, data)
		}
		if err != nil {
			if pumpWakeErr(err) {
				s.pumpWakeNap()
				continue
			}
			s.pumpClosed()
			return
		}
	}
}

func (s *Session) publishPumpData(data []byte) {
	s.lockScroll()
	s.publishLocked(data)
	s.scrollMu.Unlock()
	handshake := ptyHandshakeFilterOn.Load() && ptyHandshakeOnly(data)
	s.snapshotMu.Lock()
	s.dirty = true
	if !handshake || s.handshakeSettled {
		s.handshakeSettled = true
		s.lastOutput = time.Now()
		s.endFirstOutputWaitLocked()
	}
	s.snapshotMu.Unlock()
	s.learnShellMarks(data)
}

func (s *Session) observePumpData(data, apiTail []byte) {
	if s.noteQuotaOutput(data) {
		s.maybeStartClaudeFailover()
	}
	s.recordAPILimit(apiTail, data)
	s.noteCredRefusalText(apiTail, data)
}

func (s *Session) recordAPILimit(apiTail, data []byte) {
	kind := detectAPILimit(apiTail, data)
	if kind == "" || s.AgentSnapshot() != claudeAgentID || !s.billsAPIKey() || !s.noteAPILimitFirstHit(kind) {
		return
	}
	RecordAPILimit(time.Now(), kind)
}

func (s *Session) pumpWakeNap() {
	if !s.pumpIsPaused() {
		time.Sleep(time.Millisecond)
	}
}

func (s *Session) pumpClosed() {
	s.snapshotMu.Lock()
	s.endFirstOutputWaitLocked()
	s.snapshotMu.Unlock()
	s.mu.Lock()
	if !s.respawnKeepClients {
		s.endClientsLocked()
	}
	s.mu.Unlock()
	s.markExited()
}

func (s *Session) endClientsLocked() {
	for _, c := range s.clients {
		s.sendEOF(c)
	}
}

func (s *Session) endClients() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endClientsLocked()
}

func (s *Session) setRespawnKeepClients(v bool) {
	s.mu.Lock()
	s.respawnKeepClients = v
	s.mu.Unlock()
}

func (s *Session) markExited() {
	cwd := procCwd(s)

	s.mu.Lock()
	if s.killed {
		s.mu.Unlock()
		return
	}
	pty := s.pty
	rcPath := s.rcPath
	zdotDir := s.zdotDir
	s.pty = nil
	s.rcPath = ""
	s.zdotDir = ""
	s.mu.Unlock()

	if pty != nil {
		_ = pty.Close()
	}
	if rcPath != "" {
		_ = os.Remove(rcPath)
	}
	if zdotDir != "" {
		_ = os.RemoveAll(zdotDir)
	}

	s.snapshotMu.Lock()
	if cwd != "" {
		s.savedCwd = cwd
	}
	s.dormant = true
	s.snapshotMu.Unlock()
}

func newSessionID() string {
	var buf [8]byte
	if _, err := sessionIDRandRead(buf[:]); err != nil {
		panic(fmt.Sprintf("terminal: newSessionID: crypto/rand unavailable: %v", err))
	}
	return fmt.Sprintf("%x", buf)
}

var sessionIDRandRead = rand.Read

func resolveSsgBinPath() (string, error) {
	if v := os.Getenv("SSG_BIN"); v != "" {
		return checkSsgBinEnv(v)
	}
	if path, ok := ssgBinFromExecutable(); ok {
		return path, nil
	}
	for _, name := range []string{"ssg", "ssg.exe"} {
		if path, err := lookupExec(name); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("resolveSsgBin: ssg not found in PATH or executable dir")
}

func checkSsgBinEnv(v string) (string, error) {
	if isGoTestBinaryPath(v) {
		return "", fmt.Errorf("refusing Go test binary SSG_BIN %q", v)
	}
	return v, nil
}

func ssgBinFromExecutable() (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	if !config.RunningFromTestBinary() {
		if _, err := statExe(exe); err == nil {
			return exe, true
		}
		return "", false
	}
	if fallback := config.SSGBinary(); fallback != "" && fallback != exe {
		if path, err := lookupExec(fallback); err == nil {
			return path, true
		}
	}
	return "", false
}

func isGoTestBinaryPath(path string) bool {
	base := filepath.Base(path)
	return base == ".test" ||
		base == ".test.exe" ||
		strings.HasSuffix(base, ".test") ||
		strings.HasSuffix(base, ".test.exe") ||
		strings.Contains(filepath.ToSlash(path), "/go-build")
}

var statExe = func(path string) (os.FileInfo, error) {
	return os.Stat(path)
}

func execLookPath(name string) (string, error) {
	return exec.LookPath(name)
}

var lookupExec = func(name string) (string, error) {
	return execLookPath(name)
}

func newDormantSession(id, title string, cols, rows uint16, cwd string, created time.Time, restoreCmd string) *Session {
	return &Session{
		ID:             id,
		Title:          title,
		Cols:           cols,
		Rows:           rows,
		Created:        created,
		LastActivity:   created,
		scrollback:     newRing(scrollbackCap),
		dormant:        true,
		savedCwd:       cwd,
		restoreCommand: restoreCmd,
	}
}

func (s *Session) LoadScrollback(data []byte) {
	s.lockScroll()
	s.scrollback.write(data)
	s.ringEndA.Store(s.scrollback.total)
	s.scrollMu.Unlock()
}

var createPtyInDir = newPtyInDir

var spawnPtyInDir = newPtyInDir

const agentRespawnMaxConcurrent = 2

var agentRespawnSem = make(chan struct{}, agentRespawnMaxConcurrent)

var agentRespawnStagger = 750 * time.Millisecond

var (
	agentRespawnStaggerMu sync.Mutex
	agentRespawnLastStart time.Time
)

func acquireAgentRespawnSlot() func() {
	agentRespawnSem <- struct{}{}

	agentRespawnStaggerMu.Lock()
	if wait := agentRespawnStagger - time.Since(agentRespawnLastStart); wait > 0 {
		agentRespawnStaggerMu.Unlock()
		time.Sleep(wait)
		agentRespawnStaggerMu.Lock()
	}
	agentRespawnLastStart = time.Now()
	agentRespawnStaggerMu.Unlock()

	return func() { <-agentRespawnSem }
}

var agentInjectFunc = InjectCommand

var buildAgentRestoreFunc = func(ag Agent, sessionID string, singleOfKind bool) string {
	return ag.BuildRestore(sessionID, singleOfKind)
}

var discoverAgentSessionIDFunc = func(ag Agent, cwd string, since time.Time, taken func(string) bool) (string, bool) {
	return ag.DiscoverSessionID(cwd, since, taken)
}

func (s *Session) injectAgentRestore() { s.injectAgentRestoreFrom("injectAgentRestore") }

func (s *Session) injectAgentRestoreFrom(caller string) {
	s.injectAgentRestoreMode(caller, false)
}

func (s *Session) restoreBoundaryFor(caller string, holdWhenLimited bool) (boundary, hold bool) {
	boundary = s.takeRestoreBoundary()
	if caller == heldRestoreCaller {
		return s.takeHeldBoundary(), true
	}
	return boundary, holdWhenLimited
}

func (s *Session) prepareRestoreAgent(agentID, caller string) (Agent, bool) {
	log.Printf("[terminal/claude-resume] session %s: restore requested via %s (agent %s)", s.ID, caller, agentID)
	ag, ok := AgentByID(agentID)
	if !ok {
		s.setAgentResumed(false)
		return ag, false
	}
	if !s.restoreAllowed(ag, "") {
		return ag, false
	}
	ag = s.claudeAgentWithModel(ag)
	if ag.ID == geminiAgentID {
		ag = ag.WithModel(s.shellInference().model)
	}
	s.stampRestoreAttempt(ag)
	return ag, true
}

func restoreReprintsBoundary(boundary, fresh bool, ag Agent, restore string) bool {
	return boundary && !fresh && ag.ID == claudeAgentID && restore != ag.Launch
}

func (s *Session) injectAgentRestoreMode(caller string, holdWhenLimited bool) {
	s.bumpResumeNudgeGen()
	fresh := s.takeAgentFreshOnce()
	boundary, holdWhenLimited := s.restoreBoundaryFor(caller, holdWhenLimited)
	agentID := s.AgentSnapshot()
	ag, ok := s.prepareRestoreAgent(agentID, caller)
	if !ok {
		return
	}

	singleOfKind := s.hub.countByAgentKind(agentID) == 1
	if fresh {
		singleOfKind = false
	}
	sessionID := s.AgentSessionIDSnapshot()
	if s.anotherPaneRunsAgentSession(agentID, sessionID) {
		return
	}
	rec := s.restartLaunchRecord(ag, sessionID)
	if s.claudeRestoreHeld(ag, caller, holdWhenLimited) {
		s.carryHeldBoundary(boundary)
		return
	}
	sessionID, fresh, freshMode := s.dropStaleResumeID(ag, sessionID)
	restore := buildAgentRestoreFunc(ag, sessionID, singleOfKind)
	if restore == "" {
		s.setAgentResumed(false)
		return
	}
	reprints := restoreReprintsBoundary(boundary, fresh, ag, restore)
	replay := s.restartReplayFor(rec, fresh, freshMode)
	restore, promptOnLine, deferred, replay, ok := s.finishRestoreTextReplay(ag, restore, sessionID, fresh, freshMode, replay)
	if !ok {
		return
	}
	if !s.restoreAllowed(ag, " before typing") {
		return
	}
	if reprints {
		s.publishRestoreBoundary()
	}
	s.typeAgentRestore(ag, agentID, restore, sessionID, promptOnLine, deferred, replay)
}

func (s *Session) restoreRunIn(line string) string {
	return WithTypedRunIn(RunningShellFamily(s.ShellPref, runtime.GOOS), line)
}

func (s *Session) typeAgentRestore(ag Agent, agentID, restore, sessionID string, promptOnLine bool, deferred string, replay *restartReplay) {
	if ag.ID == claudeAgentID {
		restore = s.claudeLineWithoutAPIEnv(restore)
	}
	restore = s.restoreRunIn(restore)
	if !typedLineFits(restore, 0) {
		log.Printf("[terminal] EnsureLive: restore line for session %s (%s) is %d bytes with its newline, over the %d byte tty line limit; nothing typed", s.ID, agentID, len(restore)+1, typedLineLimit)
		s.setAgentResumed(false)
		return
	}
	if err := agentInjectFunc(s, restore); err != nil {
		log.Printf("[terminal] EnsureLive: inject agent restore for session %s (%s): %v", s.ID, agentID, err)
		s.setAgentResumed(false)
		return
	}
	s.setAgentResumed(true)
	s.commitRestartReplay(replay)
	s.afterRestoreTyped(ag, sessionID, promptOnLine, deferred)
}

func (s *Session) armRestoreBoundary() {
	s.snapshotMu.Lock()
	s.restoreArm = true
	s.heldRestoreArm = false
	s.snapshotMu.Unlock()
}

const heldRestoreCaller = "restore at first reset"

func (s *Session) carryHeldBoundary(boundary bool) {
	s.snapshotMu.Lock()
	s.heldRestoreArm = boundary
	s.snapshotMu.Unlock()
}

func (s *Session) takeHeldBoundary() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	armed := s.heldRestoreArm
	s.heldRestoreArm = false
	return armed
}

func (s *Session) takeRestoreBoundary() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	armed := s.restoreArm
	s.restoreArm = false
	return armed
}

var restoreBoundary = []byte("\x1b[2J\x1b[3J\x1b[H")

const clientModeReset = "\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l\x1b[?1015l\x1b[?1004l"

func (s *Session) publishRestoreBoundary() { s.publishToRing(restoreBoundary) }

func (s *Session) publishClientModeReset() { s.publishToRing([]byte(clientModeReset)) }

func (s *Session) publishToRing(b []byte) {
	s.lockScroll()
	s.publishLocked(b)
	s.scrollMu.Unlock()
	s.snapshotMu.Lock()
	s.dirty = true
	s.snapshotMu.Unlock()
}

func (s *Session) restoreAllowed(ag Agent, stage string) bool {
	if err := s.checkShellInference(ag.ID); err != nil {
		log.Printf("[terminal] session %s: restore of agent %s refused%s — %v", s.ID, ag.ID, stage, err)
		s.setAgentResumed(false)
		return false
	}
	return true
}

func (s *Session) stampRestoreAttempt(ag Agent) {
	if ag.ResumeStrategy == ResumeDiscover && s.AgentSessionIDSnapshot() == "" && s.hub != nil {
		s.hub.runAgentDiscovery()
	}

	s.snapshotMu.Lock()
	s.agentRestoredAt = time.Now()
	s.agentDiscoveryExpiredLogged = false
	s.snapshotMu.Unlock()
}

func (s *Session) anotherPaneRunsAgentSession(agentID, sessionID string) bool {
	if sessionID == "" || !s.hub.liveAgentOwner(agentID, sessionID, s.ID) {
		return false
	}
	log.Printf("[terminal] EnsureLive: session %s not resumed — another live pane runs agent session %s", s.ID, sessionID)
	s.dropAgentRecord()
	s.flushManifestNow()
	s.setAgentResumed(false)
	return true
}

func (s *Session) dropStaleResumeID(ag Agent, sessionID string) (string, bool, string) {
	if ag.ID != claudeAgentID || !ValidAgentSessionID(sessionID) || claudeTranscriptPresent(s.claudeTranscriptDirs(), sessionID) {
		return sessionID, false, ""
	}
	log.Printf("[terminal] EnsureLive: session %s: no transcript for Claude session %s — plain launch", s.ID, sessionID)
	freshMode := s.clearStaleAgentSession()
	s.flushManifestNow()
	return "", true, freshMode
}

func (s *Session) claudeRestoreHeld(ag Agent, caller string, holdWhenLimited bool) bool {
	if ag.ID != claudeAgentID || s.claudeRestoreAccountGate(caller, holdWhenLimited) != claudeRestoreHold {
		return false
	}
	s.setAgentResumed(false)
	return true
}

var typedLineLimit = hostTypedLineLimit(runtime.GOOS)

func hostTypedLineLimit(goos string) int {
	switch goos {
	case "darwin":
		return 1024
	case "linux":
		return 4096
	}
	return 0
}

func typedLineFits(line string, reserve int) bool {
	return typedLineLimit <= 0 || len(line)+1+reserve <= typedLineLimit
}

func (s *Session) restoreLaunchFor(ag Agent, fresh bool, freshMode string) (claudeLaunch, bool) {
	launch, adopted := s.claudeLaunchForRestore(ag)
	if adopted {
		launch.fresh = fresh
		launch.args = withClaudePermissionMode(launch.args, freshMode)
		launch.busy = launch.busy && !fresh
		launch.machineRestart = s.machineRestartedSinceBusy()
	}
	return launch, adopted
}

func (s *Session) finishRestoreTextReplay(ag Agent, restore, sessionID string, fresh bool, freshMode string, replay *restartReplay) (string, bool, string, *restartReplay, bool) {
	launch, adopted := s.restoreLaunchFor(ag, fresh, freshMode)
	deferred, reserve := "", s.apiEnvStripReserve(ag)+len(s.restoreRunIn(""))
	replayLine, ok := s.restartReplayLine(ag, replay)
	if !ok {
		replay = nil
	}
	for {
		body, guardID, err := s.restoreTextWith(ag, restore, sessionID, freshMode, launch, adopted, replayLine)
		if err != nil {
			log.Printf("[terminal] EnsureLive: session %s not resumed — %v", s.ID, err)
			s.setAgentResumed(false)
			return "", false, "", nil, false
		}
		line := body
		if guardID != "" {
			line = s.guardResumeText(ag, guardID, body)
		}
		switch {
		case replay != nil && LaunchLineTamperBlocked(line):
			log.Printf("[terminal] EnsureLive: session %s: the launch prompt line is blocked by tamper protect — plain launch, replay spent", s.ID)
			s.spendRestartReplay()
			replay, replayLine = nil, ""
		case typedLineFits(line, reserve):
			return line, launch.busy, deferred, replay, true
		case replay != nil:
			log.Printf("[terminal] EnsureLive: session %s: the launch prompt does not fit the tty line limit — plain launch", s.ID)
			replay, replayLine = nil, ""
		case launch.busy:
			launch.busy, deferred = false, busyResumePrompt(launch.machineRestart)
		default:
			return body, false, deferred, nil, true
		}
	}
}

func (s *Session) restoreTextWith(ag Agent, restore, sessionID, freshMode string, launch claudeLaunch, adopted bool, replayLine string) (string, string, error) {
	guardID := ""
	if replayLine != "" {
		restore = replayLine
	} else if adopted {
		built, err := s.adoptedClaudeCommand(ag, sessionID, launch)
		if err != nil {
			return "", "", err
		}
		restore = built
		if !launch.fresh && ValidAgentSessionID(sessionID) {
			guardID = sessionID
		}
	} else if ag.ID == claudeAgentID {
		restore += s.plainRestoreModeFlag(ag, sessionID, freshMode)
	}
	restore = s.claudeRecordedEnvCommand(RunningShellFamily(s.ShellPref, runtime.GOOS), restore)
	restore, err := s.claudeAccountRestoreText(restore)
	return restore, guardID, err
}

func (s *Session) afterRestoreTyped(ag Agent, sessionID string, promptOnLine bool, deferred string) {
	if ag.ID != claudeAgentID {
		return
	}
	if deferred == "" && s.markResumeTyped(promptOnLine) {
		s.flushManifestNow()
	}
	if !promptOnLine {
		s.startResumeNoticeWatch(deferred, sessionID)
	}
}

func (s *Session) markResumeTyped(promptTyped bool) bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	changed := s.agentBusy || (promptTyped && !s.agentContinued)
	s.agentBusy = false
	s.agentBootID = ""
	if promptTyped {
		s.agentContinued = true
	}
	return changed
}

func (s *Session) plainRestoreModeFlag(ag Agent, sessionID, freshMode string) string {
	f := RunningShellFamily(s.ShellPref, runtime.GOOS)
	if freshMode != "" {
		return ag.permissionModeFlag(f, freshMode)
	}
	if !ValidAgentSessionID(sessionID) {
		return ""
	}
	return ag.permissionModeFlag(f, s.claudeResumeMode(s.defaultClaudeDir(), sessionID))
}

func (s *Session) clearStaleAgentSession() string {
	mode := s.claudeResumeMode(s.defaultClaudeDir(), s.AgentSessionIDSnapshot())
	s.snapshotMu.Lock()
	if o := s.claudeFO.modeOverride; o.mode != "" {
		s.setModeOverrideLocked(claudeModeOverride{mode: o.mode})
	}
	s.AgentSessionID = ""
	s.agentBusy = false
	s.agentContinued = false
	s.agentBootID = ""
	s.snapshotMu.Unlock()
	return mode
}

func (s *Session) dropAgentRecord() {
	s.snapshotMu.Lock()
	s.Agent, s.AgentSessionID = "", ""
	s.agentArgs, s.agentConfigDir, s.agentModel = nil, "", ""
	s.agentUltracode, s.agentSkipPermsEnv = false, false
	s.agentBusy, s.agentContinued, s.agentOrigin, s.agentBootID = false, false, "", ""
	s.snapshotMu.Unlock()
}

func (s *Session) flushManifestNow() {
	h := s.hub
	if h == nil || h.st == nil {
		return
	}
	if err := h.writeManifest(); err != nil {
		log.Printf("[terminal/persist] flushManifestNow %s: %v", s.ID, err)
		s.snapshotMu.Lock()
		s.dirty = true
		s.snapshotMu.Unlock()
	}
}

func (s *Session) claudeTranscriptDirs() []string {
	var dirs []string
	s.snapshotMu.Lock()
	recorded := s.agentConfigDir
	s.snapshotMu.Unlock()
	if validClaudeConfigDir(recorded) {
		dirs = append(dirs, recorded)
	}
	store := ActiveClaudeAccountStore()
	if acct := s.ClaudeAccountSnapshot(); acct != "" && acct != DefaultClaudeAccountID {
		if a, err := store.Get(acct); err == nil && validClaudeConfigDir(a.ConfigDir) {
			dirs = append(dirs, a.ConfigDir)
		}
	}
	return append(dirs, s.defaultClaudeDir())
}

func (h *Hub) machineRestarted() bool {
	return h != nil && h.priorBootID != "" && h.bootID != "" && h.priorBootID != h.bootID
}

func (s *Session) machineRestartedSinceBusy() bool {
	s.snapshotMu.Lock()
	paneBoot := s.agentBootID
	s.snapshotMu.Unlock()
	if h := s.hub; h != nil && paneBoot != "" && h.bootID != "" {
		return paneBoot != h.bootID
	}
	return s.hub.machineRestarted()
}

func (h *Hub) liveAgentOwner(agentID, sessionID, exceptID string) bool {
	if h == nil || sessionID == "" {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for id, o := range h.sessions {
		if id == exceptID || o.isDormant() {
			continue
		}
		if o.AgentSnapshot() == agentID && o.AgentSessionIDSnapshot() == sessionID {
			return true
		}
	}
	return false
}

func (s *Session) setAgentResumed(v bool) {
	s.snapshotMu.Lock()
	s.agentResumed = &v
	s.snapshotMu.Unlock()
}

func (s *Session) EnsureLive() error { return s.EnsureLiveFrom("EnsureLive") }

func (s *Session) EnsureLiveFrom(caller string) error {
	s.ensureLiveMu.Lock()
	defer s.ensureLiveMu.Unlock()
	return s.ensureLiveHeld(caller)
}

func (s *Session) ensureLiveHeld(caller string) error {
	s.snapshotMu.Lock()
	dormant := s.dormant
	priorUngoverned := s.Ungoverned
	s.snapshotMu.Unlock()
	if !dormant {
		return nil
	}

	releaseSlot, err := s.reserveLiveSlot()
	if err != nil {
		return err
	}
	defer releaseSlot()

	defer s.markRecovering()()

	isAgent := s.AgentSnapshot() != ""
	defer respawnSlotFor(isAgent)()

	cwd := s.respawnCwd()

	governed := terminalGoverned() && !priorUngoverned
	artifacts, err := s.ensureLiveShell(governed)
	if err != nil {
		return err
	}

	pty, shellInf, err := s.spawnRespawnPty(artifacts, cwd)
	if err != nil {
		return err
	}

	s.resetShellMarks()

	if err := s.commitRespawnPty(pty, artifacts); err != nil {
		return err
	}
	s.publishClientModeReset()
	netallow.RebindDefault(s.ID, ptyChildPid(pty))

	s.markRespawned(shellInf, governed)
	releaseSlot()

	if !governed {
		s.noteUngovernedRespawn(priorUngoverned)
	}

	s.noteSpawnSize()
	ensureLiveCommitted(s)
	s.startPump()

	if isAgent {
		s.armRestoreBoundary()
		s.injectRestoreWithTrustWatch(caller)
		s.takeRestoreBoundary()
	}
	return nil
}

func (s *Session) ensureLiveShell(governed bool) (*launchArtifacts, error) {
	if governed {
		artifacts, err := governedShell(s.ID, s.ShellPref)
		if err != nil {
			return nil, fmt.Errorf("EnsureLive: governed shell: %w", err)
		}
		return artifacts, nil
	}
	artifacts, err := plainShell(s.ShellPref)
	if err != nil {
		return nil, fmt.Errorf("EnsureLive: plain shell: %w", err)
	}
	return artifacts, nil
}

func (s *Session) reserveLiveSlot() (func(), error) {
	if s.hub == nil {
		return func() {}, nil
	}
	return s.hub.reserveRevive(s.ID, s.capWS)
}

func (s *Session) markRecovering() func() {
	s.snapshotMu.Lock()
	s.recovering = true
	s.snapshotMu.Unlock()
	return func() {
		s.snapshotMu.Lock()
		s.recovering = false
		s.snapshotMu.Unlock()
	}
}

func respawnSlotFor(isAgent bool) func() {
	if !isAgent {
		return func() {}
	}
	return acquireAgentRespawnSlot()
}

func (s *Session) respawnCwd() string {
	cwd := startCwd(s.savedCwd)
	if cwd != s.savedCwd && s.savedCwd != "" {
		log.Printf("[terminal/persist] EnsureLive: cwd %q not accessible, using %q", s.savedCwd, cwd)
	}
	return cwd
}

func (s *Session) spawnRespawnPty(artifacts *launchArtifacts, cwd string) (Pty, inferenceShell, error) {
	forgetClaudeHookState(s.ID)
	s.revalidateAPIFallback()
	env := buildSessionEnv(withPaneEnv(artifacts.env, s.ID))
	ssgBin, lookErr := resolveSsgBin()
	if lookErr != nil {
		removeLaunchArtifacts(artifacts)
		return nil, inferenceShell{}, fmt.Errorf("EnsureLive: resolve ssg binary: %w", lookErr)
	}
	env = append(env, "SSG_BIN="+ssgBin)
	env = overlayCreateEnv(env, s.CreateEnv(), s.ID)
	env, shellInf, infErr := applyInferenceEnvPref(env, s.AgentSnapshot(), s.APIUsageSnapshot(), s.credOverrideSnapshot())
	if infErr != nil {
		removeLaunchArtifacts(artifacts)
		return nil, inferenceShell{}, infErr
	}
	env = append(env, "PWD="+cwd)

	spawnCols, spawnRows := s.Size()
	pty, err := spawnPtyInDir(artifacts.shell, artifacts.args, env, spawnCols, spawnRows, cwd)
	if err != nil {
		removeLaunchArtifacts(artifacts)
		return nil, inferenceShell{}, fmt.Errorf("EnsureLive: new pty: %w", err)
	}
	return pty, shellInf, nil
}

func (s *Session) commitRespawnPty(pty Pty, artifacts *launchArtifacts) error {
	s.mu.Lock()
	if s.killed {
		s.mu.Unlock()
		_ = pty.Close()
		removeLaunchArtifacts(artifacts)
		return fmt.Errorf("EnsureLive: session already killed")
	}
	s.pty = pty
	s.rcPath = artifacts.rcPath
	s.zdotDir = artifacts.zdotDir
	s.mu.Unlock()
	return nil
}

func (s *Session) markRespawned(shellInf inferenceShell, governed bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	s.seedLastOutputLocked(time.Now())
	s.endFirstOutputWaitLocked()
	s.awaitFirstOutput = true
	s.handshakeSettled = false
	s.firstOutputCh = make(chan struct{})
	s.dormant = false
	s.shellInf = shellInf
	s.credSw.override, s.credSw.allRefused, s.credSw.spawnedAt = "", false, claudeFailoverNow()
	s.credSw.restoredID, s.credSw.restoredLabel = "", ""
	s.credSw.pending = credPending{}
	s.resetAPIKeyProofLocked(time.Now())
	s.apiLimitSeen = nil
	s.notePaneRespawnLocked(claudeFailoverNow())
	s.Ungoverned = !governed
}

var ensureLiveCommitted = func(*Session) {}

func (s *Session) noteUngovernedRespawn(priorUngoverned bool) {
	if priorUngoverned {
		log.Printf("[terminal] WARNING: EnsureLive %s: UNGOVERNED by operator request — commands in this pane are not evaluated", s.ID)
	} else {
		log.Printf("[terminal] WARNING: EnsureLive %s: [terminal].govern = false — spawning an UNGOVERNED shell (no SSG evaluation) for this dashboard terminal pane", s.ID)
	}
	banner := terminalUngovernedBanner
	if priorUngoverned {
		banner = terminalOperatorOptOutBanner
	}
	s.lockScroll()
	s.ringWriteLocked([]byte(banner))
	s.scrollMu.Unlock()
}

func (s *Session) capturedCwd() string {
	cwd := procCwd(s)
	if cwd != "" {
		return cwd
	}
	s.snapshotMu.Lock()
	saved := s.savedCwd
	s.snapshotMu.Unlock()
	return saved
}

func (h *Hub) Restorable() []*Session {
	return h.restorableWhere(func(s *Session) bool { return s.RestorableReason() != "" })
}

func (h *Hub) restorableDormant() []*Session {
	return h.restorableWhere(func(s *Session) bool { return s.AgentSnapshot() != "" && s.isDormant() })
}

func (h *Hub) restorableWhere(keep func(*Session) bool) []*Session {
	h.mu.RLock()
	out := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		if keep(s) && !s.Hibernated() {
			out = append(out, s)
		}
	}
	h.mu.RUnlock()
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

type RestoreResult struct {
	ID  string
	Err error
}

const defaultRestoreSpacing = 500 * time.Millisecond

var sleepFunc = time.Sleep

func (h *Hub) RestoreAll(spacing time.Duration) []RestoreResult {
	return h.RestoreAllFrom("RestoreAll", spacing)
}

func (h *Hub) RestoreAllFrom(caller string, spacing time.Duration) []RestoreResult {
	LogRestoreAll(caller, len(h.Restorable()))
	results := h.restoreAllIfFrom(caller, spacing, func() bool { return true })
	for _, s := range h.restorableWhere(func(s *Session) bool { return s.RestorableReason() == restorableClaudeExited }) {
		if len(results) > 0 && spacing > 0 {
			sleepFunc(spacing)
		}
		results = append(results, RestoreResult{ID: s.ID, Err: s.resumeClaudeExited(caller)})
	}
	return results
}

func LogRestoreAll(caller string, count int) {
	log.Printf("[terminal/claude-resume] restore-all via %s: %d session(s)", caller, count)
}

func (h *Hub) restoreAllIf(spacing time.Duration, shouldContinue func() bool) []RestoreResult {
	return h.restoreAllIfFrom("restoreAllIf", spacing, shouldContinue)
}

func (h *Hub) restoreAllIfFrom(caller string, spacing time.Duration, shouldContinue func() bool) []RestoreResult {
	return h.restoreAllGatedFrom(caller, spacing, shouldContinue, nil)
}

func (h *Hub) restoreAllGated(spacing time.Duration, shouldContinue func() bool, begin func() func()) []RestoreResult {
	return h.restoreAllGatedFrom("restoreAllGated", spacing, shouldContinue, begin)
}

func (h *Hub) restoreAllGatedFrom(caller string, spacing time.Duration, shouldContinue func() bool, begin func() func()) []RestoreResult {
	sessions := h.dedupRestorable(h.restorableDormant())
	results := make([]RestoreResult, 0, len(sessions))
	for i, s := range sessions {
		if i > 0 && spacing > 0 {
			sleepFunc(spacing)
		}
		end := func() {}
		if begin != nil {
			end = begin()
		}
		if !shouldContinue() {
			end()
			break
		}
		err := s.EnsureLiveFrom("restore-all (" + caller + ")")
		end()
		results = append(results, RestoreResult{ID: s.ID, Err: err})
	}
	return results
}

func agentOwnerKey(agentID, sessionID string) string { return agentID + "|" + sessionID }

func (h *Hub) workspaceUpdated(sessionID string) time.Time {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	var newest time.Time
	for _, ws := range h.workspaces {
		if ws.updated.After(newest) && slices.Contains(ws.sessionIDs, sessionID) {
			newest = ws.updated
		}
	}
	return newest
}

func (h *Hub) newerPane(a, b *Session) bool {
	if !a.Created.Equal(b.Created) {
		return a.Created.After(b.Created)
	}
	if ua, ub := h.workspaceUpdated(a.ID), h.workspaceUpdated(b.ID); !ua.Equal(ub) {
		return ua.After(ub)
	}
	return a.ID > b.ID
}

func (h *Hub) dedupRestorable(cands []*Session) []*Session {
	liveOwned := h.liveOwnedAgentKeys()
	newest := h.newestPaneByAgentKey(cands)

	out := make([]*Session, 0, len(cands))
	demoted := false
	for _, s := range cands {
		if demoteDuplicatePane(s, liveOwned, newest) {
			demoted = true
			continue
		}
		out = append(out, s)
	}
	if demoted {
		h.writeDedupManifest()
	}
	return out
}

func (h *Hub) liveOwnedAgentKeys() map[string]bool {
	liveOwned := map[string]bool{}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, s := range h.sessions {
		if s.isDormant() {
			continue
		}
		if id := s.AgentSessionIDSnapshot(); id != "" {
			liveOwned[agentOwnerKey(s.AgentSnapshot(), id)] = true
		}
	}
	return liveOwned
}

func (h *Hub) newestPaneByAgentKey(cands []*Session) map[string]*Session {
	newest := map[string]*Session{}
	for _, s := range cands {
		id := s.AgentSessionIDSnapshot()
		if id == "" {
			continue
		}
		key := agentOwnerKey(s.AgentSnapshot(), id)
		if cur, ok := newest[key]; !ok || h.newerPane(s, cur) {
			newest[key] = s
		}
	}
	return newest
}

func demoteDuplicatePane(s *Session, liveOwned map[string]bool, newest map[string]*Session) bool {
	id := s.AgentSessionIDSnapshot()
	key := agentOwnerKey(s.AgentSnapshot(), id)
	if id == "" || (!liveOwned[key] && newest[key] == s) {
		return false
	}
	log.Printf("[terminal/restore] session %s: agent session %s runs in another pane — left as a plain shell", s.ID, id)
	s.dropAgentRecord()
	return true
}

func (h *Hub) writeDedupManifest() {
	if h.st == nil {
		return
	}
	if err := h.writeManifest(); err != nil {
		log.Printf("[terminal/restore] dedup writeManifest: %v", err)
	}
}

var ErrQuotaNoPeer = errors.New("terminal: no failover peer available")
var ErrQuotaUnknownTarget = errors.New("terminal: unknown failover agent")
var ErrQuotaUnavailableTarget = errors.New("terminal: failover agent unavailable")
var ErrQuotaCurrentTarget = errors.New("terminal: failover agent is the current agent")
var ErrQuotaAlreadyAttempted = errors.New("terminal: failover agent already attempted")

var ErrQuotaNoIncident = errors.New("terminal: no quota incident to fail over from")

var ErrQuotaClaudeNoCrossCLI = errors.New("terminal: no failover to another CLI: Claude runs or may run in this pane " +
	"(a Claude pane, a wsl or ssh session, or a process tree that could not be read in full). " +
	"A Claude pane recovers on Claude accounts only; for a wsl or ssh session, exit it, or start the other CLI in a new pane")

type QuotaFailoverResult struct {
	FromAgent string
	ToAgent   string
	Reason    QuotaKind
	Attempted []string
	Peers     []AgentStatus
}

func QuotaPeersRemaining(fromID string, attempted []string, statuses []AgentStatus) []AgentStatus {
	if fromID == claudeAgentID {
		return nil
	}
	seen := make(map[string]struct{}, len(attempted))
	for _, id := range attempted {
		seen[id] = struct{}{}
	}
	cands := FailoverCandidates(fromID, statuses)
	out := make([]AgentStatus, 0, len(cands))
	for _, st := range cands {
		if _, ok := seen[st.Agent.ID]; ok {
			continue
		}
		out = append(out, st)
	}
	return out
}

func (s *Session) QuotaKindSnapshot() QuotaKind {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.quotaKind
}

func (s *Session) QuotaAttemptedSnapshot() []string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if len(s.quotaAttempted) == 0 {
		return nil
	}
	out := make([]string, len(s.quotaAttempted))
	copy(out, s.quotaAttempted)
	return out
}

func (s *Session) observeQuotaOutput(chunk []byte) (latchedTokensExhausted bool) {
	_, tokens := s.observeQuotaOutputLatch(chunk)
	return tokens
}

func (s *Session) noteQuotaOutput(chunk []byte) (latchedTokensExhausted bool) {
	newLatch, tokens := s.observeQuotaOutputLatch(chunk)
	if newLatch {
		s.stampQuotaSourceFromProbe()
	}
	return tokens
}

func (s *Session) observeQuotaOutputLatch(chunk []byte) (newLatch, tokens bool) {
	if len(chunk) == 0 {
		return false, false
	}
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	tail := s.quotaTail
	defer func() { s.quotaTail = nextQuotaTail(tail, chunk) }()
	now, ok := s.quotaLatchGateLocked()
	if !ok {
		return false, false
	}
	kind := classifyQuotaRead(tail, chunk)
	if s.quotaReadSuppressedLocked(kind, tail, chunk) {
		return false, false
	}
	beforeKind, beforeAt := s.quotaKind, s.quotaLatchedAt
	tokens = s.latchQuotaKindLocked(kind, now)
	newLatch = s.quotaKind != beforeKind || !s.quotaLatchedAt.Equal(beforeAt)
	s.markClaudeQuotaOriginLocked(newLatch, tail, chunk)
	return newLatch, tokens
}

func (s *Session) quotaReadSuppressedLocked(kind QuotaKind, tail, chunk []byte) bool {
	if kind != QuotaTokensExhausted {
		return false
	}
	return s.billsAPIKeyNowLocked() || s.apiKeyLimitReadLocked(tail, chunk)
}

func (s *Session) markClaudeQuotaOriginLocked(newLatch bool, tail, chunk []byte) {
	if newLatch && s.Agent == "" && claudeOnlyQuotaText(tail, chunk) {
		s.quotaFromClaude = true
	}
}

func classifyQuotaRead(tail, chunk []byte) QuotaKind {
	kind := QuotaNone
	if quotaTriggerPossible(chunk) {
		kind = ClassifyProviderQuota(string(chunk))
	}
	if kind == QuotaNone {
		kind = classifyQuotaSpan(tail, chunk)
	}
	return kind
}

func (s *Session) quotaLatchGateLocked() (now time.Time, ok bool) {
	if s.quotaKind == QuotaTokensExhausted {
		if s.Agent != claudeAgentID || s.claudeFO.running {
			return time.Time{}, false
		}
		if now = claudeFailoverNow(); now.Sub(s.quotaLatchedAt) <= quotaRearmAfter {
			return time.Time{}, false
		}
		return now, true
	}
	return claudeFailoverNow(), true
}

func (s *Session) latchQuotaKindLocked(kind QuotaKind, now time.Time) bool {
	if kind == QuotaNone || (s.quotaKind != QuotaNone && kind != QuotaTokensExhausted) {
		return false
	}
	s.quotaKind, s.quotaLatchedAt = kind, now
	if kind == QuotaTokensExhausted {
		s.claudeFO.resetRetryBudgetLocked()
		s.claudeFO.retryable, s.claudeFO.refusedWhy = false, ""
		if s.claudeFO.limitAt.IsZero() {
			s.claudeFO.limitAt = now
		}
		s.claudeFO.openLimitEpisodeLocked(now)
		s.claudeFO.lastLatchAt = now
		s.claudeFO.contDoneAt, s.claudeFO.contDoneKey = time.Time{}, ""
	}
	return kind == QuotaTokensExhausted
}

const quotaTailMax = 64

func nextQuotaTail(tail, chunk []byte) []byte {
	if len(chunk) >= quotaTailMax {
		return append(tail[:0], chunk[len(chunk)-quotaTailMax:]...)
	}
	keep := min(len(tail), quotaTailMax-len(chunk))
	out := append(tail[:0], tail[len(tail)-keep:]...)
	return append(out, chunk...)
}

func classifyQuotaSpan(tail, chunk []byte) QuotaKind {
	if len(tail) == 0 {
		return QuotaNone
	}
	head := chunk[:min(len(chunk), quotaTailMax-1)]
	var joined [2 * quotaTailMax]byte
	n := copy(joined[:], tail)
	n += copy(joined[n:], head)
	if !quotaTriggerPossible(joined[:n]) {
		return QuotaNone
	}
	kind := ClassifyProviderQuota(string(joined[:n]))
	if kind == QuotaNone || ClassifyProviderQuota(string(tail)) == kind {
		return QuotaNone
	}
	return kind
}

func (s *Session) ObserveQuotaOutputForTest(chunk []byte) {
	s.noteQuotaOutput(chunk)
}

func (s *Session) SetLiveAgentForTest(id string) {
	s.liveAgentMu.Lock()
	defer s.liveAgentMu.Unlock()
	s.liveAgentCache = id
	s.liveAgentCacheAt = time.Now().Add(time.Hour)
	s.liveAgentPinned = true
}

func (s *Session) SetQuotaAttemptedForTest(ids []string) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if len(ids) == 0 {
		s.quotaAttempted = nil
		return
	}
	s.quotaAttempted = append([]string(nil), ids...)
}

func (s *Session) ApplyQuotaFailover(toAgent string) (QuotaFailoverResult, error) {
	s.quotaFailoverMu.Lock()
	defer s.quotaFailoverMu.Unlock()

	statuses := DetectAgents()
	toAgent = strings.TrimSpace(toAgent)

	s.snapshotMu.Lock()
	from := s.Agent
	reason := s.quotaKind
	attempted := append([]string(nil), s.quotaAttempted...)
	guard := s.quotaLoopGuardLocked()
	s.snapshotMu.Unlock()

	fail := func(err error) (QuotaFailoverResult, error) {
		return QuotaFailoverResult{
			FromAgent: from,
			Reason:    reason,
			Attempted: attempted,
			Peers:     QuotaPeersRemaining(from, guard, statuses),
		}, err
	}

	if s.CrossCLIFailoverRefused() {
		return QuotaFailoverResult{FromAgent: from, Reason: reason, Attempted: attempted}, ErrQuotaClaudeNoCrossCLI
	}

	if reason == QuotaNone {
		return QuotaFailoverResult{FromAgent: from, Reason: reason, Attempted: attempted}, ErrQuotaNoIncident
	}

	from = s.quotaFromAgent(from)
	if IsClaudeSession(from, "") {
		return QuotaFailoverResult{FromAgent: from, Reason: reason, Attempted: attempted}, ErrQuotaClaudeNoCrossCLI
	}

	target, err := resolveFailoverTarget(toAgent, from, guard, statuses)
	if err != nil {
		return fail(err)
	}

	if err := s.EnsureLiveFrom("ApplyQuotaFailover"); err != nil {
		return fail(err)
	}

	if err := s.quotaFailoverPreflight(target); err != nil {
		return fail(err)
	}

	s.waitShellStarted(quotaShellStartWait)

	s.quotaFailoverInterrupt()

	newSID := mintFailoverSessionID(target)
	launch := target.BuildLaunch(newSID)
	handoff := fmt.Sprintf("# ssg: quota failover %s -> %s (%s)", from, target.ID, reason)
	if err := agentInjectFunc(s, handoff); err != nil {
		return fail(err)
	}
	if err := agentInjectFunc(s, launch); err != nil {
		return fail(err)
	}

	attemptedOut, guardOut := s.commitQuotaFailover(from, target, newSID)

	peers := QuotaPeersRemaining(target.ID, guardOut, DetectAgents())
	return QuotaFailoverResult{
		FromAgent: from,
		ToAgent:   target.ID,
		Reason:    reason,
		Attempted: attemptedOut,
		Peers:     peers,
	}, nil
}

func (s *Session) quotaFailoverInterrupt() {
	if _, err := s.Write([]byte{0x03}); err != nil && !errors.Is(err, ErrSessionNotLive) {
		log.Printf("[terminal] quota failover: interrupt session %s: %v", s.ID, err)
	}
}

var quotaShellStartWait = 2 * time.Second

func (s *Session) endFirstOutputWaitLocked() {
	s.awaitFirstOutput = false
	if s.firstOutputCh != nil {
		close(s.firstOutputCh)
		s.firstOutputCh = nil
	}
}

func (s *Session) waitShellStarted(limit time.Duration) {
	s.snapshotMu.Lock()
	ch := s.firstOutputCh
	waiting := s.awaitFirstOutput && !s.dormant && ch != nil
	hook := s.shellWaitHook
	s.snapshotMu.Unlock()
	if !waiting {
		return
	}
	if hook != nil {
		hook()
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-ch:
	case <-timer.C:
		s.snapshotMu.Lock()
		if s.firstOutputCh == ch {
			s.awaitFirstOutput = false
		}
		s.snapshotMu.Unlock()
	}
}

func resolveFailoverTarget(toAgent, from string, attempted []string, statuses []AgentStatus) (Agent, error) {
	if toAgent == "" {
		peer, ok := NextFailoverPeer(from, attempted, statuses)
		if !ok {
			return Agent{}, ErrQuotaNoPeer
		}
		return peer, nil
	}
	return validateFailoverTarget(toAgent, from, attempted, statuses)
}

func validateFailoverTarget(toAgent, from string, attempted []string, statuses []AgentStatus) (Agent, error) {
	if toAgent == from {
		return Agent{}, ErrQuotaCurrentTarget
	}
	for _, id := range attempted {
		if id == toAgent {
			return Agent{}, ErrQuotaAlreadyAttempted
		}
	}
	ag, ok := AgentByID(toAgent)
	if !ok {
		return Agent{}, ErrQuotaUnknownTarget
	}
	for _, st := range statuses {
		if st.Agent.ID == toAgent && st.Available {
			return ag, nil
		}
	}
	return Agent{}, ErrQuotaUnavailableTarget
}

func (s *Session) quotaFailoverPreflight(target Agent) error {
	if err := s.checkShellInference(target.ID); err != nil {
		return err
	}
	return nil
}

func mintFailoverSessionID(target Agent) string {
	if target.ResumeStrategy != ResumePreset {
		return ""
	}
	sid, sidErr := NewAgentSessionID()
	if sidErr != nil {
		log.Printf("[terminal] quota failover: mint agent session id for %q: %v", target.ID, sidErr)
		return ""
	}
	return sid
}

func (s *Session) quotaLoopGuardLocked() []string {
	out := make([]string, 0, len(s.quotaAttempted)+1)
	out = append(out, s.quotaAttempted...)
	if s.quotaOrigin != "" {
		out = append(out, s.quotaOrigin)
	}
	return out
}

func (s *Session) QuotaLoopGuardSnapshot() []string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.quotaLoopGuardLocked()
}

func (s *Session) QuotaRowSnapshot() (kind QuotaKind, attempted []string, from string, guard []string) {
	s.snapshotMu.Lock()
	kind, from = s.quotaKind, s.Agent
	if len(s.quotaAttempted) > 0 {
		attempted = append([]string(nil), s.quotaAttempted...)
	}
	guard = s.quotaLoopGuardLocked()
	s.snapshotMu.Unlock()
	if kind != QuotaNone {
		from = s.quotaFromAgent(from)
	}
	return kind, attempted, from, guard
}

func (s *Session) commitQuotaFailover(from string, target Agent, newSID string) ([]string, []string) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if len(s.quotaAttempted) == 0 && s.quotaOrigin == "" {
		s.quotaOrigin = from
	}
	s.Agent = target.ID
	s.AgentSessionID = newSID
	s.resetAPIKeyProofLocked(s.apiSpawnAt)
	s.apiLimitSeen = nil
	s.credSw.pending = credPending{}
	s.agentArgs, s.agentConfigDir, s.agentBusy, s.agentOrigin, s.agentBootID = nil, "", false, "", ""
	s.agentModel = ""
	s.agentUltracode = false
	s.agentSkipPermsEnv = false
	s.ClaudeAccount = ""
	s.claudeFO.clearAccountState()
	s.quotaAttempted = append(s.quotaAttempted, target.ID)
	s.clearQuotaLatchLocked()
	return append([]string(nil), s.quotaAttempted...), s.quotaLoopGuardLocked()
}
