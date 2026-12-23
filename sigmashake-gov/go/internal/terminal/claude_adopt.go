package terminal

import (
	"errors"
	"log"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/hostguard"
)

const (
	agentOriginDetected = "detected"

	claudeRelaunchGuidance = "For each \"Background workflow ... (run <id>) didn't finish\" notice, relaunch it with " +
		"Workflow({scriptPath, resumeFromRunId: '<id>'}) (completed agent() calls replay from cache). " +
		"Rerun interrupted background shell or agent tasks only if still needed."

	claudeMachineRestartPrompt = "The machine restarted while you were mid-task. Continue where you left off. " +
		"Your background work was interrupted, not abandoned. " + claudeRelaunchGuidance
	claudeTerminalRestartPrompt = "SS Terminal restarted while you were mid-task. Continue where you left off. " +
		"Your background work was interrupted, not abandoned. " + claudeRelaunchGuidance

	claudeResumePrompt = "ssg restarted this pane; your background work was interrupted, not abandoned. " +
		claudeRelaunchGuidance + " Then continue your task. " +
		"If nothing was interrupted, reply \"nothing to resume\" and stop."

	claudeMaxArgTokens    = 32
	claudeMaxConfigDirLen = 512
)

var claudeResumeFailWindowSecs = 10

var claudeClearAfterAbsentTicks = 2

var claudeLatchedAbsentTicks = int(claudeFailoverEpisodeGap / snapshotInterval)

const claudeRebindProbes = 2

const claudeServeLaunchWindow = 2 * time.Minute

var claudeRestoreGrace = 30 * time.Second

var claudeArgValuePattern = lazyRe(`^[A-Za-z0-9._:/@+=-]{1,256}$`)

