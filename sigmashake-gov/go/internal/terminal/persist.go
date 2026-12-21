package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"log"
	"maps"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

type manifestFile struct {
	Version           int                            `json:"version"`
	ActiveWorkspaceID string                         `json:"activeWorkspaceId,omitempty"`
	Workspaces        []workspaceRecord              `json:"workspaces"`
	ProjectLayouts    map[string]projectLayoutRecord `json:"projectLayouts,omitempty"`
	AutoRestoreAgents *bool                          `json:"autoRestoreAgents,omitempty"`
	BootID            string                         `json:"bootId,omitempty"`
	DeletedWorkspaces json.RawMessage                `json:"deletedWorkspaces,omitempty"`
}

type deletedWorkspaceRecord struct {
	ID      string    `json:"id"`
	Deleted time.Time `json:"deleted"`
}

const (
	deletedWSTTL = 30 * 24 * time.Hour
	deletedWSMax = 300
)

func boundDeleted(set map[string]time.Time, now time.Time) []deletedWorkspaceRecord {
	out := make([]deletedWorkspaceRecord, 0, len(set))
	for id, at := range set {
		if id == "" || now.Sub(at) > deletedWSTTL {
			continue
		}
		out = append(out, deletedWorkspaceRecord{ID: id, Deleted: at})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Deleted.Equal(out[j].Deleted) {
			return out[i].Deleted.Before(out[j].Deleted)
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > deletedWSMax {
		out = out[len(out)-deletedWSMax:]
	}
	return out
}

func (h *Hub) pruneDeletedLocked(now time.Time) {
	keep := boundDeleted(h.deletedWS, now)
	if len(keep) == len(h.deletedWS) {
		return
	}
	h.deletedWS = make(map[string]time.Time, len(keep))
	for _, r := range keep {
		h.deletedWS[r.ID] = r.Deleted
	}
}

func loadDeletedWorkspaces(raw json.RawMessage, now time.Time) map[string]time.Time {
	out := make(map[string]time.Time)
	if len(raw) == 0 {
		return out
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		log.Printf("[terminal/persist] deleted-workspace section unreadable: %v — starting with no tombstones", err)
		return out
	}
	for _, it := range items {
		var r deletedWorkspaceRecord
		if err := json.Unmarshal(it, &r); err != nil || r.ID == "" {
			log.Printf("[terminal/persist] skipped a bad deleted-workspace entry")
			continue
		}
		if prev, dup := out[r.ID]; !dup || r.Deleted.After(prev) {
			out[r.ID] = r.Deleted
		}
	}
	keep := boundDeleted(out, now)
	bounded := make(map[string]time.Time, len(keep))
	for _, r := range keep {
		bounded[r.ID] = r.Deleted
	}
	return bounded
}

type projectLayoutRecord struct {
	AppliedHash string `json:"appliedHash"`
	WorkspaceID string `json:"workspaceId"`
}

type workspaceRecord struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	Updated       time.Time       `json:"updated"`
	Layout        json.RawMessage `json:"layout,omitempty"`
	Rev           uint64          `json:"rev,omitempty"`
	SourceHash    string          `json:"sourceHash,omitempty"`
	Dir           string          `json:"dir,omitempty"`
	OwnedSessions []string        `json:"ownedSessions,omitempty"`
	Sessions      []sessionRecord `json:"sessions"`
}

//goperf:ignore GP001 wire key order
type sessionRecord struct {
	ID                      string                   `json:"id"`
	Title                   string                   `json:"title"`
	Cols                    uint16                   `json:"cols"`
	Rows                    uint16                   `json:"rows"`
	Cwd                     string                   `json:"cwd"`
	Created                 time.Time                `json:"created"`
	RestoreCommand          string                   `json:"restoreCommand,omitempty"`
	Agent                   string                   `json:"agent,omitempty"`
	ShellPref               string                   `json:"shellPref,omitempty"`
	AgentSessionID          string                   `json:"agentSessionId,omitempty"`
	ClaudeAccount           string                   `json:"claudeAccount,omitempty"`
	OS                      string                   `json:"os,omitempty"`
	Host                    string                   `json:"host,omitempty"`
	Ungoverned              bool                     `json:"ungoverned,omitempty"`
	AgentArgs               []string                 `json:"agentArgs,omitempty"`
	AgentConfigDir          string                   `json:"agentConfigDir,omitempty"`
	AgentBusy               bool                     `json:"agentBusy,omitempty"`
	AgentOrigin             string                   `json:"agentOrigin,omitempty"`
	AgentModel              string                   `json:"agentModel,omitempty"`
	AgentUltracode          bool                     `json:"agentUltracode,omitempty"`
	APIUsage                bool                     `json:"apiUsage,omitempty"`
	APIFallback             bool                     `json:"apiFallback,omitempty"`
	APIKeyAccepted          bool                     `json:"apiKeyAccepted,omitempty"`
	APIKeyPid               int                      `json:"apiKeyPid,omitempty"`
	InferenceCred           string                   `json:"inferenceCred,omitempty"`
	InferenceLabel          string                   `json:"inferenceLabel,omitempty"`
	AgentSkipPermissionsEnv bool                     `json:"agentSkipPermissionsEnv,omitempty"`
	Prompt                  string                   `json:"prompt,omitempty"`
	LaunchPrompt            string                   `json:"launchPrompt,omitempty"`
	LaunchMode              string                   `json:"launchMode,omitempty"`
	LaunchSID               string                   `json:"launchSid,omitempty"`
	LaunchReplayed          bool                     `json:"launchReplayed,omitempty"`
	AgentContinued          bool                     `json:"agentContinued,omitempty"`
	AgentBootID             string                   `json:"agentBootId,omitempty"`
	ClaudeModeOverride      string                   `json:"claudeModeOverride,omitempty"`
	ClaudeModeSid           string                   `json:"claudeModeSid,omitempty"`
	ClaudeModeSeen          string                   `json:"claudeModeSeen,omitempty"`
	CloseOnDone             bool                     `json:"closeOnDone,omitempty"`
	ClaudeAutoRestart       *claudeAutoRestartRecord `json:"claudeAutoRestart,omitempty"`
	OperatorText            *operatorTextRecord      `json:"operatorText,omitempty"`
	Env                     map[string]string        `json:"env,omitempty"`
}

type WorkspaceMeta struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	SessionCount int       `json:"sessionCount"`
	WindowCount  int       `json:"windowCount"`
	Updated      time.Time `json:"updated"`
	Dir          string    `json:"dir,omitempty"`
}

//goperf:ignore GP001 wire key order
type SessionMeta struct {
	ID               string            `json:"id"`
	Title            string            `json:"title"`
	Cols             uint16            `json:"cols"`
	Rows             uint16            `json:"rows"`
	Cwd              string            `json:"cwd"`
	Created          time.Time         `json:"created"`
	RestoreCommand   string            `json:"restoreCommand,omitempty"`
	Dormant          bool              `json:"dormant"`
	Agent            string            `json:"agent,omitempty"`
	ShellPref        string            `json:"shellPref,omitempty"`
	AgentSessionID   string            `json:"agentSessionId,omitempty"`
	ClaudeAccount    string            `json:"claudeAccount,omitempty"`
	AgentModel       string            `json:"agentModel,omitempty"`
	AgentUltracode   bool              `json:"agentUltracode,omitempty"`
	APIUsage         bool              `json:"apiUsage,omitempty"`
	OwnerWorkspaceID string            `json:"ownerWorkspaceId,omitempty"`
	Env              map[string]string `json:"env,omitempty"`
}

type Workspace struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Dir      string          `json:"dir,omitempty"`
	Rev      uint64          `json:"rev"`
	Layout   json.RawMessage `json:"layout,omitempty"`
	Sessions []SessionMeta   `json:"sessions"`
}

type store struct {
	root      string
	scrollDir string

	hookMu    sync.Mutex
	hookSaved bool
	hookVer   uint64

	saveMu sync.Mutex
}

func defaultStoreDir() (string, error) {
	if testing.Testing() &&
		os.Getenv("SIGMASHAKE_TEST_DIR") == "" &&
		os.Getenv("SIGMASHAKE_HOME") == "" {
		return "", fmt.Errorf("persist: refusing to resolve default store dir under a test binary with no SIGMASHAKE_TEST_DIR/SIGMASHAKE_HOME override — would touch the real home")
	}
	return filepath.Join(config.Dir(), "terminal"), nil
}

const bootIDPath = "/proc/sys/kernel/random/boot_id"

func readBootIDFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

var readBootID = hostBootID

func newStore(dir string) (*store, error) {
	scrollDir := filepath.Join(dir, "scrollback")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("persist: mkdir %s: %w", dir, err)
	}
	if err := os.MkdirAll(scrollDir, 0o700); err != nil {
		return nil, fmt.Errorf("persist: mkdir %s: %w", scrollDir, err)
	}
	return &store{root: dir, scrollDir: scrollDir}, nil
}

func (s *store) manifestPath() string {
	return filepath.Join(s.root, "workspaces.json")
}

