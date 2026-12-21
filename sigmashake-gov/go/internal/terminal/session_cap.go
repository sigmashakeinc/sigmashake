package terminal

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	envMaxSessions = "SSG_TERMINAL_MAX_SESSIONS"

	envMaxWorkspaceSessions = "SSG_TERMINAL_MAX_WORKSPACE_SESSIONS"

	defaultHardMaxSessions = 512

	defaultWorkspaceMaxSessions = 128

	hardMaxSessionsCeiling = 1024

	minFreeMemBytes uint64 = 4 << 30

	bytesPerGiB = float64(1 << 30)
)

var ErrLowMemory = errors.New("terminal hub: not enough free memory for a new live session")

const (
	CapLimitWorkspace = "workspace"
	CapLimitHub       = "hub"
	CapLimitMemory    = "memory"
)

type liveCapError struct {
	live      int
	limit     int
	freeMem   uint64
	lowMem    bool
	noRead    bool
	workspace string
}

func (e *liveCapError) Error() string {
	switch {
	case e.lowMem:
		return fmt.Sprintf("terminal hub: %d live sessions and only %.1f GiB memory free (%d GiB is needed when %d or more sessions run)",
			e.live, float64(e.freeMem)/bytesPerGiB, minFreeMemBytes>>30, e.limit)
	case e.workspace != "":
		return fmt.Sprintf("terminal hub: max sessions per workspace (%d) reached", e.limit)
	case e.noRead:
		return fmt.Sprintf("terminal hub: max sessions (%d) reached (memory reading not available)", e.limit)
	default:
		return fmt.Sprintf("terminal hub: max sessions (%d) reached", e.limit)
	}
}

func (e *liveCapError) Is(target error) bool {
	return target == ErrMaxLiveSessions || (e.lowMem && target == ErrLowMemory)
}

type CapRefusal struct {
	Limit       string
	Live        int
	Max         int
	FreeGiB     float64
	WorkspaceID string
}

func CapRefusalOf(err error) (CapRefusal, bool) {
	var e *liveCapError
	if !errors.As(err, &e) {
		return CapRefusal{}, false
	}
	switch {
	case e.lowMem:
		return CapRefusal{Limit: CapLimitMemory, Live: e.live, Max: e.limit, FreeGiB: float64(e.freeMem) / bytesPerGiB}, true
	case e.workspace != "":
		return CapRefusal{Limit: CapLimitWorkspace, Live: e.live, Max: e.limit, WorkspaceID: e.workspace}, true
	}
	return CapRefusal{Limit: CapLimitHub, Live: e.live, Max: e.limit}, true
}

var memAvailableFunc = platformMemAvailable

func SetMemAvailableForTest(f func() (uint64, bool)) (restore func()) {
	old := memAvailableFunc
	memAvailableFunc = f
	return func() { memAvailableFunc = old }
}

func (h *Hub) AddFakeLiveSessionsForTest(n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("fake-live-%d", i)
		s := newDormantSession(id, "fake", 80, 24, "", time.Now(), "")
		s.dormant = false
		h.sessions[id] = s
	}
}

func readMemAvailable(path string) (uint64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		rest, ok := strings.CutPrefix(sc.Text(), "MemAvailable:")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) != 2 || fields[1] != "kB" {
			return 0, false
		}
		kb, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil || kb > (1<<63)/1024 {
			return 0, false
		}
		return kb * 1024, true
	}
	return 0, false
}

var (
	capEnvWarned   atomic.Bool
	capWSEnvWarned atomic.Bool
)

var capLogf = log.Printf

func warnCapEnvOnce(flag *atomic.Bool, format string, args ...any) {
	if flag.CompareAndSwap(false, true) {
		capLogf(format, args...)
	}
}

func hardSessionCap() int {
	raw := strings.TrimSpace(os.Getenv(envMaxSessions))
	if raw == "" {
		return defaultHardMaxSessions
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		warnCapEnvOnce(&capEnvWarned, "terminal: %s=%q is not a positive integer; using %d",
			envMaxSessions, raw, defaultHardMaxSessions)
		return defaultHardMaxSessions
	}
	if n > hardMaxSessionsCeiling {
		warnCapEnvOnce(&capEnvWarned, "terminal: %s=%d is above %d; using %d",
			envMaxSessions, n, hardMaxSessionsCeiling, hardMaxSessionsCeiling)
		return hardMaxSessionsCeiling
	}
	return n
}

