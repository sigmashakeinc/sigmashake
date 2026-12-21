package terminal

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	APIFallbackReasonNotHybrid  = "provider_not_hybrid"
	APIFallbackReasonSettingOff = "setting_off"
	APIFallbackReasonGlobalOff  = HybridReasonGlobalOff
	APIFallbackReasonNoAPIKey   = HybridReasonNoAPIKey
	APIFallbackReasonBudget     = HybridReasonBudget
)

func apiFallbackAllowed(ctx context.Context, s InferenceSettings) (bool, string) {
	switch {
	case s.Provider != ProviderHybrid:
		return false, APIFallbackReasonNotHybrid
	case !s.APIFallbackEnabled():
		return false, APIFallbackReasonSettingOff
	}
	if ok, reason := hybridDecisionCreds(ctx, s, true); !ok {
		return false, reason
	}
	return true, ""
}

func APIFallbackAllowed(ctx context.Context) (bool, string) {
	return apiFallbackAllowed(ctx, LoadInferenceSettings())
}

const (
	claudeAPIFallbackDwell = 2 * time.Minute
	claudeAPIFallbackGap   = 10 * time.Minute
	claudeAPIFallbackRetry = time.Minute

	claudeAPIFallbackMaxTries = 10
)

type claudeAPIFallbackState struct {
	active      bool
	running     bool
	engagedAt   time.Time
	backAt      time.Time
	retryAt     time.Time
	backAccount string
	gen         uint64
	tries       int
}

func (f *claudeAPIFallbackState) fillInfo(info *ClaudeFailoverInfo) {
	if f.active {
		info.APIFallback, info.APIFallbackAt = true, f.engagedAt
	}
	if !f.backAt.IsZero() {
		info.APIBackAt, info.APIBackAccount = f.backAt, f.backAccount
	}
}

func (s *Session) apiFallbackActive() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.apiFB.active
}

var claudeAPIFallbackExit = func(s *Session, stop *claudeLimitStop, forced bool, route claudeExitRoute) error {
	defer s.holdClientInput()()
	skip, err := s.claudeExitKeysGuard(forced)
	if err != nil || skip {
		return err
	}
	if stop != nil && !stop.subagents {
		stop.subagents = claudeSubagentsNow(s)
	}
	return s.exitClaudeTUIRoute(forced, stop, route)
}

func (s *Session) respawnClaudeForInference(exit func() error) error {
	return s.respawnClaudeForInferenceStep(exit, nil)
}

func (s *Session) respawnClaudeForInferenceStep(exit, beforeSpawn func() error) error {
	s.ensureLiveMu.Lock()
	defer s.ensureLiveMu.Unlock()
	return s.respawnClaudeForInferenceStepHeld(exit, beforeSpawn)
}

func (s *Session) respawnClaudeForInferenceStepHeld(exit, beforeSpawn func() error) error {
	sm := resolveHibernateSeams()
	if err := s.closeClaudePaneLocked(sm, exit); err != nil {
		return err
	}
	if beforeSpawn != nil {
		if err := beforeSpawn(); err != nil {
			s.setRespawnKeepClients(false)
			return err
		}
	}
	err := s.ensureLiveHeld("inference respawn")
	s.setRespawnKeepClients(false)
	return err
}

func (s *Session) closeClaudePaneLocked(sm HibernateSeams, exit func() error) error {
	s.mu.Lock()
	live := s.pty != nil && !s.killed
	s.mu.Unlock()
	if !live || s.isDormant() {
		return errors.New("the pane has no running process")
	}
	reap := sm.SnapshotTree(s)
	if err := exit(); err != nil {
		return err
	}
	if sm.LiveAgent(s) == claudeAgentID {
		return ErrClaudeNotExited
	}
	s.hibernateMarkIdle()
	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	if pty == nil {
		return errors.New("the pane has no running process")
	}
	s.setRespawnKeepClients(true)
	_ = pty.Close()
	if !s.waitDormant(sm) {
		s.setRespawnKeepClients(false)
		return errors.New("the PTY did not close in time")
	}
	reap()
	s.flushManifestNow()
	return nil
}

func (s *Session) claimAPIFallbackEngage(now time.Time) bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	f := &s.apiFB
	if f.active || f.running || s.dormant {
		return false
	}
	for _, at := range []time.Time{f.engagedAt, f.backAt} {
		if !at.IsZero() && now.Sub(at) < claudeAPIFallbackGap {
			return false
		}
	}
	f.running = true
	return true
}