func (s *store) scrollbackPath(sessionID string) string {
	return filepath.Join(s.scrollDir, sessionID+".bin")
}

func (s *store) readManifestFile(path string) (manifestFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return manifestFile{Version: 1}, err
	}
	var mf manifestFile
	if err := json.Unmarshal(data, &mf); err != nil {
		return manifestFile{Version: 1}, err
	}
	return mf, nil
}

func (s *store) loadManifest() (manifestFile, error) {
	mf, err := s.readManifestFile(s.manifestPath())
	if err == nil {
		return mf, nil
	}
	if os.IsNotExist(err) {
		log.Printf("[terminal/persist] manifest missing — trying backup")
	} else {
		log.Printf("[terminal/persist] primary manifest unreadable/corrupt: %v — trying backup", err)
	}

	bakPath := s.manifestPath() + ".bak"
	bakMf, bakErr := s.readManifestFile(bakPath)
	if bakErr == nil {
		log.Printf("[terminal/persist] restored from backup manifest %s", bakPath)
		return bakMf, nil
	}
	if os.IsNotExist(err) && os.IsNotExist(bakErr) {
		return manifestFile{Version: 1}, nil
	}
	return manifestFile{Version: 1}, err
}

func (s *store) saveManifest(mf manifestFile) error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	data, err := json.Marshal(mf)
	if err != nil {
		return fmt.Errorf("persist: marshal manifest: %w", err)
	}
	tmp := s.manifestPath() + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("persist: write manifest tmp: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("persist: write manifest tmp: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("persist: fsync manifest tmp: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("persist: close manifest tmp: %w", err)
	}

	bak := s.manifestPath() + ".bak"
	_ = os.Remove(bak)
	if err := os.Link(s.manifestPath(), bak); err != nil && !os.IsNotExist(err) {
		log.Printf("[terminal/persist] saveManifest: could not snapshot previous manifest to %s (best-effort, ignored): %v", bak, err)
	}

	if err := os.Rename(tmp, s.manifestPath()); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("persist: rename manifest: %w", err)
	}
	syncManifestDir(s.root)
	return nil
}

func syncManifestDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		log.Printf("[terminal/persist] dir fsync %s (best-effort, ignored): %v", dir, err)
	}
}

var fileWrite = (*os.File).Write
var fileSync = (*os.File).Sync
var fileClose = (*os.File).Close

func (s *store) saveScrollback(sessionID string, data []byte) error {
	p := s.scrollbackPath(sessionID)
	tmp := p + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("persist: write scrollback tmp %s: %w", sessionID, err)
	}
	if _, err := fileWrite(f, data); err != nil {
		_ = fileClose(f)
		_ = os.Remove(tmp)
		return fmt.Errorf("persist: write scrollback tmp %s: %w", sessionID, err)
	}
	if err := fileSync(f); err != nil {
		_ = fileClose(f)
		_ = os.Remove(tmp)
		return fmt.Errorf("persist: fsync scrollback tmp %s: %w", sessionID, err)
	}
	if err := fileClose(f); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("persist: close scrollback tmp %s: %w", sessionID, err)
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("persist: rename scrollback %s: %w", sessionID, err)
	}
	syncManifestDir(s.scrollDir)
	return nil
}

var readScrollbackBlob = os.ReadFile

func (s *store) loadScrollback(sessionID string) ([]byte, error) {
	data, err := readScrollbackBlob(s.scrollbackPath(sessionID))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("persist: read scrollback %s: %w", sessionID, err)
	}
	return data, nil
}

func (s *store) hasScrollback(sessionID string) bool {
	_, err := os.Stat(s.scrollbackPath(sessionID))
	return err == nil
}

func (s *store) removeScrollback(sessionID string) {
	_ = os.Remove(s.scrollbackPath(sessionID))
	_ = os.Remove(s.ringMetaPath(sessionID))
}

type ringMeta struct {
	Epoch string `json:"epoch"`
	End   uint64 `json:"end"`
	Len   int    `json:"len"`
	CRC   uint32 `json:"crc"`
}

func (s *store) ringMetaPath(sessionID string) string {
	return filepath.Join(s.scrollDir, sessionID+".ring")
}

func (s *store) saveRingMeta(sessionID, epoch string, end uint64, data []byte) {
	raw, err := json.Marshal(ringMeta{Epoch: epoch, End: end, Len: len(data), CRC: crc32.ChecksumIEEE(data)})
	if err != nil {
		return
	}
	p := s.ringMetaPath(sessionID)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		log.Printf("[terminal/persist] write ring identity %s: %v", sessionID, err)
		return
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		log.Printf("[terminal/persist] rename ring identity %s: %v", sessionID, err)
	}
}

func (s *store) loadRingMeta(sessionID string, data []byte) (epoch string, end uint64, ok bool) {
	raw, err := os.ReadFile(s.ringMetaPath(sessionID))
	if err != nil {
		return "", 0, false
	}
	var m ringMeta
	if json.Unmarshal(raw, &m) != nil || m.Epoch == "" ||
		m.Len != len(data) || m.End < uint64(len(data)) || m.CRC != crc32.ChecksumIEEE(data) {
		return "", 0, false
	}
	return m.Epoch, m.End, true
}

func (s *store) quarantineManifest() {
	bad := s.manifestPath() + ".bad"
	_ = os.Rename(s.manifestPath(), bad)
	log.Printf("[terminal/persist] quarantined corrupt manifest → %s", bad)
}

type workspace struct {
	id         string
	name       string
	layout     json.RawMessage
	rev        uint64
	sessionIDs []string
	updated    time.Time
	sourceHash string
	leaves     map[string]bool
	used       time.Time
	dir        string
	owned      map[string]bool
}

func (w *workspace) leafIDs() map[string]bool {
	if w.leaves != nil {
		return w.leaves
	}
	return layoutLeaves(w.layout)
}

func NewHubWithStore(dir string) *Hub {
	BootMark("hub-start")
	if dir == "" {
		d, err := defaultStoreDir()
		if err != nil {
			log.Printf("[terminal/persist] cannot resolve store dir: %v — starting empty", err)
			return finishHub(NewHub())
		}
		dir = d
	}

	st, err := newStore(dir)
	if err != nil {
		log.Printf("[terminal/persist] cannot create store at %s: %v — starting empty", dir, err)
		return finishHub(NewHub())
	}

	mf, loadErr := st.loadManifest()
	BootMark("hub-manifest")
	if loadErr != nil {
		log.Printf("[terminal/persist] corrupt manifest: %v — quarantining and starting empty", loadErr)
		st.quarantineManifest()
		h := newHubWithStore(st)
		h.startSnapshotLoop()
		return finishHub(h)
	}

	h := newHubWithStore(st)
	h.loadManifestSettings(mf)

	h.deletedWS = loadDeletedWorkspaces(mf.DeletedWorkspaces, time.Now())

	BootMark("hub-prefetch")
	for _, wr := range mf.Workspaces {
		h.loadManifestWorkspace(wr, st)
	}

	h.restoreActivePointer(mf.ActiveWorkspaceID)

	if n := h.PruneStaleDefaultWorkspaces(24 * time.Hour); n > 0 {
		log.Printf("[terminal/persist] pruned %d stale empty default workspace(s)", n)
	}

	if restored := len(h.Workspaces()); restored > 0 {
		log.Printf("[terminal/persist] restored %d workspace(s) from %s", restored, dir)
	}

	h.startSnapshotLoop()
	BootMark("hub-restore")
	return finishHub(h)
}

func (h *Hub) loadManifestSettings(mf manifestFile) {
	h.priorBootID = mf.BootID
	if mf.ProjectLayouts != nil {
		h.projectLayouts = mf.ProjectLayouts
	}
	if mf.AutoRestoreAgents != nil {
		v := *mf.AutoRestoreAgents
		h.autoRestoreAgents = &v
	}
}

func (h *Hub) loadManifestWorkspace(wr workspaceRecord, st *store) {
	ws := &workspace{
		id:         wr.ID,
		name:       wr.Name,
		layout:     wr.Layout,
		rev:        wr.Rev,
		leaves:     layoutLeaves(wr.Layout),
		updated:    wr.Updated,
		sourceHash: wr.SourceHash,
		dir:        wr.Dir,
	}
	if len(wr.OwnedSessions) > 0 {
		ws.owned = make(map[string]bool, len(wr.OwnedSessions))
		for _, sid := range wr.OwnedSessions {
			ws.owned[sid] = true
		}
	}

	for _, sr := range wr.Sessions {
		s := h.loadManifestSession(sr, st)
		s.homeWS = wr.ID

		h.mu.Lock()
		h.sessions[sr.ID] = s
		h.mu.Unlock()

		ws.sessionIDs = append(ws.sessionIDs, sr.ID)
	}

	h.wsMu.Lock()
	h.workspaces[wr.ID] = ws
	h.wsOrder = append(h.wsOrder, wr.ID)
	delete(h.deletedWS, wr.ID)
	h.wsMu.Unlock()
}