var claudeUUIDPattern = lazyRe(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var (
	claudeValuedFlags = map[string]bool{
		"--permission-mode": true,
		"--model":           true,
		"--effort":          true,
		"--add-dir":         true,
		"--agent":           true,
	}
	claudeBoolFlags = map[string]bool{
		"--chrome":                       true,
		"--no-chrome":                    true,
		"--dangerously-skip-permissions": true,
	}
)

func validClaudeArgValue(v string) bool {
	return !strings.HasPrefix(v, "-") && claudeArgValuePattern().MatchString(v)
}

func sanitizeClaudeArgs(argv []string) (out []string, interactive bool) {
	out, interactive = sanitizeClaudeArgsCapped(argv)
	if !claudeArgsHaveServeSettings(out) {
		out = append(out, serveSettingsPair(argv)...)
	}
	return out, interactive
}

func serveSettingsPair(argv []string) []string {
	for i := 0; i < len(argv); i++ {
		name, val, hasEq := strings.Cut(argv[i], "=")
		if name != claudeSettingsFlag {
			continue
		}
		if v, _, ok := claudeValuedArg(argv, i, name, val, hasEq); ok {
			return []string{name, v}
		}
	}
	return nil
}

func sanitizeClaudeArgsCapped(argv []string) (out []string, interactive bool) {
	interactive = true
	for i := 0; i < len(argv); i++ {
		tok := argv[i]
		if isClaudePrintArg(tok) {
			interactive = false
			continue
		}
		if claudeBoolFlags[tok] {
			if len(out)+1 > claudeMaxArgTokens {
				break
			}
			out = append(out, tok)
			continue
		}
		name, val, hasEq := strings.Cut(tok, "=")
		val, used, ok := claudeValuedArg(argv, i, name, val, hasEq)
		i += used
		if !ok {
			continue
		}
		if len(out)+2 > claudeMaxArgTokens {
			break
		}
		out = append(out, name, val)
	}
	return out, interactive
}

func isClaudePrintArg(tok string) bool {
	return tok == "-p" || tok == "--print" || strings.HasPrefix(tok, "--print=")
}

func claudeValuedArg(argv []string, i int, name, val string, hasEq bool) (_ string, used int, ok bool) {
	switch {
	case name == claudeSettingsFlag:
		v, used := claudeSettingsValue(argv, i, val, hasEq)
		if isServeSettingsPath(v) {
			return ultracodeSettingsPath(), used, true
		}
		return "", used, false
	case claudeValuedFlags[name]:
		return claudeFlagValue(argv, i, val, hasEq)
	}
	return "", 0, false
}

func claudeFlagValue(argv []string, i int, val string, hasEq bool) (_ string, used int, ok bool) {
	if !hasEq {
		if i+1 >= len(argv) || !validClaudeArgValue(argv[i+1]) {
			return "", 0, false
		}
		return argv[i+1], 1, true
	}
	if !validClaudeArgValue(val) {
		return "", 0, false
	}
	return val, 0, true
}

func validClaudeConfigDir(dir string) bool {
	if dir == "" || len(dir) > claudeMaxConfigDirLen || !utf8.ValidString(dir) {
		return false
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return false
	}
	for i := 0; i < len(dir); i++ {
		if dir[i] < 0x20 || dir[i] == 0x7f {
			return false
		}
	}
	return CheckPromptForPOSIXTyping(dir) == nil
}

func busyResumePrompt(machineRestart bool) string {
	if machineRestart {
		return claudeMachineRestartPrompt
	}
	return claudeTerminalRestartPrompt
}

type claudeLaunch struct {
	args           []string
	configDir      string
	budget         int
	busy           bool
	machineRestart bool
	fresh          bool
}

func buildClaudeCommand(a Agent, f ShellFamily, id string, l claudeLaunch) string {
	q := ""
	if !l.fresh {
		var ok bool
		if q, ok = quoteAgentSessionID(id); !ok {
			return a.Launch
		}
	}
	args, _ := sanitizeClaudeArgs(l.args)
	args = claudeArgsWithoutLaunchSettings(a.serveSettings, args)
	var b strings.Builder
	b.WriteString(a.Launch)
	for _, tok := range args {
		b.WriteByte(' ')
		b.WriteString(QuoteForShell(f, tok))
	}
	if !l.fresh {
		b.WriteByte(' ')
		b.WriteString(a.ResumeFlag)
		b.WriteByte(' ')
		b.WriteString(q)
		if l.busy {
			b.WriteByte(' ')
			b.WriteString(QuoteForShell(f, busyResumePrompt(l.machineRestart)))
		}
	}
	cmd := b.String()
	if validClaudeConfigDir(l.configDir) {
		cmd = ClaudeAccountCommand(f, l.configDir, claudeAgentBudgetCommand(f, l.budget, cmd))
	}
	return cmd
}

func guardClaudeResume(a Agent, f ShellFamily, id, cmd string) string {
	if f != ShellPOSIX {
		return cmd
	}
	msg := "ssg: could not resume Claude session " + id + " — retry: " + a.Launch + " " + a.ResumeFlag + " " + id
	return "(t=$(date +%s); " + cmd + "; rc=$?; if [ \"$rc\" -ne 0 ] && [ $(($(date +%s) - t)) -lt " +
		strconv.Itoa(claudeResumeFailWindowSecs) + " ]; then printf '%s\\n' " + QuoteForShell(f, msg) + "; fi; exit \"$rc\")"
}

func buildClaudeRestore(a Agent, f ShellFamily, id string, l claudeLaunch) string {
	cmd := buildClaudeCommand(a, f, id, l)
	if l.fresh || !ValidAgentSessionID(id) {
		return cmd
	}
	return guardClaudeResume(a, f, id, cmd)
}

type claudeProbeStatus int

const (
	claudeProbeUnknown claudeProbeStatus = iota
	claudeProbeAbsent
	claudeProbeFound
)

type claudeProbe struct {
	status    claudeProbeStatus
	sessionID string
	busy      bool
	state     string
	args      []string
	configDir string
	pid       int
}

func (s *Session) AgentSnapshot() string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.Agent
}

func (s *Session) loadClaudeLaunchRecord(sr sessionRecord) {
	args, _ := sanitizeClaudeArgs(sr.AgentArgs)
	s.agentArgs = append([]string(nil), args...)
	s.agentConfigDir = sr.AgentConfigDir
	s.agentBusy = sr.AgentBusy
	s.agentContinued = sr.AgentContinued
	s.agentBootID = sr.AgentBootID
	if sr.AgentOrigin == agentOriginDetected {
		s.agentOrigin = agentOriginDetected
	}
	s.loadLaunchRecord(sr)
}