func (s *Session) endAPIFallbackRun() {
	s.snapshotMu.Lock()
	s.apiFB.running = false
	s.snapshotMu.Unlock()
}

func apiFallbackKeyReady() bool {
	env, _, err := applyInferenceEnvFor(nil, claudeAgentID, true)
	if err != nil {
		return false
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") && len(kv) > len("ANTHROPIC_API_KEY=") {
			return true
		}
	}
	return false
}

const apiFallbackKeyRejectedNotice = "The API fallback did not start. Claude Code in this account already answered No for this API key, so it would stay on the subscription. Change that answer in Claude Code, or use another account."

type claudeKeyAnswersDoc struct {
	Responses struct {
		Rejected []string `json:"rejected"`
	} `json:"customApiKeyResponses"`
}

func claudeAPIKeyRejectedAt(path, key string) bool {
	if path == "" || key == "" {
		return false
	}
	var doc claudeKeyAnswersDoc
	if readClaudeJSONFile(path, &doc) != nil {
		return false
	}
	tail := apiKeyTailOf(key)
	for _, r := range doc.Responses.Rejected {
		if r == tail {
			return true
		}
	}
	return false
}

func (s *Session) claudeAPIKeyRejected(store *ClaudeAccountStore, account string, pick *Credential) bool {
	if pick == nil || pick.Kind != CredKindAnthropic || pick.APIKey == "" {
		return false
	}
	return claudeAPIKeyRejectedAt(s.claudeAnswersPath(store, account), pick.APIKey)
}

func (s *Session) claudeAnswersPath(store *ClaudeAccountStore, account string) string {
	s.snapshotMu.Lock()
	ownDir, dir := s.ClaudeAccount == "" && s.agentConfigDir != "", s.agentConfigDir
	s.snapshotMu.Unlock()
	if ownDir {
		return filepath.Join(dir, ".claude.json")
	}
	path, _ := claudeTrustJSONPath(store, account)
	return path
}

func (s *Session) noteAPIFallbackRefused(notice string, now time.Time) {
	s.snapshotMu.Lock()
	s.claudeFO.info.LastFailure, s.claudeFO.info.FailedAt = notice, now
	s.snapshotMu.Unlock()
}

func (s *Session) tryClaudeAPIFallback(store *ClaudeAccountStore, current string, proved bool, now time.Time) bool {
	if !s.claimAPIFallbackEngage(now) {
		return false
	}
	defer s.endAPIFallbackRun()
	allowed, reason := APIFallbackAllowed(context.Background())
	if !allowed {
		log.Printf("[terminal/claude-failover] session %s: every account is limited; the API fallback is not used (%s)", s.ID, reason)
		return false
	}
	if !apiFallbackKeyReady() {
		log.Printf("[terminal/claude-failover] session %s: every account is limited; the API fallback is not used (the API key is not available for a new pane)", s.ID)
		return false
	}
	pick, _ := newBudgetGate(context.Background()).selectFor(LoadInferenceSettings(), true)
	if pick == nil {
		log.Printf("[terminal/claude-failover] session %s: every account is limited; the API fallback is not used (no paid credential is usable)", s.ID)
		return false
	}
	if s.claudeAPIKeyRejected(store, current, pick) {
		s.noteAPIFallbackRefused(apiFallbackKeyRejectedNotice, now)
		log.Printf("[terminal/claude-failover] session %s: every account is limited; the API fallback is not used (Claude Code in account %q already rejected the API key)", s.ID, current)
		return false
	}
	s.setClaudeSwitching(true)
	defer s.setClaudeSwitching(false)
	stop, forced, _ := s.planClaudeLimitStop(store, current, current, proved, now)
	s.snapshotMu.Lock()
	prior, gen := s.apiUsage, s.apiFB.gen
	s.apiUsage = true
	s.credSw.override = pick.ID
	s.apiFB.active = true
	s.apiFB.engagedAt = now
	s.apiFB.backAt, s.apiFB.backAccount = time.Time{}, ""
	s.dirty = true
	s.snapshotMu.Unlock()
	err := s.respawnClaudeForInference(func() error {
		return claudeAPIFallbackExit(s, stop, forced, claudeExitLimit)
	})
	if err != nil {
		s.rollbackAPIFallback(prior, gen)
		log.Printf("[terminal/claude-failover] session %s: every account is limited; the API fallback relaunch failed: %v", s.ID, err)
		return false
	}
	s.armClaudeLimitContinueInPlace(now)
	log.Printf("[terminal/claude-failover] session %s: every account is limited (5-hour or weekly limit); relaunched on the API key within the budget, the same conversation resumes", s.ID)
	return true
}