func (h *Hub) loadManifestSession(sr sessionRecord, st *store) *Session {
	cwd := startCwd(sr.Cwd)
	if cwd != sr.Cwd && sr.Cwd != "" {
		log.Printf("[terminal/persist] session %s cwd %q not usable — using %q", sr.ID, sr.Cwd, cwd)
	}

	s := newDormantSession(sr.ID, sr.Title, sr.Cols, sr.Rows, cwd, sr.Created, sr.RestoreCommand)
	s.Agent = sr.Agent
	s.AgentSessionID = sr.AgentSessionID
	s.ShellPref = sr.ShellPref
	s.ClaudeAccount = sr.ClaudeAccount
	s.Ungoverned = sr.Ungoverned
	s.loadClaudeLaunchRecord(sr)
	s.loadClaudeModeOverride(sr)
	s.loadClaudeModel(sr)
	s.loadClaudeUltracode(sr)
	s.loadAPIUsage(sr)
	s.loadInferenceCred(sr)
	s.loadClaudeSkipPermissionsEnv(sr)
	s.loadPrompt(sr)
	s.loadCloseOnDone(sr)
	s.loadClaudeAutoRestart(sr)
	s.loadOperatorText(sr)
	s.loadCreateEnv(sr)
	s.OS = runtime.GOOS
	s.Host = hostname()
	s.hub = h
	s.scrollLazy = st
	return s
}

func (h *Hub) restoreActivePointer(id string) {
	if id == "" {
		return
	}
	h.wsMu.Lock()
	line := h.setActivePointerLocked(id, "load", WorkspaceWrite{})
	h.wsMu.Unlock()
	if line != "" {
		log.Print(line)
	}
}

func finishHub(h *Hub) *Hub {
	h.restoreClaudeHookState()
	BootMark("hub-hookstate")
	if err := h.AdoptFromEnv(); err != nil {
		log.Printf("[terminal/inherit] AdoptFromEnv: %v", err)
	}
	BootMark("hub-adopt")
	paneAdoptStart(h)
	if !testing.Testing() {
		h.maybeAutoRestore()
		h.startLaunchSweepLoop(launchSweepInterval)
	}
	BootMark("hub-autorestore")
	h.syncDockOrder()
	BootMark("hub-dock")
	return h
}

var BootMark = func(string) {}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return os.TempDir()
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}

func newHubWithStore(st *store) *Hub {
	h := &Hub{
		sessions:       make(map[string]*Session),
		workspaces:     make(map[string]*workspace),
		projectLayouts: make(map[string]projectLayoutRecord),
		st:             st,
		bootID:         readBootID(),
		bootedAt:       claudeHookNow(),
	}
	return h
}

const snapshotInterval = 5 * time.Second

func (h *Hub) startSnapshotLoop() {
	if h.st == nil {
		return
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	every := h.snapshotEvery
	if every <= 0 {
		every = snapshotInterval
	}
	h.snapLoopMu.Lock()
	h.stopSnapshot = stop
	h.snapshotDone = done
	h.snapLoopMu.Unlock()
	go func() {
		defer close(done)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				if !h.snapshotTickAllowed(stop) {
					return
				}
				if h.onTick != nil {
					h.onTick()
				}
				h.snapshotTick()
			case <-stop:
				return
			}
		}
	}()
}

func (h *Hub) snapshotTickAllowed(stop <-chan struct{}) bool {
	select {
	case <-stop:
		return false
	default:
	}
	return !h.storeRemovedInTest()
}

func (h *Hub) storeRemovedInTest() bool {
	if !testing.Testing() || h.st == nil {
		return false
	}
	_, err := os.Stat(h.st.root)
	return os.IsNotExist(err)
}

func (h *Hub) snapshotTick() {
	h.runAgentDiscovery()
	h.adoptClaudeSessions()
	h.autoRestartClaudeExited()
	h.recheckClaudeLimitsAfterStart()
	h.retryLatchedClaudeFailovers()
	h.watchdogTick()
	h.closeOnDoneTick()
	h.tickHooks.run()
	h.autoHibernateTick()
	h.persistDirty()
	h.syncDockOrder()
}

func (h *Hub) StopSnapshotLoop() {
	h.snapLoopMu.Lock()
	stop := h.stopSnapshot
	h.stopSnapshot = nil
	h.snapLoopMu.Unlock()
	if stop != nil {
		close(stop)
	}
}

func (h *Hub) StopSnapshotLoopAndWait(wait time.Duration) bool {
	h.StopSnapshotLoop()
	h.snapLoopMu.Lock()
	done := h.snapshotDone
	h.snapLoopMu.Unlock()
	if done == nil {
		return true
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

func (h *Hub) SnapshotLoopRunning() bool {
	h.snapLoopMu.Lock()
	done := h.snapshotDone
	h.snapLoopMu.Unlock()
	if done == nil {
		return false
	}
	select {
	case <-done:
		return false
	default:
		return true
	}
}

func (h *Hub) persistDirty() {
	h.mu.RLock()
	sessions := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.RUnlock()

	if h.st == nil {
		return
	}
	wrote := false
	for _, s := range sessions {
		if s.previewOf != "" {
			continue
		}
		if h.persistDirtySession(s) {
			wrote = true
		}
	}
	h.persistClaudeHookState(false)
	if wrote {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] persistDirty writeManifest: %v", err)
		}
	}
}

func (h *Hub) persistDirtySession(s *Session) (wrote bool) {
	s.snapshotMu.Lock()
	dirty := s.dirty
	s.snapshotMu.Unlock()

	if !dirty || s.isKilled() {
		return false
	}

	var buf []byte
	ownsBuf := h.persistBufMu.TryLock()
	if ownsBuf {
		defer h.persistBufMu.Unlock()
		buf = h.persistBuf
	}
	snap, end, epoch := s.scrollStateInto(buf)
	if ownsBuf {
		h.persistBuf = snap[:0]
	}

	if s.saveBlocked() {
		s.snapshotMu.Lock()
		s.dirty = false
		s.snapshotMu.Unlock()
		return true
	}

	if err := h.st.saveScrollback(s.ID, snap); err != nil {
		log.Printf("[terminal/persist] saveScrollback %s: %v", s.ID, err)
		return false
	}
	h.st.saveRingMeta(s.ID, epoch, end, snap)
	if s.isKilled() {
		h.st.removeScrollback(s.ID)
		return false
	}
	s.armRingMeta(end)
	s.markSaved(end)
	s.snapshotMu.Lock()
	s.dirty = false
	s.snapshotMu.Unlock()
	return true
}

var captureRestoreCommandFn = captureRestoreCommand

func (s *Session) captureLiveRestoreCommand() {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	s.mu.Lock()
	hasPTY := s.pty != nil
	s.mu.Unlock()
	if !s.dormant && hasPTY {
		s.restoreCommand = captureRestoreCommandFn(s)
	}
}

func (h *Hub) PersistAll() {
	if h.st == nil {
		return
	}

	h.adoptHalt.Store(true)
	h.persistClaudeHookState(true)

	h.mu.RLock()
	sessions := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.RUnlock()

	for _, s := range sessions {
		if s.previewOf != "" {
			continue
		}
		h.persistAllSession(s)
		if s.isKilled() {
			h.st.removeScrollback(s.ID)
		}
	}

	if err := h.writeManifest(); err != nil {
		log.Printf("[terminal/persist] PersistAll writeManifest: %v", err)
	}
}

func (h *Hub) persistAllSession(s *Session) {
	if s.scrollUnloaded() {
		s.captureLiveRestoreCommand()
		return
	}
	snap, end, epoch := s.scrollState()

	if len(snap) == 0 {
		return
	}
	s.captureLiveRestoreCommand()
	if s.saveBlocked() {
		return
	}

	if end == s.savedEndOffset() && h.st.hasScrollback(s.ID) {
		h.st.saveRingMeta(s.ID, epoch, end, snap)
		s.armRingMeta(end)
		return
	}
	if err := h.st.saveScrollback(s.ID, snap); err != nil {
		log.Printf("[terminal/persist] PersistAll saveScrollback %s: %v", s.ID, err)
	} else {
		h.st.saveRingMeta(s.ID, epoch, end, snap)
		s.armRingMeta(end)
		s.markSaved(end)
	}
}

func sortIDsByCreated(ids []string, created map[string]time.Time) {
	sort.Slice(ids, func(i, j int) bool {
		a, b := created[ids[i]], created[ids[j]]
		if !a.Equal(b) {
			return a.Before(b)
		}
		return ids[i] < ids[j]
	})
}

func (h *Hub) foldUnlistedSessionsIntoActiveWorkspace() {
	h.mu.RLock()
	defer h.mu.RUnlock()
	ids := make([]string, 0, len(h.sessions))
	created := make(map[string]time.Time, len(h.sessions))
	createdFor := make(map[string]string, len(h.sessions))
	for id, s := range h.sessions {
		if s.previewOf != "" {
			continue
		}
		ids = append(ids, id)
		created[id] = s.Created
		createdFor[id] = s.foldHome()
	}
	if len(ids) == 0 {
		return
	}

	h.wsMu.Lock()
	defer h.wsMu.Unlock()

	unlisted := h.unlistedIDsLocked(ids)
	if len(unlisted) == 0 {
		return
	}
	sortIDsByCreated(unlisted, created)
	h.appendFoldedLocked(unlisted, createdFor)
}