func (s *Session) dropClaudeExitLocked() {
	if s.claudeExited != nil || s.claudeARSaved != nil {
		s.dirty = true
	}
	s.claudeExited = nil
	s.claudeARSaved, s.claudeARSavedLive = nil, false
}

func (s *Session) applyClaudeProbe(p claudeProbe, now time.Time) bool {
	probedAccount, bound, rebindable, transcriptOK := "", "", false, false
	var probedErr error
	if p.status == claudeProbeFound {
		probedAccount, probedErr = claudeAccountForProbe(p.configDir)
		bound = s.ClaudeAccountSnapshot()
		rebindable = claudeProbeRebindable(bound, probedAccount)
		transcriptOK = rebindable && claudeProbeTranscriptPresent(p, bound)
	}
	changed, exited := s.applyClaudeProbeState(p, now, probedAccount, probedErr, bound, rebindable, transcriptOK)
	if exited {
		s.resetClientModesAfterExit()
	}
	return changed
}

func (s *Session) applyClaudeProbeState(p claudeProbe, now time.Time, probedAccount string, probedErr error, bound string, rebindable, transcriptOK bool) (changed, exited bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	prior := s.claudeExited

	switch p.status {
	case claudeProbeFound:
		changed = s.applyClaudeProbeFoundLocked(p, now, probedAccount, probedErr, bound, rebindable, transcriptOK)
	case claudeProbeAbsent:
		changed = s.applyClaudeProbeAbsentLocked(now)
	default:
		s.claudeAbsentTicks = 0
	}
	return changed, s.claudeExited != nil && s.claudeExited != prior
}

func (s *Session) resetClientModesAfterExit() {
	if claudePtyForeground(s) == claudeFgShell {
		s.publishClientModeReset()
	}
}

func (s *Session) abortOpenShellInput() {
	if RunningShellFamily(s.ShellPref, runtime.GOOS) != ShellPOSIX || !s.shellOnMark.Load() || claudePtyForeground(s) != claudeFgShell {
		return
	}
	if !s.waitShellIdle() || claudePtyForeground(s) != claudeFgShell {
		log.Printf("[terminal/claude-resume] session %s: no Ctrl-C before the resume line: the shell did not settle or a job took the terminal", s.ID)
		return
	}
	if err := s.sendCtrlC(); err != nil {
		log.Printf("[terminal/claude-resume] session %s: could not clear the shell line before the resume line: %v", s.ID, err)
		return
	}
	sleepFunc(claudeInterruptSpacing)
}

