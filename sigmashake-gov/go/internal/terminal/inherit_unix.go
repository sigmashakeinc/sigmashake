//go:build !windows

package terminal

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

var (
	inheritRecoverWait  = 20 * time.Second
	inheritFailoverWait = 30 * time.Second
	inheritRecoverPoll  = 50 * time.Millisecond
	inheritCloseWait    = 2 * time.Second
	inheritSweepMaxAge  = 60 * time.Second
	inheritSweepMaxSkew = 5 * time.Second
)

func sweepEnvValue(now time.Time) string {
	return envInheritSweepPending + "@" + strconv.FormatInt(now.UnixMilli(), 10)
}

func sweepEnvFresh(v string, now time.Time) bool {
	rest, ok := strings.CutPrefix(v, envInheritSweepPending+"@")
	if !ok {
		return false
	}
	ms, err := strconv.ParseInt(rest, 10, 64)
	if err != nil {
		return false
	}
	age := now.Sub(time.UnixMilli(ms))
	return age <= inheritSweepMaxAge && age >= -inheritSweepMaxSkew
}

func (h *Hub) recoveringLive() []*Session {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var out []*Session
	for _, s := range h.sessions {
		if s.Recovering() && !s.isDormant() {
			out = append(out, s)
		}
	}
	return out
}

func (h *Hub) settleRecovering() map[string]bool {
	deadline := time.Now().Add(inheritRecoverWait)
	stuck := h.recoveringLive()
	for (len(stuck) > 0 || h.sweepRestoring() > 0) && time.Now().Before(deadline) {
		time.Sleep(inheritRecoverPoll)
		stuck = h.recoveringLive()
	}
	if len(stuck) == 0 {
		return nil
	}
	ended := endStuckRecovering(stuck)
	closeBy := time.Now().Add(inheritCloseWait)
	for _, s := range stuck {
		for ended[s.ID] && !s.isDormant() && time.Now().Before(closeBy) {
			time.Sleep(inheritRecoverPoll)
		}
	}
	return ended
}

func (h *Hub) failoversRunning() []*Session {
	h.mu.RLock()
	all := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		all = append(all, s)
	}
	h.mu.RUnlock()
	var out []*Session
	for _, s := range all {
		s.snapshotMu.Lock()
		running := s.claudeFO.running
		s.snapshotMu.Unlock()
		if running {
			out = append(out, s)
		}
	}
	return out
}

func (h *Hub) settleFailovers() {
	deadline := time.Now().Add(inheritFailoverWait)
	busy := h.failoversRunning()
	for len(busy) > 0 && time.Now().Before(deadline) {
		time.Sleep(inheritRecoverPoll)
		busy = h.failoversRunning()
	}
	for _, s := range busy {
		log.Printf("[terminal/inherit] session %s: a claude account switch was still running at the reexec - cut after %s", s.ID, inheritFailoverWait)
	}
}

func (h *Hub) flushSwitchOutcomes() {
	h.mu.RLock()
	all := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		all = append(all, s)
	}
	h.mu.RUnlock()
	for _, s := range all {
		s.flushSwitchOutcome()
	}
}

func endStuckRecovering(stuck []*Session) map[string]bool {
	ended := make(map[string]bool, len(stuck))
	for _, s := range stuck {
		s.mu.Lock()
		pty := s.pty
		s.mu.Unlock()
		if pty == nil {
			continue
		}
		log.Printf("[terminal/inherit] session %s still restoring at the reexec - ended, left dormant", s.ID)
		_ = pty.Close()
		ended[s.ID] = true
	}
	return ended
}

func (h *Hub) PrepareExecInherit() (env []string, err error) {
	return h.PrepareExecInheritTimed(nil)
}

func (h *Hub) PrepareExecInheritTimed(lap func(stage string, d time.Duration)) (env []string, err error) {
	mark := time.Now()
	lapDone := func(stage string) {
		if lap == nil {
			return
		}
		now := time.Now()
		lap(stage, now.Sub(mark))
		mark = now
	}
	h.DisarmExecInherit()
	h.pauseSweep()
	defer func() {
		if err != nil {
			h.resumeAfterExec()
		}
	}()
	h.HaltPreviews()
	lapDone("previews")
	ended := h.settleRecovering()
	lapDone("settle")
	h.settleFailovers()
	h.flushSwitchOutcomes()
	lapDone("failover_wait")

	paused := h.pausePumps()
	h.inheritMu.Lock()
	h.pausedPumps = paused
	h.inheritMu.Unlock()
	lapDone("pump_pause")
	defer func() {
		if err != nil {
			h.resumePumps()
		}
	}()

	h.PersistAll()
	lapDone("persist")

	h.mu.RLock()
	defer h.mu.RUnlock()

	var entries []inheritEntry
	var duped []int
	defer func() {
		if err == nil {
			return
		}
		for _, fd := range duped {
			_ = unix.Close(fd)
		}
	}()

	entries, duped, err = h.dupInheritEntries(ended)
	if err != nil {
		return nil, err
	}
	return h.armInheritEnv(entries, duped)
}