func (h *Hub) unlistedIDsLocked(ids []string) []string {
	listed := make(map[string]bool, len(ids))
	for _, ws := range h.workspaces {
		for _, sid := range ws.sessionIDs {
			listed[sid] = true
		}
	}
	unlisted := make([]string, 0)
	for _, id := range ids {
		if !listed[id] {
			unlisted = append(unlisted, id)
		}
	}
	return unlisted
}

func (h *Hub) appendFoldedLocked(unlisted []string, createdFor map[string]string) {
	for _, sid := range unlisted {
		target := h.foldTargetLocked(createdFor[sid])
		target.sessionIDs = append(target.sessionIDs, sid)
	}
}

func (s *Session) foldHome() string {
	if s.capWS != "" {
		return s.capWS
	}
	return s.homeWS
}

func (h *Hub) foldTargetLocked(home string) *workspace {
	if ws := h.workspaces[home]; ws != nil {
		return ws
	}
	if ws := h.workspaces[h.activeWorkspaceID]; ws != nil {
		return ws
	}
	id := newSessionID()
	ws := &workspace{
		id:      id,
		name:    "default",
		updated: time.Now(),
	}
	h.workspaces[id] = ws
	h.wsOrder = append(h.wsOrder, id)
	if line := h.setActivePointerLocked(id, "adopt", WorkspaceWrite{}); line != "" {
		log.Print(line)
	}
	return ws
}

func (h *Hub) manifestHeader(activeWS string, projectLayouts map[string]projectLayoutRecord, deleted []deletedWorkspaceRecord) (manifestFile, error) {
	mf := manifestFile{
		Version:           1,
		ActiveWorkspaceID: activeWS,
		BootID:            h.bootID,
	}
	if len(projectLayouts) > 0 {
		mf.ProjectLayouts = projectLayouts
	}
	if len(deleted) > 0 {
		raw, err := json.Marshal(deleted)
		if err != nil {
			return mf, fmt.Errorf("persist: marshal deleted workspaces: %w", err)
		}
		mf.DeletedWorkspaces = raw
	}
	h.arMu.RLock()
	autoRestore := h.autoRestoreAgents
	h.arMu.RUnlock()
	if autoRestore != nil {
		v := *autoRestore
		mf.AutoRestoreAgents = &v
	}
	return mf, nil
}

func (h *Hub) writeManifest() error {
	if h.st == nil {
		return nil
	}
	h.foldUnlistedSessionsIntoActiveWorkspace()

	h.wsMu.RLock()
	order := make([]string, len(h.wsOrder))
	copy(order, h.wsOrder)
	workspacesCopy := make(map[string]workspace, len(h.workspaces))
	for k, v := range h.workspaces {
		workspacesCopy[k] = *v
	}
	activeWS := h.activeWorkspaceID
	deleted := boundDeleted(h.deletedWS, time.Now())
	h.wsMu.RUnlock()

	h.mu.RLock()
	sessionsCopy := make(map[string]*Session, len(h.sessions))
	for k, v := range h.sessions {
		sessionsCopy[k] = v
	}
	h.mu.RUnlock()

	h.plMu.RLock()
	projectLayouts := make(map[string]projectLayoutRecord, len(h.projectLayouts))
	for k, v := range h.projectLayouts {
		projectLayouts[k] = v
	}
	h.plMu.RUnlock()

	mf, err := h.manifestHeader(activeWS, projectLayouts, deleted)
	if err != nil {
		return err
	}

	for _, wsID := range order {
		ws, ok := workspacesCopy[wsID]
		if !ok {
			continue
		}
		mf.Workspaces = append(mf.Workspaces, workspaceManifestRecord(ws, sessionsCopy))
	}

	err = h.st.saveManifest(mf)
	h.syncDockOrder()
	return err
}

func liveOwnedSessionIDs(owned map[string]bool, sessions map[string]*Session) []string {
	var ids []string
	for sid := range owned {
		if s, live := sessions[sid]; live && s.previewOf == "" {
			ids = append(ids, sid)
		}
	}
	sort.Strings(ids)
	return ids
}

func workspaceManifestRecord(ws workspace, sessions map[string]*Session) workspaceRecord {
	wr := workspaceRecord{
		ID:            ws.id,
		Name:          ws.name,
		Layout:        ws.layout,
		Rev:           ws.rev,
		Updated:       ws.updated,
		SourceHash:    ws.sourceHash,
		Dir:           ws.dir,
		OwnedSessions: liveOwnedSessionIDs(ws.owned, sessions),
	}
	for _, sid := range ws.sessionIDs {
		if s, ok := sessions[sid]; ok && s.previewOf == "" {
			wr.Sessions = append(wr.Sessions, s.manifestRecord())
		}
	}
	return wr
}

func (s *Session) manifestRecord() sessionRecord {
	cwd := s.capturedCwd()
	cols, rows := s.Size()
	s.snapshotMu.Lock()
	rc := s.restoreCommand
	agentSessionID := s.AgentSessionID
	ungoverned := s.Ungoverned
	claudeAccount := s.ClaudeAccount
	agent := s.Agent
	agentArgs := append([]string(nil), s.agentArgs...)
	agentConfigDir, agentBusy, agentOrigin := s.agentConfigDir, s.agentBusy, s.agentOrigin
	agentContinued, agentBootID := s.agentContinued, s.agentBootID
	agentModel, agentUltracode := s.agentModel, s.agentUltracode
	apiUsage, apiFallback, apiKeyAccepted, apiKeyPid := s.apiUsage, s.apiFB.active, s.apiKeyAccepted, s.apiKeyPid
	infCred, infLabel := s.inferenceCredRecordLocked()
	agentSkipPermsEnv := s.agentSkipPermsEnv
	prompt := s.prompt
	closeOnDone := s.closeOnDone
	createEnv := copyCreateEnv(s.createEnv)
	modeOverride := s.claudeFO.modeOverride
	autoRestart := s.autoRestartRecordLocked(claudeFailoverNow())
	operatorText := s.operatorTextRecordKeptLocked()
	launch := s.launchRecordLocked()
	s.snapshotMu.Unlock()

	return sessionRecord{
		ID:             s.ID,
		Title:          s.TitleSnapshot(),
		Cols:           cols,
		Rows:           rows,
		Cwd:            cwd,
		Created:        s.Created,
		RestoreCommand: rc,
		Agent:          agent,
		ShellPref:      s.ShellPref,
		AgentSessionID: agentSessionID,
		ClaudeAccount:  claudeAccount,
		OS:             s.OS,
		Host:           s.Host,
		Ungoverned:     ungoverned,
		AgentArgs:      agentArgs,
		AgentConfigDir: agentConfigDir,
		AgentBusy:      agentBusy,
		AgentOrigin:    agentOrigin,
		AgentContinued: agentContinued,
		AgentBootID:    agentBootID,
		AgentModel:     agentModel,
		AgentUltracode: agentUltracode,
		APIUsage:       apiUsage,
		APIFallback:    apiFallback,
		APIKeyAccepted: apiKeyAccepted,
		APIKeyPid:      apiKeyPid,
		InferenceCred:  infCred,
		InferenceLabel: infLabel,
		Prompt:         prompt,
		LaunchPrompt:   launch.prompt,
		LaunchMode:     launch.mode,
		LaunchSID:      launch.sid,
		LaunchReplayed: launch.replayed,
		CloseOnDone:    closeOnDone,
		Env:            createEnv,

		AgentSkipPermissionsEnv: agentSkipPermsEnv,
		ClaudeAutoRestart:       autoRestart,
		OperatorText:            operatorText,
		ClaudeModeOverride:      modeOverride.mode,
		ClaudeModeSid:           modeOverride.sid,
		ClaudeModeSeen:          modeOverride.seen,
	}
}

func (h *Hub) ProjectLayoutRecord(root string) (appliedHash, workspaceID string, ok bool) {
	h.plMu.RLock()
	defer h.plMu.RUnlock()
	rec, exists := h.projectLayouts[root]
	if !exists {
		return "", "", false
	}
	return rec.AppliedHash, rec.WorkspaceID, true
}

func (h *Hub) SetProjectLayoutRecord(root, appliedHash, workspaceID string) {
	h.plMu.Lock()
	if h.projectLayouts == nil {
		h.projectLayouts = make(map[string]projectLayoutRecord)
	}
	h.projectLayouts[root] = projectLayoutRecord{AppliedHash: appliedHash, WorkspaceID: workspaceID}
	h.plMu.Unlock()

	if h.st != nil {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] SetProjectLayoutRecord writeManifest: %v", err)
		}
	}
}