func (s *Session) rollbackAPIFallback(prior bool, gen uint64) {
	s.snapshotMu.Lock()
	if s.apiFB.gen == gen {
		s.apiUsage = prior
	}
	s.apiFB.active = false
	s.credSw.override = ""
	s.dirty = true
	dormant := s.dormant
	owed := s.claudeFO.debtOwedLocked()
	s.snapshotMu.Unlock()
	if dormant {
		if err := s.EnsureLiveFrom("inference respawn rollback"); err != nil {
			s.endClients()
			log.Printf("[terminal/claude-failover] session %s: the pane could not be restarted after the API fallback failed: %v", s.ID, err)
		} else if owed {
			s.armClaudeLimitContinue(claudeFailoverNow())
		}
	}
}

func (s *Session) apiFallbackBackDue(now time.Time) bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	f := &s.apiFB
	if !f.active || f.running || s.claudeFO.running || s.dormant || s.Agent != claudeAgentID {
		return false
	}
	if now.Sub(f.engagedAt) < claudeAPIFallbackDwell || now.Before(f.retryAt) {
		return false
	}
	f.running = true
	s.claudeFO.running = true
	return true
}

func (s *Session) endAPIFallbackBackRun() {
	s.snapshotMu.Lock()
	s.apiFB.running = false
	s.claudeFO.running = false
	s.snapshotMu.Unlock()
}

func (s *Session) apiFallbackRunning() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.apiFB.running
}

func (s *Session) dropAPIFallbackForSwitch() (restore func()) {
	s.snapshotMu.Lock()
	active, gen, prior := s.apiFB.active, s.apiFB.gen, s.apiUsage
	accepted, acceptedPid, spawnAt := s.apiKeyAccepted, s.apiKeyPid, s.apiSpawnAt
	s.snapshotMu.Unlock()
	if !active {
		return func() {}
	}
	s.SetAPIUsage(false)
	return func() {
		s.snapshotMu.Lock()
		defer s.snapshotMu.Unlock()
		if s.apiFB.gen != gen+1 {
			return
		}
		s.apiUsage, s.apiFB.active = prior, true
		if accepted && s.apiSpawnAt.Equal(spawnAt) {
			s.apiKeyAccepted, s.apiKeyPid = true, acceptedPid
		}
		s.dirty = true
	}
}

func (s *Session) apiFallbackAccountUsable(now time.Time) bool {
	store := ActiveClaudeAccountStore()
	cands, err := store.Candidates("")
	if err != nil {
		return false
	}
	var load map[string]int
	perMax := 0
	if s.hub != nil {
		load = s.hub.ClaudeAccountLoad()
	}
	if settings, err := store.Settings(); err == nil {
		perMax = settings.Rebalance.PerAccountMax
	}
	_, _, usable := pickClaudeNext(store, cands, now, nil, "", load, perMax, nil)
	return usable
}

func (s *Session) maybeEndClaudeAPIFallback(now time.Time) {
	if !s.apiFallbackBackDue(now) {
		return
	}
	s.goClaudeBg(func() { s.endClaudeAPIFallback(now) })
}

func (s *Session) endClaudeAPIFallback(now time.Time) {
	defer s.endAPIFallbackBackRun()
	if !s.apiFallbackAccountUsable(now) {
		return
	}
	s.setClaudeSwitching(true)
	defer s.setClaudeSwitching(false)
	s.snapshotMu.Lock()
	gen := s.apiFB.gen
	owed := s.claudeFO.debtOwedLocked()
	s.apiUsage = false
	s.apiFB.active = false
	s.claudeFO.cooldownUntil = claudeFailoverNow().Add(claudeFailoverCooldown)
	s.dirty = true
	s.snapshotMu.Unlock()
	err := s.respawnClaudeForInference(func() error {
		return claudeAPIFallbackExit(s, nil, false, claudeExitPlain)
	})
	if err != nil {
		s.failAPIFallbackBack(now, gen, err)
		return
	}
	if owed {
		s.armClaudeLimitContinueInPlace(now)
	}
	s.snapshotMu.Lock()
	s.apiFB.backAt, s.apiFB.backAccount = now, s.effectiveClaudeAccountLocked()
	s.apiFB.tries = 0
	s.claudeFO.cooldownUntil = claudeFailoverNow().Add(claudeFailoverCooldown)
	s.snapshotMu.Unlock()
	log.Printf("[terminal/claude-failover] session %s: an account is available again; relaunched on the subscription account, the same conversation resumes", s.ID)
}