func (h *Hub) dupInheritEntries(ended map[string]bool) (entries []inheritEntry, duped []int, err error) {
	entries = make([]inheritEntry, 0)
	duped = make([]int, 0)
	for _, s := range h.sessions {
		if s.previewOf != "" || s.isDormant() || ended[s.ID] || s.Recovering() {
			continue
		}
		up := inheritMasterOf(s)
		if up == nil {
			continue
		}
		dupFD, dupErr := dupInheritFD(s, up)
		if dupErr != nil {
			return entries, duped, dupErr
		}
		duped = append(duped, dupFD)

		cols, rows := s.Size()
		accepted, acceptedPid := s.APIKeyProofSnapshot()
		entries = append(entries, inheritEntry{
			ID:             s.ID,
			FD:             dupFD,
			PID:            up.Pid(),
			Cols:           cols,
			Rows:           rows,
			Title:          s.TitleSnapshot(),
			Cwd:            s.capturedCwd(),
			Agent:          s.AgentSnapshot(),
			AgentSessionID: s.AgentSessionIDSnapshot(),
			ShellPref:      s.ShellPref,
			APIKeyAccepted: accepted,
			APIKeyPid:      acceptedPid,
		})
	}
	return entries, duped, nil
}

func inheritMasterOf(s *Session) *unixPty {
	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	up, ok := pty.(*unixPty)
	if !ok || up == nil || up.master == nil {
		return nil
	}
	return up
}

func dupInheritFD(s *Session, up *unixPty) (int, error) {
	var dupFD int
	var dupErr error
	if cErr := ptyControl(up.master, func(fd uintptr) {
		dupFD, dupErr = unix.FcntlInt(fd, unix.F_DUPFD_CLOEXEC, 3)
	}); cErr != nil {
		dupErr = cErr
	}
	if dupErr != nil {
		return 0, fmt.Errorf("terminal: prepare inherit: dup session %s: %w", s.ID, dupErr)
	}
	return dupFD, nil
}

func (h *Hub) armInheritEnv(entries []inheritEntry, duped []int) ([]string, error) {
	raw, mErr := json.Marshal(entries)
	if mErr != nil {
		return nil, fmt.Errorf("terminal: prepare inherit: marshal: %w", mErr)
	}
	h.inheritMu.Lock()
	h.inheritFDs = duped
	h.inheritMu.Unlock()
	env := []string{
		fmt.Sprintf("%s=%d", envInheritPID, os.Getpid()),
		fmt.Sprintf("%s=%s", envTermInherit, string(raw)),
	}
	recs := make(map[string]inheritInference, len(entries))
	for _, e := range entries {
		if s := h.sessions[e.ID]; s != nil {
			if in := inheritInferenceOf(s.shellInference()); in != nil {
				recs[e.ID] = *in
			}
		}
	}
	infRaw, infErr := json.Marshal(recs)
	if infErr != nil {
		return nil, fmt.Errorf("terminal: prepare inherit: marshal inference: %w", infErr)
	}
	env = append(env, fmt.Sprintf("%s=%s", envTermInheritInf, string(infRaw)))
	env = append(env, envTermInheritScopes+"="+paneScopesEnvValue())
	if h.sweepPending.Load() {
		env = append(env, envInheritSweep+"="+sweepEnvValue(time.Now()))
	}
	return env, nil
}

func (h *Hub) ClearInheritCloexec() error {
	h.inheritMu.Lock()
	fds := append([]int(nil), h.inheritFDs...)
	h.inheritMu.Unlock()
	for _, fd := range fds {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, 0); err != nil {
			return fmt.Errorf("terminal: clear cloexec on inherit fd %d: %w", fd, err)
		}
	}
	return nil
}

func (h *Hub) SetInheritCloexec() error {
	h.inheritMu.Lock()
	fds := append([]int(nil), h.inheritFDs...)
	h.inheritMu.Unlock()
	var first error
	for _, fd := range fds {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, unix.FD_CLOEXEC); err != nil && first == nil {
			first = fmt.Errorf("terminal: set cloexec on inherit fd %d: %w", fd, err)
		}
	}
	return first
}