func (h *Hub) Workspaces() []WorkspaceMeta {
	h.wsMu.RLock()
	order := make([]string, len(h.wsOrder))
	copy(order, h.wsOrder)
	wsCopy := make(map[string]workspace, len(h.workspaces))
	for k, v := range h.workspaces {
		wsCopy[k] = *v
	}
	h.wsMu.RUnlock()

	h.mu.RLock()
	sessCopy := make(map[string]*Session, len(h.sessions))
	for k, v := range h.sessions {
		sessCopy[k] = v
	}
	h.mu.RUnlock()

	out := make([]WorkspaceMeta, 0, len(order))
	for _, id := range order {
		ws, ok := wsCopy[id]
		if !ok {
			continue
		}
		count := 0
		for _, sid := range ws.sessionIDs {
			if _, ok := sessCopy[sid]; ok {
				count++
			}
		}
		windows := 0
		for sid := range ws.leafIDs() {
			if _, ok := sessCopy[sid]; ok {
				windows++
			}
		}
		out = append(out, WorkspaceMeta{
			ID:           ws.id,
			Name:         ws.name,
			SessionCount: count,
			WindowCount:  windows,
			Updated:      ws.updated,
			Dir:          ws.dir,
		})
	}
	return out
}

func (h *Hub) Workspace(id string) (Workspace, bool) {
	return h.workspaceDetail(id, false)
}

func (h *Hub) SetWorkspaceUpdatedForTest(id string, at time.Time) bool {
	h.wsMu.Lock()
	defer h.wsMu.Unlock()
	ws, ok := h.workspaces[id]
	if ok {
		ws.updated = at
	}
	return ok
}

func (h *Hub) WorkspaceForClient(id string) (Workspace, bool) {
	return h.workspaceDetail(id, true)
}

func (h *Hub) workspaceDetail(id string, stamp bool) (Workspace, bool) {
	h.wsMu.Lock()
	wsp, ok := h.workspaces[id]
	var ws workspace
	if ok {
		if stamp {
			wsp.used = time.Now()
		}
		ws = *wsp
	}
	h.wsMu.Unlock()
	if !ok {
		return Workspace{}, false
	}

	h.mu.RLock()
	sessCopy := make(map[string]*Session, len(h.sessions))
	for k, v := range h.sessions {
		sessCopy[k] = v
	}
	h.mu.RUnlock()

	w := Workspace{
		ID:     ws.id,
		Name:   ws.name,
		Dir:    ws.dir,
		Rev:    ws.rev,
		Layout: ws.layout,
	}
	for _, sid := range ws.sessionIDs {
		s, ok := sessCopy[sid]
		if !ok {
			continue
		}
		cwd := s.capturedCwd()
		cols, rows := s.Size()
		s.snapshotMu.Lock()
		rc := s.restoreCommand
		dormant := s.dormant
		agentSessionID := s.AgentSessionID
		claudeAccount := s.ClaudeAccount
		agent := s.Agent
		agentModel, agentUltracode := s.agentModel, s.agentUltracode
		apiUsage := s.apiUsage
		createEnv := s.createEnv
		s.snapshotMu.Unlock()

		w.Sessions = append(w.Sessions, SessionMeta{
			ID:               s.ID,
			Title:            s.TitleSnapshot(),
			Cols:             cols,
			Rows:             rows,
			Cwd:              cwd,
			Created:          s.Created,
			RestoreCommand:   rc,
			Dormant:          dormant,
			Agent:            agent,
			ShellPref:        s.ShellPref,
			AgentSessionID:   agentSessionID,
			ClaudeAccount:    claudeAccount,
			AgentModel:       agentModel,
			AgentUltracode:   agentUltracode,
			APIUsage:         apiUsage,
			OwnerWorkspaceID: h.sessionStamp(s.ID),
			Env:              copyCreateEnv(createEnv),
		})
	}
	return w, true
}

type WorkspaceWrite struct {
	Activate      bool
	RejectDeleted bool
	BaseRev       *uint64
	Client        string
	Remote        string
}

var ErrWorkspaceDeleted = errors.New("persist: workspace deleted")

var ErrWorkspaceRevConflict = errors.New("persist: workspace rev conflict")

func (h *Hub) WorkspaceDeleted(id string) bool {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	return h.workspaceDeletedLocked(id)
}

func (h *Hub) workspaceDeletedLocked(id string) bool {
	_, dead := h.deletedWS[id]
	_, live := h.workspaces[id]
	return dead && !live
}

func (h *Hub) bindCapWorkspace(id string) (string, error) {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	if h.workspaceDeletedLocked(id) {
		return "", ErrWorkspaceDeleted
	}
	return h.resolveCapWorkspaceLocked(id), nil
}

func (h *Hub) addWorkspaceLocked(id string, w WorkspaceWrite) (*workspace, error) {
	if _, dead := h.deletedWS[id]; dead {
		if w.RejectDeleted {
			return nil, ErrWorkspaceDeleted
		}
		delete(h.deletedWS, id)
	}
	ws := &workspace{id: id}
	h.workspaces[id] = ws
	h.wsOrder = append(h.wsOrder, id)
	return ws, nil
}

func layoutWindowCount(layout json.RawMessage) (int, bool) {
	if len(layout) == 0 {
		return 0, false
	}
	var v struct {
		Windows []json.RawMessage `json:"windows"`
	}
	if err := json.Unmarshal(layout, &v); err != nil || v.Windows == nil {
		return 0, false
	}
	return len(v.Windows), true
}

func logDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func (h *Hub) setActivePointerLocked(newID, source string, w WorkspaceWrite) string {
	old := h.activeWorkspaceID
	if old == newID {
		return ""
	}
	h.activeWorkspaceID = newID
	windows := "-"
	if ws := h.workspaces[newID]; ws != nil {
		if n, ok := layoutWindowCount(ws.layout); ok {
			windows = strconv.Itoa(n)
		}
	}
	return fmt.Sprintf("[terminal/workspace] active pointer %s -> %s source=%s windows=%s client=%s remote=%s",
		logDash(old), logDash(newID), source, windows, logDash(w.Client), logDash(w.Remote))
}

func (h *Hub) shouldMovePointerLocked(w WorkspaceWrite) bool {
	return w.Activate || h.activeWorkspaceID == "" || h.workspaces[h.activeWorkspaceID] == nil
}

func layoutShrinkLine(id string, old, layout json.RawMessage, w WorkspaceWrite) string {
	oldN, ok := layoutWindowCount(old)
	if !ok {
		return ""
	}
	newN, _ := layoutWindowCount(layout)
	if newN >= oldN {
		return ""
	}
	return fmt.Sprintf("[terminal/workspace] layout shrink ws=%s windows %d -> %d source=save client=%s remote=%s",
		id, oldN, newN, logDash(w.Client), logDash(w.Remote))
}

func (h *Hub) SaveWorkspace(id, name string, layout json.RawMessage, sessionIDs []string) error {
	return h.SaveWorkspaceFrom(id, name, layout, sessionIDs, WorkspaceWrite{})
}

func (h *Hub) SaveWorkspaceFrom(id, name string, layout json.RawMessage, sessionIDs []string, w WorkspaceWrite) error {
	_, err := h.SaveWorkspaceRev(id, name, layout, sessionIDs, w)
	return err
}

func (h *Hub) SaveWorkspaceRev(id, name string, layout json.RawMessage, sessionIDs []string, w WorkspaceWrite) (uint64, error) {
	if id == "" {
		return 0, fmt.Errorf("persist: SaveWorkspace: empty id")
	}

	leaves := layoutLeaves(layout)
	h.mu.RLock()
	h.wsMu.Lock()
	res, err := h.applyWorkspaceSaveLocked(id, name, layout, leaves, sessionIDs, w)
	h.wsMu.Unlock()
	h.mu.RUnlock()
	if err != nil {
		return 0, err
	}
	if res.wrote {
		h.finishWorkspaceSave(id, res)
	}
	return res.rev, nil
}

type workspaceSaveResult struct {
	rev           uint64
	shrink        string
	pointer       string
	leavesChanged bool
	wrote         bool
}

func (h *Hub) applyWorkspaceSaveLocked(id, name string, layout json.RawMessage, leaves map[string]bool, sessionIDs []string, w WorkspaceWrite) (workspaceSaveResult, error) {
	ws, exists, shrink, err := h.workspaceForSaveLocked(id, layout, w)
	if err != nil {
		return workspaceSaveResult{}, err
	}
	held := h.heldIDsLocked(sessionIDs)
	leavesChanged := !maps.Equal(ws.leafIDs(), leaves)
	layoutChanged := !exists || leavesChanged || !bytes.Equal(ws.layout, layout)
	if !layoutChanged && ws.name == name && slices.Equal(ws.sessionIDs, held) && !h.shouldMovePointerLocked(w) {
		return workspaceSaveResult{rev: ws.rev}, nil
	}
	ws.name = name
	ws.layout = layout
	if layoutChanged {
		ws.rev++
	}
	ws.leaves = leaves
	ws.sessionIDs = held
	ws.updated = time.Now()
	res := workspaceSaveResult{rev: ws.rev, shrink: shrink, leavesChanged: leavesChanged, wrote: true}
	if h.shouldMovePointerLocked(w) {
		res.pointer = h.setActivePointerLocked(id, "save", w)
	}
	return res, nil
}