func (s *Session) failAPIFallbackBack(now time.Time, gen uint64, err error) {
	s.snapshotMu.Lock()
	dormant := s.dormant
	owed := s.claudeFO.debtOwedLocked()
	if !dormant && s.apiFB.gen == gen {
		s.apiUsage = true
		s.apiFB.active = true
		s.apiFB.tries++
		wait := claudeAPIFallbackRetry
		if s.apiFB.tries >= claudeAPIFallbackMaxTries {
			wait = claudeAPIFallbackGap
		}
		s.apiFB.retryAt = now.Add(wait)
		s.dirty = true
	}
	s.snapshotMu.Unlock()
	if dormant {
		if e := s.EnsureLiveFrom("inference respawn rollback"); e != nil {
			s.endClients()
			log.Printf("[terminal/claude-failover] session %s: the pane could not be restarted on the subscription account: %v", s.ID, e)
		} else if owed {
			s.armClaudeLimitContinueInPlace(now)
		}
	}
	log.Printf("[terminal/claude-failover] session %s: an account is available again; the switch back from the API did not run yet: %v", s.ID, err)
}

func (s *Session) revalidateAPIFallback() bool {
	s.snapshotMu.Lock()
	active := s.apiFB.active
	s.snapshotMu.Unlock()
	if !active {
		return false
	}
	if ok, _ := APIFallbackAllowed(context.Background()); ok {
		return true
	}
	s.snapshotMu.Lock()
	s.apiUsage = false
	s.apiFB.active = false
	s.apiFB.gen++
	s.dirty = true
	s.snapshotMu.Unlock()
	log.Printf("[terminal/claude-failover] session %s: the API fallback is no longer allowed; the window goes back to the subscription", s.ID)
	return false
}

func (s *Session) shellCarriesAPIKey() bool {
	sh := s.shellInference()
	if sh == (inferenceShell{}) {
		return false
	}
	if sh.unknown {
		return true
	}
	if sh.backend == APIBackendAnthropic {
		return true
	}
	set, _ := pinViewFor(LoadInferenceSettings(), sh)
	set.Provider = ProviderAPIKey
	return sh.sig == (inferenceState{settings: set}).sig()
}

func (s *Session) claudeLineWithoutAPIEnv(line string) string {
	s.revalidateAPIFallback()
	set := LoadInferenceSettings()
	if set.Provider != ProviderHybrid || !s.shellCarriesAPIKey() {
		return line
	}
	st, err := currentInferenceStateFor(s.APIUsageSnapshot())
	if err != nil || st.settings.Provider == ProviderAPIKey {
		return line
	}
	names := claudeSubscriptionDrop()
	if s.shellInference().unknown {
		names = vertexShellDrop()
	}
	return stripClaudeEnv(RunningShellFamily(s.ShellPref, runtime.GOOS), line, names)
}

func (s *Session) apiEnvStripReserve(ag Agent) int {
	if ag.ID != claudeAgentID || LoadInferenceSettings().Provider != ProviderHybrid || !s.shellCarriesAPIKey() {
		return 0
	}
	names := claudeSubscriptionDrop()
	if s.shellInference().unknown {
		names = vertexShellDrop()
	}
	return len(stripClaudeEnv(RunningShellFamily(s.ShellPref, runtime.GOOS), "", names))
}

func stripClaudeAPIEnv(f ShellFamily, line string) string {
	return stripClaudeEnv(f, line, claudeSubscriptionDrop())
}

func stripClaudeEnv(f ShellFamily, line string, names []string) string {
	if f == ShellPowerShell {
		var b strings.Builder
		for _, name := range names {
			b.WriteString("Remove-Item Env:" + name + " -ErrorAction SilentlyContinue; ")
		}
		return b.String() + line
	}
	var b strings.Builder
	b.WriteString("env")
	for _, name := range names {
		b.WriteString(" -u " + name)
	}
	b.WriteByte(' ')
	const guard = "(t=$(date +%s); "
	if rest, ok := strings.CutPrefix(line, guard); ok {
		return guard + b.String() + rest
	}
	return b.String() + line
}