func claudeProbeTranscriptPresent(p claudeProbe, bound string) bool {
	store := ActiveClaudeAccountStore()
	dirs := make([]string, 0, 3)
	add := func(d string) {
		if d != "" && !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	add(p.configDir)
	if bound != "" && bound != DefaultClaudeAccountID && ValidClaudeAccountID(bound) {
		add(filepath.Join(store.accountsRoot, bound))
	}
	add(store.claudeHome)
	return claudeTranscriptPresentIn(dirs, p.sessionID)
}

func claudeProbeRebindable(bound, probed string) bool {
	return bound != "" && probed != "" && bound != probed && claudeRebindable(bound, probed)
}

func (s *Session) applyClaudeProbeFoundLocked(p claudeProbe, now time.Time, probedAccount string, probedErr error, bound string, rebindable, transcriptOK bool) bool {
	s.claudeAbsentTicks = 0
	s.agentLaunchAt = time.Time{}
	s.dropClaudeExitLocked()
	s.claudeFO.restoreHeld = false
	if s.Agent != "" && s.Agent != claudeAgentID {
		return false
	}
	changed := s.noteAPIKeyPidLocked(p.pid, now)
	if s.applyClaudeProbeFieldsLocked(p) {
		changed = true
	}
	if probedErr == nil {
		s.claudeFO.storeErrLogged = false
		s.disarmClaudeServeLaunchLocked(probedAccount, bound)
	}
	if s.noteHeldSwitchProbeLocked(probedAccount, probedErr, p.pid, now) {
		return true
	}
	if s.noteClaudeTakeLocked(probedAccount) || s.noteClaudeRebindLocked(bound, probedAccount, rebindable, transcriptOK) {
		return true
	}
	return changed
}

func (s *Session) applyClaudeProbeFieldsLocked(p claudeProbe) bool {
	changed := false
	if s.Agent == "" {
		s.Agent = claudeAgentID
		s.agentOrigin = agentOriginDetected
		changed = true
	}
	if s.AgentSessionID != p.sessionID {
		s.AgentSessionID = p.sessionID
		changed = true
	}
	if s.noteClaudeArgsLocked(p.args) {
		changed = true
	}
	if s.agentConfigDir != p.configDir {
		s.agentConfigDir = p.configDir
		changed = true
	}
	if s.noteClaudeBusyLocked(p.busy) {
		changed = true
	}
	if !p.busy {
		s.claudeFO.probeIdleAt = claudeFailoverNow()
	}
	return changed
}

func (s *Session) noteClaudeBusyLocked(busy bool) bool {
	if s.agentBusy == busy {
		return false
	}
	s.agentBootID = ""
	if busy {
		s.agentContinued = false
		if at := s.claudeFO.probeIdleAt; at.After(s.claudeFO.turnSeenAt) {
			s.claudeFO.turnSeenAt = at
		}
		s.claudeNoteTurnSubmitLocked()
		if s.hub != nil {
			s.agentBootID = s.hub.bootID
		}
	}
	s.agentBusy = busy
	return true
}

func (s *Session) noteHeldSwitchAbsentLocked() {
	if h := &s.claudeFO.hold; h.target != "" && !s.claudeFO.running {
		h.goneSeen = true
	}
}

func (s *Session) applyClaudeProbeAbsentLocked(now time.Time) bool {
	s.claudeRebindTo, s.claudeRebindSeen = "", 0
	if s.Agent != claudeAgentID {
		s.claudeAbsentTicks = 0
		return false
	}
	if s.agentLaunchGraceLocked(now) {
		return false
	}
	if !s.agentRestoredAt.IsZero() && now.Sub(s.agentRestoredAt) < claudeRestoreGrace {
		return false
	}
	s.claudeAbsentTicks++
	if s.claudeAbsentTicks < claudeClearAfterAbsentTicks {
		return false
	}
	s.noteHeldSwitchAbsentLocked()
	if s.claudeFailoverPendingLocked() && (s.claudeFO.restoreHeld || s.claudeAbsentTicks < claudeLatchedAbsentTicks) {
		return false
	}
	s.endClaudeServeLaunchLocked(now)
	s.noteClaudeExitedLocked(now)
	s.noteAPIKeyClaudeExitedLocked(now)
	if s.agentOrigin != agentOriginDetected {
		return false
	}
	s.Agent = ""
	s.AgentSessionID = ""
	s.agentArgs = nil
	s.agentConfigDir = ""
	s.agentModel = ""
	s.agentUltracode = false
	s.agentSkipPermsEnv = false
	s.agentBusy = false
	s.agentContinued = false
	s.agentBootID = ""
	s.agentOrigin = ""
	s.claudeAbsentTicks = 0
	return true
}

func (s *Session) noteClaudeArgsLocked(args []string) bool {
	changed := false
	if !slices.Equal(s.agentArgs, args) {
		s.agentArgs = append([]string(nil), args...)
		changed = true
	}
	if s.agentModel != "" && !claudeArgsHaveModel(args) {
		s.agentModel = ""
		changed = true
	}
	if s.agentUltracode && !claudeArgsHaveServeSettings(args) {
		s.agentUltracode = false
		changed = true
	}
	return changed
}

func claudeRebindable(bound, probed string) bool {
	store := ActiveClaudeAccountStore()
	if _, err := store.Get(probed); err != nil {
		return false
	}
	return !slices.Contains(store.sameEmailIDs(bound), probed)
}

func (s *Session) noteClaudeRebindLocked(bound, probed string, rebindable, transcriptOK bool) bool {
	if !rebindable || s.ClaudeAccount != bound || s.claudeFO.running {
		s.claudeRebindTo, s.claudeRebindSeen = "", 0
		return false
	}
	if s.claudeRebindTo != probed {
		s.claudeRebindTo, s.claudeRebindSeen = probed, 0
	}
	s.claudeRebindSeen++
	if s.claudeRebindSeen < claudeRebindProbes {
		return false
	}
	if s.claudeServeLaunchHoldsLocked(bound, probed, transcriptOK) {
		s.claudeRebindTo, s.claudeRebindSeen = "", 0
		return false
	}
	log.Printf("[terminal/claude-adopt] session %s: claude runs on account %s, was bound to %s", s.ID, probed, bound)
	s.ClaudeAccount = probed
	if !transcriptOK {
		s.claudeFO.confirmedAt = time.Time{}
	}
	s.claudeRebindTo, s.claudeRebindSeen = "", 0
	s.restartClaudeEpisodeLocked()
	s.armClaudeLimitRecheckLocked(claudeFailoverNow(), "rebind recheck")
	return true
}

type claudeServeLaunch struct {
	account    string
	at         time.Time
	relaunched bool
	failed     bool
	kept       bool
}

func (l claudeServeLaunch) outcome() string {
	switch {
	case !l.relaunched:
		return "no relaunch ran"
	case l.failed:
		return "the relaunch failed"
	}
	return "the relaunch ran"
}

func (s *Session) NoteAgentLaunchPending() {
	s.snapshotMu.Lock()
	s.agentLaunchAt = claudeFailoverNow()
	s.snapshotMu.Unlock()
}

func (s *Session) AgentLaunchPendingAt() time.Time {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.agentLaunchAt
}

func (s *Session) agentLaunchGraceLocked(now time.Time) bool {
	if s.agentLaunchAt.IsZero() {
		return false
	}
	if now.Sub(s.agentLaunchAt) < claudeServeLaunchWindow {
		return true
	}
	s.agentLaunchAt = time.Time{}
	return false
}

func (s *Session) NoteClaudeServeLaunch(account string) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if account == "" || s.Agent != claudeAgentID || s.ClaudeAccount != account {
		return
	}
	s.claudeLaunch = claudeServeLaunch{account: account, at: claudeFailoverNow()}
}