func (h *Hub) workspaceForSaveLocked(id string, layout json.RawMessage, w WorkspaceWrite) (ws *workspace, exists bool, shrink string, err error) {
	ws, exists = h.workspaces[id]
	if !exists {
		ws, err = h.addWorkspaceLocked(id, w)
		return ws, false, "", err
	}
	if w.BaseRev != nil && *w.BaseRev != ws.rev {
		return nil, true, "", ErrWorkspaceRevConflict
	}
	return ws, true, layoutShrinkLine(id, ws.layout, layout, w), nil
}

func (h *Hub) finishWorkspaceSave(id string, res workspaceSaveResult) {
	if res.shrink != "" {
		log.Print(res.shrink)
	}
	if res.pointer != "" {
		log.Print(res.pointer)
	}

	if h.st != nil {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] SaveWorkspace writeManifest %s: %v", id, err)
		}
	}
	if res.leavesChanged {
		h.bumpSessionsRev()
	}
}

func (h *Hub) heldIDsLocked(ids []string) []string {
	var held []string
	for _, sid := range ids {
		if s, ok := h.sessions[sid]; ok && s.previewOf == "" {
			held = append(held, sid)
		}
	}
	return held
}

var emptyLayout = json.RawMessage(`{"v":1,"activeWindowId":"","windows":[]}`)

func (h *Hub) NewWorkspace(name string) string {
	return h.NewWorkspaceFrom(name, "", WorkspaceWrite{})
}

func (h *Hub) NewWorkspaceFrom(name, dir string, w WorkspaceWrite) string {
	id := newSessionID()
	h.wsMu.Lock()
	delete(h.deletedWS, id)
	h.workspaces[id] = &workspace{
		id:      id,
		name:    name,
		layout:  emptyLayout,
		updated: time.Now(),
		dir:     dir,
	}
	h.wsOrder = append(h.wsOrder, id)
	var pointer string
	if h.shouldMovePointerLocked(w) {
		pointer = h.setActivePointerLocked(id, "create", w)
	}
	h.wsMu.Unlock()
	if pointer != "" {
		log.Print(pointer)
	}
	if h.st != nil {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] NewWorkspace writeManifest %s: %v", id, err)
		}
	}
	return id
}

func (h *Hub) SetWorkspaceDir(id, dir string) error {
	h.wsMu.Lock()
	ws, ok := h.workspaces[id]
	if !ok {
		h.wsMu.Unlock()
		return ErrWorkspaceNotFound
	}
	ws.dir = dir
	ws.updated = time.Now()
	h.wsMu.Unlock()
	if h.st != nil {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] SetWorkspaceDir writeManifest %s: %v", id, err)
			return err
		}
	}
	return nil
}

func (h *Hub) WorkspaceDir(id string) string {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	if ws, ok := h.workspaces[id]; ok {
		return ws.dir
	}
	return ""
}

func (h *Hub) StampSessionWorkspace(sessionID, wsID string) bool {
	if sessionID == "" || wsID == "" {
		return false
	}
	h.mu.RLock()
	h.wsMu.Lock()
	ws, ok := h.workspaces[wsID]
	if !ok || h.stampLocked(sessionID) != "" || h.isPreviewLocked(sessionID) {
		h.wsMu.Unlock()
		h.mu.RUnlock()
		return false
	}
	next := make(map[string]bool, len(ws.owned)+1)
	for k := range ws.owned {
		if _, live := h.sessions[k]; live {
			next[k] = true
		}
	}
	next[sessionID] = true
	ws.owned = next
	h.wsMu.Unlock()
	h.mu.RUnlock()
	return true
}

func (h *Hub) stampLocked(sessionID string) string {
	for _, id := range h.wsOrder {
		if ws, ok := h.workspaces[id]; ok && ws.owned[sessionID] {
			return id
		}
	}
	return ""
}

func (h *Hub) sessionStamp(sessionID string) string {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	return h.stampLocked(sessionID)
}

type ownerScope struct{ id, dir string }

func (h *Hub) OwnerWorkspace(m SessionMeta) string {
	h.wsMu.RLock()
	stamp := m.OwnerWorkspaceID
	if stamp == "" {
		stamp = h.stampLocked(m.ID)
	}
	if _, ok := h.workspaces[stamp]; stamp != "" && ok {
		h.wsMu.RUnlock()
		return stamp
	}
	var dirs []ownerScope
	for _, id := range h.wsOrder {
		if ws, ok := h.workspaces[id]; ok && ws.dir != "" {
			dirs = append(dirs, ownerScope{id: id, dir: ws.dir})
		}
	}
	h.wsMu.RUnlock()
	if len(dirs) == 0 {
		return ""
	}
	return ownerByDir(dirs, resolvedPath(m.Cwd))
}

func (h *Hub) OwnerResolver() func(SessionMeta) string {
	h.wsMu.RLock()
	known := make(map[string]bool, len(h.workspaces))
	stamps := make(map[string]string)
	var dirs []ownerScope
	for _, id := range h.wsOrder {
		ws, ok := h.workspaces[id]
		if !ok {
			continue
		}
		known[id] = true
		for sid := range ws.owned {
			if _, dup := stamps[sid]; !dup {
				stamps[sid] = id
			}
		}
		if ws.dir != "" {
			dirs = append(dirs, ownerScope{id: id, dir: ws.dir})
		}
	}
	h.wsMu.RUnlock()
	var cwdCache map[string]string
	return func(m SessionMeta) string {
		stamp := m.OwnerWorkspaceID
		if stamp == "" {
			stamp = stamps[m.ID]
		}
		if stamp != "" && known[stamp] {
			return stamp
		}
		if len(dirs) == 0 || m.Cwd == "" {
			return ""
		}
		if cwdCache == nil {
			cwdCache = make(map[string]string)
		}
		cwd, seen := cwdCache[m.Cwd]
		if !seen {
			cwd = resolvedPath(m.Cwd)
			cwdCache[m.Cwd] = cwd
		}
		return ownerByDir(dirs, cwd)
	}
}

func ownerByDir(dirs []ownerScope, cwd string) string {
	if cwd == "" {
		return ""
	}
	best, bestLen := "", -1
	for _, d := range dirs {
		if !pathWithin(d.dir, cwd) {
			continue
		}
		if len(d.dir) > bestLen {
			best, bestLen = d.id, len(d.dir)
		}
	}
	return best
}

func resolvedPath(p string) string {
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return filepath.Clean(p)
}

func pathWithin(dir, p string) bool {
	return within(filepath.Clean(dir), p)
}

func (h *Hub) RenameWorkspace(id, name string) bool {
	if name == "" {
		return false
	}
	h.wsMu.Lock()
	ws, ok := h.workspaces[id]
	if !ok {
		h.wsMu.Unlock()
		return false
	}
	ws.name = name
	ws.updated = time.Now()
	h.wsMu.Unlock()
	if h.st != nil {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] RenameWorkspace writeManifest %s: %v", id, err)
		}
	}
	return true
}

func (h *Hub) ActivateWorkspace(id string, w WorkspaceWrite) bool {
	h.wsMu.Lock()
	wsp, ok := h.workspaces[id]
	if !ok {
		h.wsMu.Unlock()
		return false
	}
	wsp.used = time.Now()
	line := h.setActivePointerLocked(id, "activate", w)
	h.wsMu.Unlock()
	if line == "" {
		return true
	}
	log.Print(line)
	if h.st != nil {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] ActivateWorkspace writeManifest %s: %v", id, err)
		}
	}
	return true
}

func (h *Hub) ActiveWorkspaceID() string {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	return h.activeWorkspaceID
}

func (h *Hub) SetActiveWorkspaceID(id string) {
	h.wsMu.Lock()
	line := h.setActivePointerLocked(id, "activate", WorkspaceWrite{})
	h.wsMu.Unlock()
	if line != "" {
		log.Print(line)
	}
	if h.st != nil {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] SetActiveWorkspaceID writeManifest: %v", err)
		}
	}
}