func workspaceSessionCap(hub int) int {
	def := min(defaultWorkspaceMaxSessions, hub)
	raw := strings.TrimSpace(os.Getenv(envMaxWorkspaceSessions))
	if raw == "" {
		if hub < defaultWorkspaceMaxSessions {
			warnCapEnvOnce(&capWSEnvWarned, "terminal: the hub ceiling %d is below the default workspace cap %d; using %d",
				hub, defaultWorkspaceMaxSessions, hub)
		}
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		warnCapEnvOnce(&capWSEnvWarned, "terminal: %s=%q is not a positive integer; using %d",
			envMaxWorkspaceSessions, raw, def)
		return def
	}
	if n > hub {
		warnCapEnvOnce(&capWSEnvWarned, "terminal: %s=%d is above the hub ceiling %d; using %d",
			envMaxWorkspaceSessions, n, hub, hub)
		return hub
	}
	return n
}

func checkLiveCap(hubLive int, wsID string, wsLive int) error {
	hard := hardSessionCap()
	if hubLive >= hard {
		return &liveCapError{live: hubLive, limit: hard}
	}
	if wsID != "" {
		if wsCap := workspaceSessionCap(hard); wsLive >= wsCap {
			return &liveCapError{live: wsLive, limit: wsCap, workspace: wsID}
		}
	}
	soft := min(maxSessions, hard)
	if hubLive < soft {
		return nil
	}
	free, ok := memAvailableFunc()
	if !ok {
		return &liveCapError{live: hubLive, limit: soft, noRead: true}
	}
	if free < minFreeMemBytes {
		return &liveCapError{live: hubLive, limit: soft, freeMem: free, lowMem: true}
	}
	return nil
}

func (h *Hub) capLeafSets(wsID string) (here, anywhere map[string]bool) {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	anywhere = make(map[string]bool)
	for id, ws := range h.workspaces {
		leaves := ws.leafIDs()
		if id == wsID {
			here = leaves
		}
		for sid := range leaves {
			anywhere[sid] = true
		}
	}
	return here, anywhere
}

func (h *Hub) capCountsLocked(wsID string) (hubLive, wsLive int) {
	hubLive = h.liveSessionCountLocked() + h.pendingSpawns
	if wsID == "" {
		return hubLive, 0
	}
	here, anywhere := h.capLeafSets(wsID)
	wsLive = h.pendingByWS[wsID]
	for id, s := range h.sessions {
		if s.isDormant() {
			continue
		}
		if here[id] || (s.capWS == wsID && !anywhere[id]) {
			wsLive++
		}
	}
	return hubLive, wsLive
}

func (h *Hub) resolveCapWorkspace(id string) string {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	return h.resolveCapWorkspaceLocked(id)
}

func (h *Hub) resolveCapWorkspaceLocked(id string) string {
	if _, ok := h.workspaces[id]; ok && id != "" {
		return id
	}
	if _, ok := h.workspaces[h.activeWorkspaceID]; ok {
		return h.activeWorkspaceID
	}
	return ""
}

func (h *Hub) capWorkspacesForSession(id, capWS string) []string {
	if id == "" {
		return nil
	}
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	var out []string
	for wid, ws := range h.workspaces {
		if wid != h.activeWorkspaceID && ws.leafIDs()[id] {
			out = append(out, wid)
		}
	}
	sort.Strings(out)
	if ws, ok := h.workspaces[h.activeWorkspaceID]; ok && ws.leafIDs()[id] {
		out = append([]string{ws.id}, out...)
	}
	if len(out) == 0 && capWS != "" {
		if _, ok := h.workspaces[capWS]; ok {
			out = []string{capWS}
		}
	}
	return out
}

func (h *Hub) checkWorkspacesLocked(wsIDs []string) error {
	if len(wsIDs) == 0 {
		wsIDs = []string{""}
	}
	for _, wsID := range wsIDs {
		hubLive, wsLive := h.capCountsLocked(wsID)
		if err := checkLiveCap(hubLive, wsID, wsLive); err != nil {
			return err
		}
	}
	return nil
}

func (h *Hub) reserveLiveSlot(wsIDs ...string) (release func(), err error) {
	return h.reserve(func() []string { return wsIDs })
}

func (h *Hub) reserveRevive(id, capWS string) (release func(), err error) {
	return h.reserve(func() []string { return h.capWorkspacesForSession(id, capWS) })
}

func (h *Hub) reserve(pick func() []string) (release func(), err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var ids []string
	for _, id := range pick() {
		if id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if err := h.checkWorkspacesLocked(ids); err != nil {
		return nil, err
	}
	h.pendingSpawns++
	for _, id := range ids {
		if h.pendingByWS == nil {
			h.pendingByWS = make(map[string]int)
		}
		h.pendingByWS[id]++
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			h.pendingSpawns--
			for _, id := range ids {
				if h.pendingByWS[id]--; h.pendingByWS[id] <= 0 {
					delete(h.pendingByWS, id)
				}
			}
			h.mu.Unlock()
		})
	}, nil
}