func (s *Session) ClaudeServeLaunchAccount() string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.claudeLaunch.account
}

func (s *Session) disarmClaudeServeLaunchLocked(probed, bound string) {
	if probed == bound {
		s.claudeLaunch = claudeServeLaunch{}
	}
}

func (s *Session) endClaudeServeLaunchLocked(now time.Time) {
	if now.Sub(s.claudeLaunch.at) >= claudeRestoreGrace {
		s.claudeLaunch = claudeServeLaunch{}
	}
}

func (s *Session) claudeServeLaunchHoldsLocked(bound, probed string, resumable bool) bool {
	l := &s.claudeLaunch
	if l.account == "" || l.account != bound {
		return false
	}
	if !l.relaunched && claudeFailoverNow().Sub(l.at) <= claudeServeLaunchWindow {
		if resumable && s.claudeFO.hold.target == "" {
			l.relaunched = true
			s.claudeFO.running = true
			s.goClaudeBg(func() { s.relaunchClaudeOnBound(bound, probed) })
		}
		return true
	}
	if !l.kept {
		l.kept = true
		log.Printf("[terminal/claude-adopt] session %s: claude runs on account %s, the launch line was typed for %s (%s): the session stays bound to %s, no further relaunch", s.ID, probed, bound, l.outcome(), bound)
	}
	return true
}

func (s *Session) relaunchClaudeOnBound(bound, probed string) {
	relaunched := false
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[terminal/claude-adopt] session %s: internal error in the relaunch on %s: %v", s.ID, bound, r)
		}
		s.snapshotMu.Lock()
		s.claudeLaunch.failed = !relaunched
		s.endClaudeFailoverLocked(relaunched)
		s.snapshotMu.Unlock()
	}()
	log.Printf("[terminal/claude-adopt] session %s: claude runs on account %s but the launch line was typed for %s: ending that claude and relaunching it on %s, once", s.ID, probed, bound, bound)
	if err := s.execClaudeRelaunchOnBound(bound, probed); err != nil {
		log.Printf("[terminal/claude-adopt] session %s: the relaunch on %s failed: %v", s.ID, bound, err)
		return
	}
	relaunched = true
}