func (h *Hub) WorkspaceSessionSplit(id string) (present, stale []string, ok bool) {
	h.wsMu.RLock()
	ws, found := h.workspaces[id]
	var ids []string
	if found {
		ids = append(ids, ws.sessionIDs...)
	}
	h.wsMu.RUnlock()
	if !found {
		return nil, nil, false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	seen := make(map[string]bool, len(ids))
	for _, sid := range ids {
		if seen[sid] {
			continue
		}
		seen[sid] = true
		if _, held := h.sessions[sid]; held {
			present = append(present, sid)
		} else {
			stale = append(stale, sid)
		}
	}
	return present, stale, true
}

func layoutLeaves(layout json.RawMessage) map[string]bool {
	out := make(map[string]bool)
	layoutLeafSessionIDs(layout, out)
	return out
}

type WorkspaceClosePlan struct {
	Present, Stale []string
	WindowCount    int
	Kill           []string
	Kept           int
}

func (h *Hub) WorkspaceClosePlan(id string) (plan WorkspaceClosePlan, ok bool) {
	plan.Present, plan.Stale, ok = h.WorkspaceSessionSplit(id)
	if !ok {
		return WorkspaceClosePlan{}, false
	}
	sets, found := h.closePlanSets(id)
	if !found {
		return WorkspaceClosePlan{}, false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	h.fillClosePlanLocked(&plan, sets)
	return plan, true
}

type closePlanSets struct {
	leaves      map[string]bool
	otherLeaf   map[string]bool
	otherListed map[string]bool
}

func (h *Hub) closePlanSets(id string) (sets closePlanSets, found bool) {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	ws, ok := h.workspaces[id]
	if !ok {
		return closePlanSets{}, false
	}
	sets = closePlanSets{
		leaves:      ws.leafIDs(),
		otherLeaf:   make(map[string]bool),
		otherListed: make(map[string]bool),
	}
	for wid, o := range h.workspaces {
		if wid == id {
			continue
		}
		for sid := range o.leafIDs() {
			sets.otherLeaf[sid] = true
		}
		for _, sid := range o.sessionIDs {
			sets.otherListed[sid] = true
		}
	}
	return sets, true
}

func (c closePlanSets) killsListed(sid string, s *Session) bool {
	if c.otherLeaf[sid] {
		return false
	}
	return c.leaves[sid] || (s.isDormant() && !c.otherListed[sid])
}

func (h *Hub) fillClosePlanLocked(plan *WorkspaceClosePlan, sets closePlanSets) {
	seen := make(map[string]bool)
	heldN := 0
	for _, sid := range plan.Present {
		seen[sid] = true
		s := h.sessions[sid]
		if s == nil {
			continue
		}
		heldN++
		if sets.killsListed(sid, s) {
			plan.Kill = append(plan.Kill, sid)
		}
	}
	extra := h.heldUnseenLeavesLocked(sets.leaves, seen)
	for _, sid := range extra {
		if !sets.otherLeaf[sid] {
			plan.Kill = append(plan.Kill, sid)
		}
	}
	plan.WindowCount = h.heldCountLocked(sets.leaves)
	plan.Kept = heldN + len(extra) - len(plan.Kill)
}

func (h *Hub) heldUnseenLeavesLocked(leaves, seen map[string]bool) []string {
	var out []string
	for sid := range leaves {
		if _, held := h.sessions[sid]; held && !seen[sid] {
			out = append(out, sid)
		}
	}
	sort.Strings(out)
	return out
}

func (h *Hub) heldCountLocked(set map[string]bool) int {
	n := 0
	for sid := range set {
		if _, held := h.sessions[sid]; held {
			n++
		}
	}
	return n
}

func layoutLeafSessionIDs(layout json.RawMessage, out map[string]bool) {
	var v any
	if len(layout) == 0 || json.Unmarshal(layout, &v) != nil {
		return
	}
	collectLeafSessionIDs(v, out)
}

func collectLeafSessionIDs(v any, out map[string]bool) {
	switch t := v.(type) {
	case []any:
		for _, e := range t {
			collectLeafSessionIDs(e, out)
		}
	case map[string]any:
		if sid, ok := t["sessionId"].(string); ok && sid != "" {
			out[sid] = true
		}
		for _, e := range t {
			collectLeafSessionIDs(e, out)
		}
	}
}

func (h *Hub) KeepOnWorkspaceClose(id, wsID string) bool {
	h.wsMu.RLock()
	own, listed := false, false
	for wid, ws := range h.workspaces {
		if wid == wsID {
			own = ws.leafIDs()[id]
			continue
		}
		if ws.leafIDs()[id] {
			h.wsMu.RUnlock()
			return true
		}
		for _, sid := range ws.sessionIDs {
			if sid == id {
				listed = true
				break
			}
		}
	}
	h.wsMu.RUnlock()
	if own || !listed {
		return false
	}
	s := h.Get(id)
	return s != nil && s.isDormant()
}

func (h *Hub) SessionShownElsewhere(id, exceptWS string) bool {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	for wid, ws := range h.workspaces {
		if wid != exceptWS && ws.leafIDs()[id] {
			return true
		}
	}
	return false
}

func (h *Hub) DeleteWorkspace(id string) bool {
	return h.deleteWorkspace(id, false)
}

func (h *Hub) DeleteWorkspaceTombstoned(id string) bool {
	return h.deleteWorkspace(id, true)
}

func (h *Hub) removeWorkspaceLocked(id string, tombstone bool) bool {
	if _, ok := h.workspaces[id]; !ok {
		return false
	}
	delete(h.workspaces, id)
	if tombstone {
		if h.deletedWS == nil {
			h.deletedWS = make(map[string]time.Time)
		}
		now := time.Now()
		h.deletedWS[id] = now
		h.pruneDeletedLocked(now)
	}
	out := h.wsOrder[:0]
	for _, wid := range h.wsOrder {
		if wid != id {
			out = append(out, wid)
		}
	}
	h.wsOrder = out
	return true
}

func (h *Hub) deleteWorkspace(id string, tombstone bool) bool {
	if id == "" {
		return false
	}
	h.wsMu.Lock()
	if !h.removeWorkspaceLocked(id, tombstone) {
		h.wsMu.Unlock()
		return false
	}
	var pointer string
	if h.activeWorkspaceID == id {
		pointer = h.setActivePointerLocked("", "delete", WorkspaceWrite{})
	}
	h.wsMu.Unlock()
	if pointer != "" {
		log.Print(pointer)
	}
	if h.st != nil {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] DeleteWorkspace writeManifest %s: %v", id, err)
		}
	}
	return true
}

func (h *Hub) PruneStaleDefaultWorkspaces(maxAge time.Duration) int {
	if maxAge <= 0 {
		maxAge = 24 * time.Hour
	}
	cutoff := time.Now().Add(-maxAge)

	h.wsMu.Lock()
	n := 0
	for _, id := range h.staleDefaultCandidatesLocked(cutoff) {
		if h.removeWorkspaceLocked(id, false) {
			n++
		}
	}
	h.wsMu.Unlock()

	if n > 0 && h.st != nil {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] PruneStaleDefaultWorkspaces writeManifest: %v", err)
		}
	}
	return n
}

func (h *Hub) staleDefaultCandidatesLocked(cutoff time.Time) []string {
	ids := make([]string, 0, len(h.workspaces))
	for id := range h.workspaces {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	chosen := make(map[string]bool)
	candidates := make([]string, 0)
	for _, id := range ids {
		ws := h.workspaces[id]
		if id == h.activeWorkspaceID || ws.name != "default" || ws.updated.After(cutoff) {
			continue
		}
		if ws.used.After(cutoff) || len(ws.leafIDs()) != 0 {
			continue
		}
		if len(ws.sessionIDs) == 0 || h.ghostDefaultLocked(ws, chosen) {
			chosen[id] = true
			candidates = append(candidates, id)
		}
	}
	return candidates
}

func (h *Hub) ghostDefaultLocked(ws *workspace, skip map[string]bool) bool {
	if len(ws.leafIDs()) != 0 {
		return false
	}
	for _, sid := range ws.sessionIDs {
		kept := false
		for oid, o := range h.workspaces {
			if oid == ws.id || skip[oid] {
				continue
			}
			if o.leafIDs()[sid] || sessionListed(o.sessionIDs, sid) {
				kept = true
				break
			}
		}
		if !kept {
			return false
		}
	}
	return true
}

func sessionListed(ids []string, sid string) bool {
	for _, id := range ids {
		if id == sid {
			return true
		}
	}
	return false
}

func (h *Hub) ShownSessionIDs() map[string]bool {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	out := make(map[string]bool)
	for _, ws := range h.workspaces {
		for sid := range ws.leafIDs() {
			out[sid] = true
		}
	}
	return out
}

func (h *Hub) WorkspaceIDForSession(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	if ws, ok := h.workspaces[h.activeWorkspaceID]; ok && sessionListed(ws.sessionIDs, sessionID) {
		return ws.id
	}
	shown, listed := "", ""
	for _, ws := range h.workspaces {
		if !sessionListed(ws.sessionIDs, sessionID) {
			continue
		}
		listed = lowerID(listed, ws.id)
		if ws.leafIDs()[sessionID] {
			shown = lowerID(shown, ws.id)
		}
	}
	if shown != "" {
		return shown
	}
	return listed
}

func lowerID(cur, id string) string {
	if cur == "" || id < cur {
		return id
	}
	return cur
}

func (h *Hub) FindReusableEmptyDefault() string {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	active := h.activeWorkspaceID
	if active != "" {
		if ws, ok := h.workspaces[active]; ok && ws.name == "default" && len(ws.sessionIDs) == 0 {
			return active
		}
	}
	for _, id := range h.wsOrder {
		ws := h.workspaces[id]
		if ws != nil && ws.name == "default" && len(ws.sessionIDs) == 0 {
			return id
		}
	}
	return ""
}

func (h *Hub) killAndCleanPersist(id string) {
	if h.st != nil {
		h.st.removeScrollback(id)
	}
}

func (h *Hub) pruneSessionsFromWorkspaces(ids []string) bool {
	drop := make(map[string]bool, len(ids))
	for _, id := range ids {
		drop[id] = true
	}
	changed := false
	h.wsMu.Lock()
	for _, ws := range h.workspaces {
		kept := make([]string, 0, len(ws.sessionIDs))
		for _, sid := range ws.sessionIDs {
			if !drop[sid] {
				kept = append(kept, sid)
			}
		}
		if len(kept) != len(ws.sessionIDs) {
			ws.sessionIDs = kept
			changed = true
		}
		if len(ws.owned) > 0 {
			var next map[string]bool
			for sid := range ws.owned {
				if drop[sid] {
					continue
				}
				if next == nil {
					next = make(map[string]bool, len(ws.owned))
				}
				next[sid] = true
			}
			if len(next) != len(ws.owned) {
				ws.owned = next
				changed = true
			}
		}
	}
	h.wsMu.Unlock()
	return changed
}

func (h *Hub) forgetSessionInWorkspaces(id string) {
	h.pruneSessionsFromWorkspaces([]string{id})
	if h.st != nil {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] Kill writeManifest: %v", err)
		}
	}
}