func (h *Hub) DisarmExecInherit() {
	h.inheritMu.Lock()
	fds := h.inheritFDs
	h.inheritFDs = nil
	h.inheritMu.Unlock()
	for _, fd := range fds {
		_ = unix.Close(fd)
	}
	h.resumePumps()
	h.resumeAfterExec()
}

func (h *Hub) resumePumps() {
	h.inheritMu.Lock()
	paused := h.pausedPumps
	h.pausedPumps = nil
	h.inheritMu.Unlock()
	for _, s := range paused {
		s.resumePump()
	}
}

func (h *Hub) AdoptFromEnv() error {
	pidStr := os.Getenv(envInheritPID)
	raw := os.Getenv(envTermInherit)
	infRecs := parseInheritInference(os.Getenv(envTermInheritInf))
	sweep := os.Getenv(envInheritSweep)
	scopesRaw := os.Getenv(envTermInheritScopes)
	defer func() {
		_ = os.Unsetenv(envInheritPID)
		_ = os.Unsetenv(envTermInherit)
		_ = os.Unsetenv(envTermInheritInf)
		_ = os.Unsetenv(envTermInheritScopes)
		_ = os.Unsetenv(envInheritSweep)
	}()

	if pidStr == "" || raw == "" {
		return nil
	}
	wantPID, err := strconv.Atoi(pidStr)
	if err != nil || wantPID != os.Getpid() {
		return nil
	}
	h.reexeced.Store(true)
	h.sweepResume.Store(sweepEnvFresh(sweep, time.Now()))
	adoptPaneScopes(scopesRaw)

	var entries []inheritEntry
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		log.Printf("[terminal/inherit] corrupt %s: %v — leaving sessions dormant", envTermInherit, err)
		return nil
	}

	for _, e := range entries {
		var inf *inheritInference
		if rec, ok := infRecs[e.ID]; ok {
			inf = &rec
		}
		if adoptErr := h.adoptInheritEntryInf(e, inf); adoptErr != nil {
			log.Printf("[terminal/inherit] adopt session %s fd %d: %v — leaving dormant", e.ID, e.FD, adoptErr)
		}
	}
	sweepLeakedMasters(entries)
	return nil
}

func sweepLeakedMasters(entries []inheritEntry) {
	keep := make(map[int]bool, len(entries))
	for _, e := range entries {
		keep[e.FD] = true
	}
	if n := sweepInheritedPtmx(listOpenFDs(), keep); n > 0 {
		log.Printf("[terminal/inherit] closed %d leaked PTY master fd(s) of earlier images", n)
	}
}

func (h *Hub) adoptInheritEntry(e inheritEntry) error { return h.adoptInheritEntryInf(e, nil) }

func (h *Hub) adoptInheritEntryInf(e inheritEntry, inf *inheritInference) error {
	h.mu.RLock()
	s := h.sessions[e.ID]
	h.mu.RUnlock()
	if s == nil {
		_ = unix.Close(e.FD)
		return fmt.Errorf("unknown session")
	}

	s.ensureLiveMu.Lock()
	defer s.ensureLiveMu.Unlock()

	if !s.isDormant() {
		_ = unix.Close(e.FD)
		return fmt.Errorf("already live")
	}

	pty, err := adoptUnixPty(e.FD, e.PID)
	if err != nil {
		return err
	}

	s.mu.Lock()
	if s.killed {
		s.mu.Unlock()
		_ = pty.Close()
		return fmt.Errorf("session killed")
	}
	s.pty = pty
	s.mu.Unlock()

	s.adoptInheritState(e, inf)

	s.startPump()
	return nil
}

func (s *Session) adoptInheritState(e inheritEntry, inf *inheritInference) {
	s.snapshotMu.Lock()
	s.dormant = false
	s.claudeARSavedLive = s.claudeARSaved != nil
	s.adoptOperatorTextLocked()
	s.seedLastOutputLocked(time.Now())
	if e.Cwd != "" {
		s.savedCwd = e.Cwd
	}
	if e.Agent != "" {
		s.Agent = e.Agent
	}
	if e.AgentSessionID != "" {
		s.AgentSessionID = e.AgentSessionID
	}
	s.shellInf = shellFromInherit(inf)
	if e.APIKeyAccepted && e.APIKeyPid != 0 && !s.apiKeyAccepted {
		s.apiKeyAccepted, s.apiKeyPid = true, e.APIKeyPid
	}
	s.snapshotMu.Unlock()
	s.shellMarks.dirty = true

	if e.Title != "" {
		s.Title = e.Title
	}
	if e.Cols > 0 {
		s.Cols = e.Cols
	}
	if e.Rows > 0 {
		s.Rows = e.Rows
	}
	if e.ShellPref != "" {
		s.ShellPref = e.ShellPref
	}
}