func (s *Session) execClaudeRelaunchOnBound(bound, probed string) error {
	sid, shellPref, _, err := s.claudeSwitchSnapshot(bound)
	if err != nil {
		return err
	}
	if _, err := s.claudeBoundAccount(bound); err != nil {
		return err
	}
	next, settings, err := validateClaudeSwitchTarget(bound, "")
	if err != nil {
		return err
	}
	stop := &claudeLimitStop{from: probed, to: bound, manual: true}
	return s.execClaudeSwitchFor(next, sid, shellPref, settings.ContinuePrompt, true, stop)
}

func (s *Session) noteClaudeTakeLocked(probed string) bool {
	if s.ClaudeAccount != "" || probed == "" {
		return false
	}
	s.ClaudeAccount = probed
	if probed == DefaultClaudeAccountID {
		return true
	}
	if !s.claudeFO.running {
		s.restartClaudeEpisodeLocked()
	}
	s.armClaudeLimitRecheckLocked(claudeFailoverNow(), "unbound take recheck")
	return true
}

func (s *Session) noteHeldSwitchProbeLocked(probed string, probeErr error, probePid int, now time.Time) bool {
	h := &s.claudeFO.hold
	if h.target == "" || s.claudeFO.running {
		return false
	}
	if probed == "" {
		return s.noteHeldSwitchNoAccountLocked(probeErr, probePid)
	}
	if claudeHoldProbeSame(h, probePid) {
		return false
	}
	cur := s.effectiveClaudeAccountLocked()
	switch probed {
	case cur:
		return false
	case h.target:
		log.Printf("[terminal/claude-failover] session %s: held switch done: claude was relaunched on %s by hand", s.ID, probed)
		s.commitClaudeSwitchLocked(cur, probed, now, true, nil)
		return true
	}
	if !claudeHoldProbeIsNew(h, probePid) {
		return false
	}
	log.Printf("[terminal/claude-failover] session %s: the held switch to %s is cancelled: claude was relaunched on account %s by hand", s.ID, h.target, probed)
	s.claudeFO.stopHeldForceTimerLocked()
	*h = claudeSwitchHold{}
	s.claudeFO.forceDraft = ""
	s.claudeFO.lastDeferral = ""
	return false
}

func claudeHoldProbeSame(h *claudeSwitchHold, probePid int) bool {
	return h.pid > 0 && probePid > 0 && probePid == h.pid
}

func claudeHoldProbeIsNew(h *claudeSwitchHold, probePid int) bool {
	return (h.pid > 0 && probePid > 0 && probePid != h.pid) || (h.pid == 0 && h.goneSeen)
}

func (s *Session) noteHeldSwitchNoAccountLocked(probeErr error, probePid int) bool {
	h := &s.claudeFO.hold
	if probeErr != nil {
		if !s.claudeFO.storeErrLogged {
			s.claudeFO.storeErrLogged = true
			log.Printf("[terminal/claude-failover] session %s: the held switch to %s stays: the account store cannot be read (%v)", s.ID, h.target, probeErr)
		}
		return false
	}
	if !claudeHoldProbeIsNew(h, probePid) {
		return false
	}
	log.Printf("[terminal/claude-failover] session %s: the held switch to %s is cancelled: claude was relaunched by hand on a login outside the account store", s.ID, h.target)
	s.claudeFO.stopHeldForceTimerLocked()
	*h = claudeSwitchHold{}
	s.claudeFO.forceDraft = ""
	s.claudeFO.lastDeferral = ""
	return false
}

const restorableClaudeExited = "claude exited"

type ClaudeExitedInfo struct {
	At             time.Time `json:"at"`
	ConversationID string    `json:"conversationId"`
	Reason         string    `json:"reason,omitempty"`
}

type claudeExitedRecord struct {
	at             time.Time
	conversationID string
	args           []string
	configDir      string
	reason         string
}

func (s *Session) noteClaudeExitedLocked(now time.Time) {
	s.operatorDraftPending = false
	s.resumeNudgeGen++
	if s.claudeExited != nil || !ValidAgentSessionID(s.AgentSessionID) {
		return
	}
	s.claudeExited = &claudeExitedRecord{
		at:             now,
		conversationID: s.AgentSessionID,
		args:           append([]string(nil), s.agentArgs...),
		configDir:      s.agentConfigDir,
	}
	s.dirty = true
	if reason := s.takeSavedClaudeExitLocked(); reason != "" {
		log.Printf("[terminal/claude-adopt] session %s: claude had exited before the reexec — the shell stays; Restore resumes the conversation", s.ID)
		logClaudeAutoRestartSkip(s.ID, reason)
		return
	}
	log.Printf("[terminal/claude-adopt] session %s: claude exited — the shell stays; Restore resumes the conversation", s.ID)
}