const agentDiscoveryDeadlineWindow = 15 * time.Minute

type discoveryCandidate struct {
	session *Session
	agent   Agent
	cwd     string
	since   time.Time
}

func discoverySessionSnapshot(s *Session) (ag Agent, since time.Time, eligible bool) {
	a, ok := discoveryAgentFor(s)
	if !ok {
		return Agent{}, time.Time{}, false
	}
	since, ok = s.discoveryWindow()
	if !ok {
		return Agent{}, time.Time{}, false
	}
	return a, since, true
}

func discoveryAgentFor(s *Session) (Agent, bool) {
	agentID := s.AgentSnapshot()
	if agentID == "" || s.isDormant() {
		return Agent{}, false
	}
	a, ok := AgentByID(agentID)
	if !ok || a.ResumeStrategy != ResumeDiscover {
		return Agent{}, false
	}
	return a, true
}

func (s *Session) discoveryWindow() (since time.Time, ok bool) {
	s.snapshotMu.Lock()
	needsDiscovery := s.AgentSessionID == "" || s.agentRestoredAt.After(s.agentSessionIDFoundAt)
	if !needsDiscovery {
		s.snapshotMu.Unlock()
		return time.Time{}, false
	}
	since = s.Created
	if !s.agentRestoredAt.IsZero() {
		since = s.agentRestoredAt
	}
	expired := time.Now().After(since.Add(agentDiscoveryDeadlineWindow))
	shouldLog := expired && !s.agentDiscoveryExpiredLogged
	if shouldLog {
		s.agentDiscoveryExpiredLogged = true
	}
	sessID, agentID := s.ID, s.Agent
	s.snapshotMu.Unlock()

	if expired {
		if shouldLog {
			log.Printf("[terminal/persist] agent session-id discovery window expired for session %s (%s) — giving up", sessID, agentID)
		}
		return time.Time{}, false
	}
	return since, true
}

func (h *Hub) snapshotTakenAgentSessionIDs() map[string]bool {
	h.mu.RLock()
	sessions := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.RUnlock()

	out := make(map[string]bool, len(sessions))
	for _, s := range sessions {
		if id := s.AgentSessionIDSnapshot(); id != "" {
			out[id] = true
		}
	}
	return out
}

func (h *Hub) runAgentDiscovery() {
	candidates := h.discoveryCandidates()
	if len(candidates) == 0 {
		return
	}

	taken := h.snapshotTakenAgentSessionIDs()
	var assigned []*Session
	for _, c := range candidates {
		if h.assignDiscoveredID(c, taken) {
			assigned = append(assigned, c.session)
		}
	}
	h.flushDiscoveredIDs(assigned)
}

func (h *Hub) discoveryCandidates() []discoveryCandidate {
	h.mu.RLock()
	sessions := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.RUnlock()

	var candidates []discoveryCandidate
	for _, s := range sessions {
		ag, since, ok := discoverySessionSnapshot(s)
		if !ok {
			continue
		}
		candidates = append(candidates, discoveryCandidate{
			session: s,
			agent:   ag,
			cwd:     s.capturedCwd(),
			since:   since,
		})
	}
	return candidates
}

func (h *Hub) assignDiscoveredID(c discoveryCandidate, taken map[string]bool) bool {
	id, found := discoverAgentSessionIDFunc(c.agent, c.cwd, c.since, func(candidate string) bool { return taken[candidate] })
	if !found {
		return false
	}

	h.mu.RLock()
	_, stillExists := h.sessions[c.session.ID]
	h.mu.RUnlock()
	if !stillExists {
		return false
	}

	c.session.snapshotMu.Lock()
	stillEligible := c.session.AgentSessionID == "" || c.session.agentRestoredAt.After(c.session.agentSessionIDFoundAt)
	if stillEligible {
		c.session.AgentSessionID = id
		c.session.agentSessionIDFoundAt = time.Now()
	}
	c.session.snapshotMu.Unlock()

	if !stillEligible {
		return false
	}
	taken[id] = true
	log.Printf("[terminal/persist] discovered agent session id for session %s (%s)", c.session.ID, c.session.AgentSnapshot())
	return true
}

func (h *Hub) flushDiscoveredIDs(assigned []*Session) {
	if len(assigned) == 0 || h.st == nil {
		return
	}
	if err := h.writeManifest(); err != nil {
		log.Printf("[terminal/persist] runAgentDiscovery writeManifest: %v", err)
		for _, s := range assigned {
			s.snapshotMu.Lock()
			s.dirty = true
			s.snapshotMu.Unlock()
		}
	}
}

func (h *Hub) AutoRestore() bool {
	h.arMu.RLock()
	defer h.arMu.RUnlock()
	if h.autoRestoreAgents == nil {
		return true
	}
	return *h.autoRestoreAgents
}

func (h *Hub) SetAutoRestore(v bool) {
	h.arMu.Lock()
	h.autoRestoreAgents = &v
	h.arMu.Unlock()
	if h.st != nil {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] SetAutoRestore writeManifest: %v", err)
		}
	}
}

func (h *Hub) SweepActive() bool {
	return h.sweepFirstPass.Load() && h.AutoRestore()
}

var bootGrace = 2 * time.Second

var (
	networkReadyHost         = "api.anthropic.com"
	networkReadyDeadline     = 120 * time.Second
	networkReadyInterval     = 2 * time.Second
	networkReadyProbeTimeout = 3 * time.Second
	networkProbeFunc         = func(ctx context.Context, host string) error {
		_, err := net.DefaultResolver.LookupHost(ctx, host)
		return err
	}
	networkSleepFunc = time.Sleep
	networkNowFunc   = time.Now
)

func waitNetworkReady() bool {
	deadline := networkNowFunc().Add(networkReadyDeadline)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), networkReadyProbeTimeout)
		err := networkProbeFunc(ctx, networkReadyHost)
		cancel()
		if err == nil {
			return true
		}
		if !networkNowFunc().Add(networkReadyInterval).Before(deadline) {
			log.Printf("[terminal/persist] auto-restore: network not ready after %s — restoring anyway", networkReadyDeadline)
			return false
		}
		networkSleepFunc(networkReadyInterval)
	}
}

func (h *Hub) waitRestores() { h.restoreWG.Wait() }

func (h *Hub) maybeAutoRestore() {
	if h.reexeced.Load() && !h.sweepResume.Load() {
		log.Printf("[terminal/persist] auto-restore: skipped after an in-place reexec")
		return
	}
	if !h.AutoRestore() || len(h.restorableDormant()) == 0 {
		return
	}
	h.arMu.Lock()
	if h.autoRestoreStarted {
		h.arMu.Unlock()
		return
	}
	h.autoRestoreStarted = true
	h.sweepPending.Store(true)
	h.sweepFirstPass.Store(true)
	h.restoreWG.Add(1)
	h.arMu.Unlock()

	h.goBackground(func() {
		defer h.restoreWG.Done()
		defer h.sweepPending.Store(false)
		defer h.sweepFirstPass.Store(false)
		h.bootAutoRestoreSweep()
	})
}

func (h *Hub) bootAutoRestoreSweep() {
	sleepFunc(bootGrace)
	waitNetworkReady()
	LogRestoreAll("boot auto-restore", len(h.restorableDormant()))
	var capFailed []string
	for _, res := range h.restoreAllGatedFrom("boot auto-restore", defaultRestoreSpacing, h.AutoRestore, h.beginSweepRestore) {
		if logAutoRestoreResult(res) {
			capFailed = append(capFailed, res.ID)
		}
	}
	h.sweepFirstPass.Store(false)
	if len(capFailed) > 0 {
		h.retryCapFailedRestores(capFailed)
	}
}

func logAutoRestoreResult(res RestoreResult) bool {
	if res.Err == nil {
		log.Printf("[terminal/persist] auto-restore: session %s recovered", res.ID)
		return false
	}
	log.Printf("[terminal/persist] auto-restore: session %s: %v", res.ID, res.Err)
	return errors.Is(res.Err, ErrMaxLiveSessions)
}