func (s *Session) ClaudeExitedSnapshot() (info ClaudeExitedInfo, ok bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.claudeExited == nil {
		return ClaudeExitedInfo{}, false
	}
	return ClaudeExitedInfo{At: s.claudeExited.at, ConversationID: s.claudeExited.conversationID, Reason: s.claudeExited.reason}, true
}

func (s *Session) SetClaudeExitedForTest(at time.Time, conversationID string) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if at.IsZero() {
		s.claudeExited = nil
		return
	}
	s.claudeExited = &claudeExitedRecord{at: at, conversationID: conversationID}
}

func (s *Session) SetClaudeExitedReasonForTest(reason string) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.claudeExited != nil {
		s.claudeExited.reason = reason
	}
}

func (s *Session) clearClaudeExited() {
	s.snapshotMu.Lock()
	if s.claudeExited != nil {
		s.dirty = true
	}
	s.claudeExited = nil
	s.snapshotMu.Unlock()
}

func (s *Session) RestorableReason() string {
	if s.Hibernated() {
		return ""
	}
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	switch {
	case s.Agent != "" && s.dormant:
		return "dormant"
	case s.claudeExited != nil && !s.dormant:
		return restorableClaudeExited
	}
	return ""
}

func (s *Session) resumeClaudeExited(caller string) error {
	return s.resumeClaudeExitedMode(caller, false)
}

func (s *Session) resumeClaudeExitedMode(caller string, holdWhenLimited bool) error {
	s.snapshotMu.Lock()
	ex := s.claudeExited
	s.snapshotMu.Unlock()
	if ex == nil {
		return nil
	}
	if claudeLiveAgentFresh(s) == claudeAgentID {
		s.clearClaudeExited()
		return nil
	}
	release := acquireAgentRespawnSlot()
	defer release()
	if err := s.checkShellInference(claudeAgentID); err != nil {
		log.Printf("[terminal] session %s: resume of claude refused — %v", s.ID, err)
		s.setAgentResumed(false)
		return err
	}
	s.snapshotMu.Lock()
	if s.Agent == "" {
		s.Agent, s.agentOrigin = claudeAgentID, agentOriginDetected
	}
	s.AgentSessionID, s.agentArgs, s.agentConfigDir = ex.conversationID, append([]string(nil), ex.args...), ex.configDir
	s.agentBusy, s.agentContinued = false, false
	s.claudeExited = nil
	s.claudeARSaved, s.claudeARSavedLive = nil, false
	s.snapshotMu.Unlock()
	s.abortOpenShellInput()
	s.injectAgentRestoreMode("claude-exited restore ("+caller+")", holdWhenLimited)
	s.flushManifestNow()
	if r := s.AgentResumed(); r != nil && !*r {
		return errors.New("claude resume line not typed")
	}
	return nil
}

func (s *Session) claudeFailoverPendingLocked() bool {
	return s.claudeFO.running || s.claudeFO.restoreHeld || s.claudeFO.hold.target != "" || (s.quotaKind == QuotaTokensExhausted && ValidAgentSessionID(s.AgentSessionID))
}

func claudeAccountForProbeDir(configDir string) string {
	id, _ := claudeAccountForProbe(configDir)
	return id
}

func claudeAccountForProbe(configDir string) (id string, err error) {
	if configDir == "" {
		return DefaultClaudeAccountID, nil
	}
	store := ActiveClaudeAccountStore()
	id = filepath.Base(configDir)
	if filepath.Dir(configDir) != filepath.Clean(store.accountsRoot) || !ValidClaudeAccountID(id) {
		return "", nil
	}
	if _, gerr := store.Get(id); gerr != nil {
		if errors.Is(gerr, ErrClaudeAccountNotFound) {
			return "", nil
		}
		return "", gerr
	}
	return id, nil
}

func (s *Session) claudeLaunchForRestore(ag Agent) (claudeLaunch, bool) {
	l, ok := s.claudeLaunchSnapshot(ag)
	l.args = s.claudeArgsEnsured(l.args)
	return l, ok
}

func (s *Session) claudeLaunchSnapshot(ag Agent) (claudeLaunch, bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if ag.ID != claudeAgentID || s.Agent != claudeAgentID {
		return claudeLaunch{}, false
	}
	if s.agentOrigin != agentOriginDetected && len(s.agentArgs) == 0 && !s.agentBusy && s.agentConfigDir == "" {
		return claudeLaunch{}, false
	}
	return claudeLaunch{
		args:      append([]string(nil), s.agentArgs...),
		configDir: s.agentConfigDir,
		busy:      s.agentBusy && !s.agentContinued,
	}, true
}

func (s *Session) adoptedClaudeRestore(ag Agent, id string, l claudeLaunch) (string, error) {
	cmd, err := s.adoptedClaudeCommand(ag, id, l)
	if err != nil {
		return "", err
	}
	if l.fresh || !ValidAgentSessionID(id) {
		return cmd, nil
	}
	return s.guardResumeText(ag, id, cmd), nil
}

func (s *Session) paneRunsFish() bool {
	if runtime.GOOS == "windows" || s.Governed() {
		return false
	}
	f, _ := s.PromptShellFamily("")
	return f == ShellFish
}

func (s *Session) guardResumeText(ag Agent, id, cmd string) string {
	if s.paneRunsFish() {
		return cmd
	}
	return guardClaudeResume(ag, RunningShellFamily(s.ShellPref, runtime.GOOS), id, cmd)
}

func (s *Session) adoptedClaudeCommand(ag Agent, id string, l claudeLaunch) (string, error) {
	if s.ClaudeAccountSnapshot() != "" {
		l.configDir = ""
	} else if l.configDir != "" {
		store := ActiveClaudeAccountStore()
		if a, err := store.Get(claudeAccountForProbeDir(l.configDir)); err == nil {
			l.budget = store.AgentBudget(a)
		}
	}
	if n := s.WindowAgentBudget(); n > 0 {
		l.budget = n
	}
	if !l.fresh {
		l.args = withClaudePermissionMode(l.args, s.claudeResumeMode(s.defaultClaudeDir(), id))
	}
	return buildClaudeCommand(ag, RunningShellFamily(s.ShellPref, runtime.GOOS), id, l), nil
}

var beginClaudeAdoptPass = func() func() { return func() {} }

func (h *Hub) adoptClaudeSessions() bool {
	if h.adoptHalt.Load() {
		return false
	}
	defer beginClaudeAdoptPass()()
	root, home := h.claudeAdoptDirs()
	sessions := h.claudeAdoptSessions()

	changed, ok := h.probeClaudeSessions(sessions, root, home)
	if !ok || len(changed) == 0 {
		return false
	}
	if h.st == nil {
		return true
	}
	if err := h.writeManifest(); err != nil {
		log.Printf("[terminal/claude-adopt] writeManifest: %v", err)
		for _, s := range changed {
			s.snapshotMu.Lock()
			s.dirty = true
			s.snapshotMu.Unlock()
		}
	}
	return true
}

func (h *Hub) claudeAdoptDirs() (root, home string) {
	root = h.claudeProcRoot
	if root == "" {
		root = "/proc"
	}
	home = h.claudeHome
	if home == "" {
		home = defaultClaudeProbeHome()
	}
	return root, home
}

func defaultClaudeProbeHome() string {
	home := homeDir()
	hostguard.Check(filepath.Join(home, ".claude"))
	return home
}

func (h *Hub) claudeAdoptSessions() []*Session {
	h.mu.RLock()
	sessions := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.RUnlock()
	return sessions
}

func (h *Hub) probeClaudeSessions(sessions []*Session, root, home string) (changed []*Session, ok bool) {
	now := time.Now()
	for _, s := range sessions {
		if s.isDormant() {
			continue
		}
		p := probeClaudeSession(s, root, home)
		if h.adoptHalt.Load() {
			return nil, false
		}
		if s.applyClaudeProbe(p, now) {
			changed = append(changed, s)
		}
		s.healOperatorText()
	}
	return changed, true
}
