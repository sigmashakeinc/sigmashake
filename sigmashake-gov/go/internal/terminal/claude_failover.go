package terminal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/ccusage"
)

const claudeAgentID = "claude"

func IsClaudeSession(agent, liveAgent string) bool {
	return agent == claudeAgentID || liveAgent == claudeAgentID
}

const (
	claudeFailoverCooldown   = 30 * time.Second
	quotaRearmAfter          = 2 * claudeFailoverCooldown
	claudeFailoverEpisodeGap = 15 * time.Minute
	claudeExhaustedFallback  = 5 * time.Hour
	claudeTranscriptTailMax  = 64 << 10
	claudeTranscriptSlack    = 2 * time.Minute

	claudeTranscriptRetryWindow = 3 * time.Second
	claudeTranscriptRetryStep   = 500 * time.Millisecond

	claudeInterruptAttempts = 3
	claudeInterruptSpacing  = 400 * time.Millisecond
	claudeExitRechecks      = 3
	claudeBlindInterrupts   = 2
	claudeBlindWait         = 1500 * time.Millisecond
	claudeExitRounds        = 2
	claudeExitSubmitDelay   = 200 * time.Millisecond
	claudeSlowExitRechecks  = 12

	claudeFailoverRetryAfter = quotaRearmAfter
	claudeFailoverMaxRetries = 3
	claudeFailoverRearmAfter = 10 * time.Minute
	claudeFailoverRearmFloor = time.Hour

	claudeFailoverWaitRecheck      = 30 * time.Second
	claudeBelowLimitUtil           = 95.0
	claudeLimitContinuePrompt      = "continue - the account was switched after a usage limit. Re-run every agent or background task that stopped because of the limit, then go on."
	claudeSwitchStopContinuePrompt = "continue - the account was switched and this switch stopped your background tasks. Re-run every background shell or agent task that it stopped, if it is still needed, then go on."
	claudeLimitResetContinuePrompt = "continue - the usage limit has reset. Re-run every agent or background task that stopped because of the limit, then go on."
	claudeLimitContinueWindow      = 30 * time.Minute
	claudeContinueQuiet            = 20 * time.Second
	claudeContinueEchoTries        = 4
	claudeContinueMaxTries         = 3
	claudeContinueDoneTTL          = time.Hour
	claudeWaitBackground           = "waiting: background task"
)

var (
	ErrClaudeAccountAgent       = errors.New("terminal: a claude account can only be bound to a claude session")
	ErrResumeSessionInvalid     = errors.New("terminal: the conversation id to resume is not a valid UUID")
	ErrClaudeSwitchNotClaude    = errors.New("terminal: session is not a Claude Code session")
	ErrClaudeSwitchNoSession    = errors.New("terminal: session has no resumable Claude conversation id")
	ErrClaudeSwitchDisabled     = errors.New("terminal: claude account is disabled")
	ErrClaudeSwitchSignedOut    = errors.New("terminal: claude account is not signed in")
	ErrClaudeSwitchSame         = errors.New("terminal: session already runs on that claude account")
	ErrClaudeSwitchBusy         = errors.New("terminal: a claude account switch is already in progress for this session")
	ErrClaudeNotExited          = errors.New("terminal: the running claude process did not exit")
	ErrClaudeSwitchWrongAccount = errors.New("terminal: the relaunched claude does not run on the target account")
	ErrClaudeBusy               = errors.New("terminal: claude is working (tool or background task); an automatic switch does not interrupt it")
)

func claudeAutoBusy(s *Session) bool {
	busy, _ := claudeAutoBusyDetail(s)
	return busy
}

func claudeAutoBusyDetail(s *Session) (busy, waiting bool) {
	if hs, ok := claudeHookUsable(s); ok && claudeHookKnowsTurn(hs) {
		if claudeHookBusyNow(hs) {
			if claudeHookTurnStuck(hs, claudeSessionStateFresh(s)) && claudeHookIdleOverrules(s) {
				return claudeHookIdleDetail(s)
			}
			_, waiting = claudeAutoBusyDetailScreen(s)
			return true, waiting
		}
		return claudeHookIdleDetail(s)
	}
	return claudeAutoBusyDetailScreen(s)
}

func claudeAutoBusyDetailScreen(s *Session) (busy, waiting bool) {
	p := claudeSessionStateFresh(s)
	if p.status == claudeProbeFound && p.state == "idle" {
		return false, false
	}
	if claudeToolBusyFresh(s) {
		return true, false
	}
	return true, p.status == claudeProbeFound && p.state == "waiting"
}

type claudeBusyError struct {
	keysSent bool
	reason   string
}

func (e claudeBusyError) Error() string { return ErrClaudeBusy.Error() }

func (e claudeBusyError) Is(target error) bool { return target == ErrClaudeBusy }

type claudeNotExitedError struct {
	absent bool
	noKey  bool
	reason string
}

func (e claudeNotExitedError) Error() string { return ErrClaudeNotExited.Error() }

func (e claudeNotExitedError) Is(target error) bool { return target == ErrClaudeNotExited }

var (
	claudeSeamMu           sync.RWMutex
	claudeAccountStoreFunc = DefaultClaudeAccountStore

	claudeUsageFresh = func(configDir string) ccusage.Detail {
		return ccusage.ForConfigDir(configDir).DetailFresh()
	}
	claudeLiveAgentFresh    = func(s *Session) string { return s.liveAgentFresh() }
	claudeToolBusyFresh     = detectToolBusy
	claudeSessionStateFresh = claudeSessionStateDefault
	claudeTranscriptTail    = readClaudeTranscriptTail
	claudeTranscriptPresent = claudeTranscriptPresentIn
	claudeTranscriptSleep   = time.Sleep
)

func ActiveClaudeAccountStore() *ClaudeAccountStore {
	claudeSeamMu.RLock()
	fn := claudeAccountStoreFunc
	claudeSeamMu.RUnlock()
	return fn()
}

func SetClaudeAccountStoreForTest(st *ClaudeAccountStore) (restore func()) {
	claudeSeamMu.Lock()
	prev := claudeAccountStoreFunc
	claudeAccountStoreFunc = func() *ClaudeAccountStore { return st }
	claudeSeamMu.Unlock()
	return func() {
		claudeSeamMu.Lock()
		claudeAccountStoreFunc = prev
		claudeSeamMu.Unlock()
	}
}

func ClaudeLimitText(text string) bool { return claudeHookLimitText(text) }

func ClaudeJudgeConfigDirs() []string {
	accts, err := ActiveClaudeAccountStore().List()
	if err != nil {
		return nil
	}
	var dirs []string
	for _, a := range accts {
		if a.Enabled {
			dirs = append(dirs, a.ConfigDir)
		}
	}
	return dirs
}

type ClaudeFailoverInfo struct {
	//goperf:ignore GP001 the exported snapshot type shared across packages has a fixed field order
	SwitchedAt         time.Time
	NextResetAt        time.Time
	WaitSince          time.Time
	WaitNextAt         time.Time
	InputBoxSince      time.Time
	shellOnlySince     time.Time
	heldForceAt        time.Time
	TrustDialogSince   time.Time
	FailedAt           time.Time
	UsageBackAt        time.Time
	ContinueHeldSince  time.Time
	EpisodeStartedAt   time.Time
	ForceAt            time.Time
	FromAccount        string
	ToAccount          string
	NextResetAccount   string
	WaitState          string
	WaitTarget         string
	WaitReason         string
	WaitFrom           string
	InputBoxClass      string
	WaitHint           string
	TrustDialogAccount string
	LastFailure        string
	ContinueHeldReason string
	ForceAction        string
	WaitBgTasks        int
	AllExhausted       bool
	WaitHeld           bool
	LimitConfirmed     bool
	WaitRelaunch       bool
	TrustDialogOpen    bool
	Switching          bool
	UsageBack          bool
	ContinueHeld       bool
	WaitCancelled      bool
	ForceProvable      bool
	APIFallback        bool
	APIFallbackAt      time.Time
	APIBackAt          time.Time
	APIBackAccount     string
	CredSwitchAt       time.Time
	CredAllRefusedAt   time.Time
	CredFrom           string
	CredTo             string
	CredKind           string
	CredAllRefused     bool
	CredWaitAt         time.Time
	CredWaitFrom       string
	CredWaitKind       string
}

func (i *ClaudeFailoverInfo) clearWait() {
	i.WaitState, i.WaitSince, i.WaitNextAt, i.WaitTarget, i.WaitHeld = "", time.Time{}, time.Time{}, "", false
	i.WaitReason, i.WaitBgTasks, i.WaitFrom, i.LimitConfirmed, i.WaitRelaunch = "", 0, "", false, false
	i.shellOnlySince = time.Time{}
	i.InputBoxClass, i.InputBoxSince = "", time.Time{}
	i.ForceProvable = false
}

func (i *ClaudeFailoverInfo) noteInputBoxStart(reason string, now time.Time) {
	if reason != claudeWaitReasonInputBox {
		i.InputBoxClass, i.InputBoxSince = "", time.Time{}
		return
	}
	if i.WaitReason != claudeWaitReasonInputBox || i.InputBoxSince.IsZero() {
		i.InputBoxClass, i.InputBoxSince = "", now
	}
}

func (i *ClaudeFailoverInfo) clearFailureReport() {
	i.LastFailure, i.FailedAt, i.EpisodeStartedAt = "", time.Time{}, time.Time{}
	i.UsageBack, i.UsageBackAt = false, time.Time{}
}

func (i *ClaudeFailoverInfo) clearAllExhausted() {
	i.AllExhausted, i.NextResetAt, i.NextResetAccount = false, time.Time{}, ""
}

type claudeFailoverState struct {
	info                                                                                     ClaudeFailoverInfo
	lookStamp                                                                                claudeLookStamp
	hold                                                                                     claudeSwitchHold
	turnScan                                                                                 claudeTurnScan
	draftBack                                                                                claudeDraftBack
	modeOverride                                                                             claudeModeOverride
	lastSwitchAt                                                                             time.Time
	episodeAt                                                                                time.Time
	cooldownUntil                                                                            time.Time
	attempted                                                                                []string
	rebalancedAt                                                                             time.Time
	idleSeenAt                                                                               time.Time
	confirmedAt                                                                              time.Time
	lastRearmAt                                                                              time.Time
	allExhaustedCheckedAt                                                                    time.Time
	limitEpisodeAt                                                                           time.Time
	waitNoticeAt                                                                             time.Time
	turnSeenAt, probeIdleAt                                                                  time.Time
	turnCompletedAt                                                                          time.Time
	lastLatchAt                                                                              time.Time
	episodeResetAt                                                                           time.Time
	lookAt                                                                                   time.Time
	contDoneNoticedAt                                                                        time.Time
	contBase                                                                                 time.Time
	contClearedAt                                                                            time.Time
	contPickedAt                                                                             time.Time
	contHandedBase                                                                           time.Time
	contDoneAt                                                                               time.Time
	contPromptOut                                                                            time.Time
	contTextBase                                                                             time.Time
	limitAt                                                                                  time.Time
	limitRecheckAt                                                                           time.Time
	trustOpenAt                                                                              time.Time
	cancelledEpisode                                                                         time.Time
	recheckEpisode                                                                           time.Time
	forceTimerAt                                                                             time.Time
	rebalancedFrom                                                                           string
	exitPathWhy                                                                              string
	inputBoxClass                                                                            string
	inputBoxFirstRead                                                                        string
	forceRetry                                                                               string
	forceDraft                                                                               string
	refusedWhy                                                                               string
	episodeBannerKey                                                                         string
	waitNoticeScan                                                                           claudeTranscriptStampOf
	contDoneKey                                                                              string
	contTextKey                                                                              string
	limitRecheckWhy                                                                          string
	lastDeferral                                                                             string
	trustAccount                                                                             string
	retryLogKey                                                                              string
	capSkipSeen                                                                              map[string]string
	retries                                                                                  int
	contTries                                                                                int
	contPromptRows                                                                           map[string]int
	exitPid                                                                                  int
	forceStop                                                                                func()
	outcome                                                                                  *claudeSwitchOutcome
	contPromptSize                                                                           [2]uint16
	running                                                                                  bool
	busySkipLogged                                                                           bool
	draftSkipLogged                                                                          bool
	busyDeferLogged                                                                          bool
	limitProved                                                                              bool
	noTargetLogged                                                                           bool
	storeErrLogged                                                                           bool
	retryable                                                                                bool
	budgetRearmed                                                                            bool
	limitHeld                                                                                bool
	startBlocked                                                                             bool
	blockedCheckAt                                                                           time.Time
	unprovenEnded                                                                            bool
	waitNoticeIdleSeen                                                                       bool
	waitNoticeScanned                                                                        bool
	contTyping                                                                               bool
	contHandedOff                                                                            bool
	contInPlace                                                                              bool
	contGivenBack                                                                            bool
	contIdleSeen                                                                             bool
	contPromptNoted                                                                          bool
	contPromptSettling                                                                       bool
	waitOverNotice                                                                           bool
	contBannerSeen, contHintSeen, contStaleSeen, contFiredSeen, contArmedSeen, contEndedSeen bool
	contWaiting                                                                              bool
	restoreHeld                                                                              bool
	limitRechecked                                                                           bool
	escSent                                                                                  bool
	exitPidGaveUp                                                                            bool
	exitAbsent                                                                               bool
	draftOnShell                                                                             bool
	trustOpen                                                                                bool
	forceTimerHold                                                                           bool
	forceNow                                                                                 bool
}

func (f *claudeFailoverState) clearAccountState() {
	running := f.running
	*f = claudeFailoverState{running: running}
}

func (f *claudeFailoverState) clearForceRetry() {
	f.forceRetry, f.forceDraft = "", ""
}

func (f *claudeFailoverState) endEpisode() {
	f.stopForceTimerLocked()
	f.attempted = nil
	f.episodeAt = time.Time{}
	f.limitProved = false
	f.busyDeferLogged = false
	f.resetLogMemory()
	f.clearForceRetry()
	f.info.clearWait()
	f.clearDebtLocked()
	f.clearContWait()
	f.waitNoticeAt, f.waitNoticeIdleSeen = time.Time{}, false
	f.limitAt = time.Time{}
	f.contWaiting = false
}

func (f *claudeFailoverState) clearContWait() {
	if f.contWaiting {
		f.info.clearWait()
		f.contWaiting = false
		f.inputBoxClass = ""
	}
}

func (s *Session) restartClaudeEpisodeLocked() {
	draft := s.claudeFO.forceDraft
	s.claudeFO.endEpisode()
	if s.claudeFO.hold.target != "" {
		s.claudeFO.forceDraft = draft
		s.armHeldForceTimerLocked(claudeFailoverNow())
	}
	if s.quotaKind != QuotaNone {
		s.claudeFO.retryable, s.claudeFO.refusedWhy = true, ""
	}
	s.settleLimitEpisodeLocked()
}

func (s *Session) ClaudeAccountSnapshot() string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.ClaudeAccount
}

func (s *Session) effectiveClaudeAccountLocked() string {
	if s.ClaudeAccount == "" {
		return DefaultClaudeAccountID
	}
	return s.ClaudeAccount
}

func (s *Session) ClaudeFailoverSnapshot() (info ClaudeFailoverInfo, ok bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	info = s.claudeFO.info
	s.claudeFailoverSnapshotHoldLocked(&info)
	info.WaitHint = claudeWaitHint(info.WaitReason, info.WaitState)
	info.WaitCancelled = s.claudeFO.autoCancelledLocked(s.quotaKind)
	if !info.WaitCancelled || info.WaitHeld {
		info.ForceAt, info.ForceAction = claudeForceAt(info)
	}
	if fo := s.claudeFO; fo.trustOpen {
		info.TrustDialogOpen, info.TrustDialogSince, info.TrustDialogAccount = true, fo.trustOpenAt, fo.trustAccount
	}
	s.apiFB.fillInfo(&info)
	s.credSw.fillInfo(&info)
	return info, claudeFailoverSnapshotReportable(&info)
}

func (s *Session) claudeFailoverSnapshotHoldLocked(info *ClaudeFailoverInfo) {
	if h := s.claudeFO.hold; h.target != "" {
		info.WaitState, info.WaitSince, info.WaitNextAt, info.WaitTarget, info.WaitHeld = claudeWaitSwitchWhenIdle, h.since, h.nextAt, h.target, true
		info.heldForceAt = h.forceAt
		info.WaitReason, info.WaitBgTasks, info.WaitFrom, info.LimitConfirmed, info.WaitRelaunch = "", 0, "", false, false
		info.InputBoxClass, info.InputBoxSince = "", time.Time{}
		if why := s.claudeFO.lastDeferral; why != "" {
			info.WaitState = "waiting: " + why
		}
	}
}

func claudeFailoverSnapshotReportable(info *ClaudeFailoverInfo) bool {
	return claudeFailoverReportableTarget(info) || claudeFailoverReportableState(info)
}

func claudeFailoverReportableTarget(info *ClaudeFailoverInfo) bool {
	return info.ToAccount != "" || info.AllExhausted || info.WaitState != "" || info.TrustDialogOpen || info.Switching
}

func claudeFailoverReportableState(info *ClaudeFailoverInfo) bool {
	return info.LastFailure != "" || info.UsageBack || info.ContinueHeld || info.WaitCancelled || info.APIFallback || !info.APIBackAt.IsZero() || info.CredAllRefused || !info.CredSwitchAt.IsZero() || !info.CredWaitAt.IsZero()
}

func (s *Session) setClaudeSwitching(on bool) {
	s.snapshotMu.Lock()
	s.claudeFO.info.Switching = on
	s.snapshotMu.Unlock()
}

func isLaunchPreflightRefusal(err error) bool {
	var refusal InferenceRefusal
	return errors.Is(err, ErrInferenceRestart) ||
		errors.Is(err, ErrInferenceHostedUnavailable) || errors.Is(err, ErrInferenceClaudeHosted) ||
		errors.As(err, &refusal)
}

func (s *Session) clearClaudeRefusalIfStateChanged() {
	s.snapshotMu.Lock()
	was := s.claudeFO.refusedWhy
	s.snapshotMu.Unlock()
	if was == "" {
		return
	}
	if err := s.claudeRelaunchPreflight(); err != nil && err.Error() == was {
		return
	}
	s.snapshotMu.Lock()
	if s.claudeFO.refusedWhy == was {
		s.claudeFO.refusedWhy, s.claudeFO.retryable = "", true
	}
	s.snapshotMu.Unlock()
}

func claudeSwitchFailureReason(err error) string {
	switch {
	case errors.Is(err, ErrInferenceRestart):
		return "restart this pane to apply the new inference setting"
	case errors.Is(err, ErrInferenceHostedUnavailable):
		return "hosted inference is not configured: use your own API key"
	case isLaunchPreflightRefusal(err):
		return "the inference setting refuses claude: change Terminal settings > Inference"
	case errors.Is(err, ErrClaudeNotExited), errors.Is(err, ErrClaudeBusy):
		return "claude did not exit"
	case errors.Is(err, ErrClaudeSwitchWrongAccount):
		return "relaunched claude is on the wrong account"
	}
	return "account switch failed"
}

func (s *Session) noteClaudeTrustOpen(open bool, account string) {
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	changed := fo.trustOpen != open
	fo.trustOpen, fo.trustAccount = open, account
	if !open {
		fo.trustOpenAt = time.Time{}
	} else if changed {
		fo.trustOpenAt = claudeFailoverNow()
	}
	s.snapshotMu.Unlock()
	if open && changed {
		log.Printf("[terminal/claude-failover] session %s: trust dialog open after relaunch on account %q: claude waits for an answer in the pane", s.ID, account)
	}
}

func (s *Session) SetClaudeFailoverForTest(info ClaudeFailoverInfo) {
	s.snapshotMu.Lock()
	s.claudeFO.info = info
	s.snapshotMu.Unlock()
}

func (s *Session) SetAgentOriginForTest(origin string) {
	s.snapshotMu.Lock()
	s.agentOrigin = origin
	s.snapshotMu.Unlock()
}

func addClaudeAttempt(ids []string, id string) []string {
	for _, have := range ids {
		if have == id {
			return ids
		}
	}
	return append(ids, id)
}

func (s *ClaudeAccountStore) Candidates(skipUsage string) ([]ClaudeAccountCandidate, error) {
	accts, err := s.List()
	if err != nil {
		return nil, err
	}
	out := make([]ClaudeAccountCandidate, 0, len(accts))
	for _, a := range accts {
		id := s.Identity(a)
		c := ClaudeAccountCandidate{Account: a, SignedIn: id.SignedIn, Email: claudeEmailKey(id)}
		if a.Enabled && c.SignedIn && a.ID != skipUsage {
			c.Usage = s.Usage(a)
			if a.ExhaustedUntil != 0 && claudeMarkStale(a, c.Usage) {
				if err := s.ClearExhausted(a.ID); err != nil {
					log.Printf("[terminal/claude-failover] clear stale exhaustion of %q: %v", a.ID, err)
				} else {
					c.Account.ExhaustedUntil, c.Account.ExhaustedKind = 0, ""
				}
			}
		}
		out = append(out, c)
	}
	return out, nil
}

func (s *Session) claudeAccountRestoreText(restore string) (string, error) {
	acct := s.ClaudeAccountSnapshot()
	if acct == "" || s.AgentSnapshot() != claudeAgentID {
		return restore, nil
	}
	a, err := s.claudeBoundAccount(acct)
	if err != nil {
		return "", err
	}
	return ActiveClaudeAccountStore().ClaudeLaunchCommandWindow(RunningShellFamily(s.ShellPref, runtime.GOOS), a, restore, s.WindowAgentBudget()), nil
}

func (s *Session) claudeBoundAccount(acct string) (ClaudeAccount, error) {
	store := ActiveClaudeAccountStore()
	a, err := store.Get(acct)
	if err != nil {
		return ClaudeAccount{}, fmt.Errorf("claude account %q cannot be restored: %w", acct, err)
	}
	if err := store.VerifyGoverned(a); err != nil {
		return ClaudeAccount{}, err
	}
	return a, nil
}

func (s *Session) maybeStartClaudeFailover() {
	set := LoadInferenceSettings()
	s.snapshotMu.Lock()
	reason := s.claudeFailoverBlockLocked()
	s.claudeFO.startBlocked = reason != ""
	if reason == "" && s.billsAPIKeyNowForLocked(set) {
		reason = "the pane bills the API key, no subscription limit applies to it"
	}
	if reason == "" && s.claudeFO.running {
		reason = "a switch is already in flight"
	}
	if reason == "" {
		s.claudeFO.running = true
	}
	s.snapshotMu.Unlock()
	if reason != "" {
		log.Printf("[terminal/claude-failover] session %s: failover skipped — %s", s.ID, reason)
		return
	}
	s.goClaudeBg(s.autoClaudeFailover)
}

func (s *Session) claudeFailoverBlockLocked() string {
	switch {
	case s.Agent != claudeAgentID:
		return "not a claude session"
	case !ValidAgentSessionID(s.AgentSessionID):
		return "no resumable claude conversation id"
	case s.claudeFO.hold.target != "":
		return "a manual switch waits for an idle claude"
	case s.ClaudeAccount == "" && s.agentConfigDir != "":
		return "it runs on an unregistered CLAUDE_CONFIG_DIR"
	}
	return ""
}

func (s *Session) autoClaudeFailover() {
	resetLatch := false
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[terminal/claude-failover] session %s: internal error: %v", s.ID, r)
		}
		s.endClaudeFailover(resetLatch)
		s.relatchAfterUnprovenEnd()
	}()
	resetLatch = s.runClaudeAutoFailover()
}

func (s *Session) endClaudeFailover(resetLatch bool) {
	s.snapshotMu.Lock()
	s.endClaudeFailoverLocked(resetLatch)
	s.snapshotMu.Unlock()
}

func (s *Session) endClaudeFailoverLocked(resetLatch bool) {
	fo := &s.claudeFO
	fo.running = false
	if resetLatch {
		s.clearQuotaLatchLocked()
		fo.confirmedAt = time.Time{}
		fo.busyDeferLogged = false
		fo.stopForceTimerLocked()
		fo.info.clearWait()
		fo.resetLogMemory()
		fo.clearForceRetry()
		fo.info.clearAllExhausted()
		fo.info.clearFailureReport()
		fo.limitAt = time.Time{}
		if fo.debtOwedLocked() {
			if fo.contHandedOff {
				fo.contBase, fo.contClearedAt, fo.contInPlace = fo.limitEpisodeAt, time.Time{}, true
			}
			fo.info.ContinueHeld = false
			fo.contHandedOff, fo.contHandedBase, fo.contClearedAt = false, time.Time{}, time.Time{}
		}
		if fo.waitOverNotice && !fo.debtOwedLocked() {
			if fo.armedLatchedLocked() {
				fo.waitNoticeAt, fo.waitNoticeIdleSeen = claudeFailoverNow(), false
			} else {
				fo.info.UsageBack, fo.info.UsageBackAt = true, claudeFailoverNow()
			}
		}
		s.settleLimitEpisodeLocked()
		fo.dropStaleLimitTextsLocked()
	} else if s.quotaKind != QuotaNone {
		s.quotaLatchedAt = claudeFailoverNow()
	}
	fo.waitOverNotice = false
	fo.forceNow = false
}

func (s *Session) runClaudeAutoFailover() (resetLatch bool) {
	s.reanchorOnNewLimit(ActiveClaudeAccountStore(), claudeFailoverNow(), true)
	store, settings, ok, mayEnd := s.claudeFailoverPreflight()
	if !ok {
		return mayEnd && s.endUnprovenClaudeLatchAfterSkip(claudeFailoverNow())
	}
	defer s.setClaudeSwitching(false)
	now := claudeFailoverNow()

	cooling, attempted, current, sid, shellPref := s.beginClaudeFailoverEpisode(now)
	if cooling {
		s.armClaudeCooldownRecheck()
		log.Printf("[terminal/claude-failover] session %s: limit text inside the %s cooldown — ignored; the limit is rechecked once when the cooldown ends", s.ID, claudeFailoverCooldown)
		return true
	}

	current = s.claudeRunningAccount(current)

	decided, reset, proved := s.confirmOrWaitClaudeLimit(store, current, sid, now)
	if decided {
		return reset
	}
	attempted = addClaudeAttempt(attempted, current)

	next, attempted, found := s.pickClaudeNextAccount(store, settings, current, attempted, now)
	if !found {
		return s.tryClaudeAPIFallback(store, current, proved, now)
	}

	s.setClaudeSwitching(true)
	stop, forced, forceWhy := s.planClaudeLimitStop(store, current, next.ID, proved, now)
	started := time.Now()
	if err := s.execClaudeSwitchLimit(next, sid, shellPref, claudeLimitPrompt(settings.ContinuePrompt), forced, stop); err != nil {
		s.keepClaudeForcedDraft(stop, err)
		s.noteClaudeForcedFailure(forced, forceWhy, err)
		s.noteClaudeSwitchFailure(err, attempted, now, current, next.ID)
		s.noteSwitchOutcome("limit", current, next.ID, claudeSwitchResultClass(ClaudeSwitchResult{}, err), time.Since(started))
		return false
	}

	s.commitClaudeSwitch(current, next.ID, claudeFailoverNow(), false, attempted)
	s.noteSwitchOutcome("limit", current, next.ID, "ok", time.Since(started))
	s.armClaudeDraftBack(stop)
	return true
}

func (s *Session) claudeFailoverPreflight() (store *ClaudeAccountStore, settings ClaudeAccountSettings, ok, mayEnd bool) {
	s.snapshotMu.Lock()
	cancelled := s.claudeFO.autoCancelledLocked(s.quotaKind)
	s.snapshotMu.Unlock()
	if cancelled {
		log.Printf("[terminal/claude-failover] session %s: auto-switch skipped — the operator cancelled it for this limit", s.ID)
		return nil, settings, false, false
	}
	store = ActiveClaudeAccountStore()
	settings, err := store.Settings()
	if err != nil {
		log.Printf("[terminal/claude-failover] session %s: cannot read settings: %v", s.ID, err)
		return nil, settings, false, true
	}
	if !settings.AutoSwitch {
		s.endClaudeWait()
		log.Printf("[terminal/claude-failover] session %s: limit seen, auto-switch is off", s.ID)
		return nil, settings, false, true
	}
	return store, settings, true, false
}

func (s *Session) confirmOrWaitClaudeLimit(store *ClaudeAccountStore, current, sid string, now time.Time) (decided, reset, proved bool) {
	if s.claudeWaiting() {
		if s.claudeWaitOver(store, current, now) {
			return true, true, false
		}
		s.snapshotMu.Lock()
		proved = s.claudeFO.limitProved
		s.snapshotMu.Unlock()
		return false, false, proved
	}
	s.snapshotMu.Lock()
	s.claudeFO.resetLogMemory()
	s.snapshotMu.Unlock()
	return s.confirmClaudeLimit(store, current, sid, now)
}

func (s *Session) pickClaudeNextAccount(store *ClaudeAccountStore, settings ClaudeAccountSettings, current string, attempted []string, now time.Time) (next ClaudeAccount, attemptedOut []string, found bool) {
	cands, err := store.Candidates(current)
	if err != nil {
		log.Printf("[terminal/claude-failover] session %s: cannot list accounts: %v", s.ID, err)
		return next, attempted, false
	}
	var load map[string]int
	if s.hub != nil {
		load = s.hub.ClaudeAccountLoad()
	}
	next, attempted, found = pickClaudeNext(store, cands, now, attempted, current, load, settings.Rebalance.PerAccountMax, s.capSkipLogger())
	if !found {
		_, _, forceDue := s.claudeLimitForceDue(now)
		s.endClaudeWait()
		if forceDue {
			s.logClaudeForceNoTarget()
		}
		s.reportClaudeAllExhausted(cands, now)
		s.armClaudeLimitContinue(now)
	}
	return next, attempted, found
}

func (s *Session) logClaudeForceNoTarget() {
	s.snapshotMu.Lock()
	seen := s.claudeFO.noTargetLogged
	s.claudeFO.noTargetLogged = true
	s.snapshotMu.Unlock()
	if !seen {
		log.Printf("[terminal/claude-failover] session %s: the forced switch is due, but there is no target account (every other account is exhausted, tried or at the session cap); the pane stays", s.ID)
	}
}

func (s *Session) planClaudeLimitStop(store *ClaudeAccountStore, current, nextID string, proved bool, now time.Time) (stop *claudeLimitStop, forced bool, forceWhy string) {
	provable := proved && claudeLimitWindowRecorded(store, current, claudeFailoverNow())
	s.snapshotMu.Lock()
	s.claudeFO.info.ForceProvable = provable
	s.snapshotMu.Unlock()
	if !provable {
		return nil, false, ""
	}
	stop = &claudeLimitStop{from: current, to: nextID}
	age, why, due := s.claudeLimitForceDue(now)
	if !due {
		return stop, false, ""
	}
	forcedStop := &claudeLimitStop{from: current, to: nextID, manual: true, forced: true, overHold: true}
	if age == 0 {
		log.Printf("[terminal/claude-failover] session %s: switch %s -> %s forced again (a forced attempt failed; limit wait, %s)", s.ID, current, nextID, why)
	} else {
		log.Printf("[terminal/claude-failover] session %s: switch %s -> %s forced after %s (limit wait, %s)", s.ID, current, nextID, age.Round(time.Second), why)
	}
	return forcedStop, true, why
}

func claudeForcedNoKey(err error) bool {
	var be claudeBusyError
	var ne claudeNotExitedError
	return (errors.As(err, &be) && !be.keysSent) || (errors.As(err, &ne) && ne.noKey)
}

func (s *Session) noteClaudeForcedFailure(forced bool, forceWhy string, err error) {
	if forced && !claudeForcedNoKey(err) {
		s.snapshotMu.Lock()
		s.claudeFO.forceRetry = forceWhy
		s.snapshotMu.Unlock()
	}
}

func (s *Session) beginClaudeFailoverEpisode(now time.Time) (cooling bool, attempted []string, current, sid, shellPref string) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	fo := &s.claudeFO
	fo.retryable, fo.refusedWhy = false, ""
	cooling = (!fo.lastSwitchAt.IsZero() && now.Sub(fo.lastSwitchAt) < claudeFailoverCooldown) || now.Before(fo.cooldownUntil)
	if !fo.episodeAt.IsZero() && now.Sub(fo.episodeAt) > claudeFailoverEpisodeGap {
		fo.attempted = nil
	}
	if fo.info.WaitState == "" && !fo.confirmedAt.IsZero() && now.Sub(fo.confirmedAt) > claudeFailoverEpisodeGap {
		fo.confirmedAt = time.Time{}
		fo.info.clearFailureReport()
		fo.dropStaleLimitTextsLocked()
	}
	attempted = append([]string(nil), fo.attempted...)
	current = s.effectiveClaudeAccountLocked()
	return cooling, attempted, current, s.AgentSessionID, s.ShellPref
}

func (s *Session) confirmClaudeLimit(store *ClaudeAccountStore, current, sid string, now time.Time) (decided, resetLatch, proved bool) {
	hit, byTranscript, byScreen := s.claudeLimitSource(store, sid, now)
	usage, getErr := s.readClaudeUsage(store, current)
	until, exhausted := ClaudeUsageExhausted(usage)
	if decided, reset := s.unconfirmedClaudeLimit(byTranscript, byScreen, usage, exhausted, current, now); decided {
		return true, reset || s.endUnprovenClaudeLatch(store, current, now), false
	}
	skipMark := byTranscript && claudeSkipMark(hit.text, usage)
	proved = claudeLimitProved(getErr, exhausted, usage, byTranscript, byScreen) && !skipMark
	s.storeClaudeLimitProof(now, proved, until, hit)
	if getErr == nil {
		if skipMark {
			log.Printf("[terminal/claude-failover] session %s: account %q usage below the limit — not marking", s.ID, current)
		} else {
			s.markClaudeExhausted(store, current, until, hit, now)
		}
	}
	return false, false, proved
}

func (s *Session) claudeLimitSource(store *ClaudeAccountStore, sid string, now time.Time) (hit claudeTranscriptLimit, byTranscript, byScreen bool) {
	anchor := s.claudeConfirmAnchor(now)
	if hit, ok := claudeSubagentConfirm(store, sid, s.claudeEpisodeAnchor(anchor), s.claudeSubagentFloor()); ok {
		log.Printf("[terminal/claude-failover] session %s: a subagent transcript confirms the limit: %.200q", s.ID, hit.text)
		hit.markHooks = true
		return hit, true, false
	}
	hit, byTranscript = claudeTranscriptConfirm(store, sid, anchor)
	if byTranscript {
		log.Printf("[terminal/claude-failover] session %s: transcript confirms the limit: %.200q", s.ID, hit.text)
		return hit, true, false
	}
	if text, ok := claudeLimitOnScreenNow(s); ok {
		hit = claudeTranscriptLimit{text: text, resetAt: parseClaudeResetHint(text, now), markHooks: true}
		log.Printf("[terminal/claude-failover] session %s: the screen confirms the limit (a background agent hit it): %.200q", s.ID, hit.text)
		return hit, false, true
	}
	return hit, false, false
}

func claudeLimitProved(getErr error, exhausted bool, usage ccusage.Detail, byTranscript, byScreen bool) bool {
	return getErr == nil && (exhausted || (!claudeUsageBelowLimit(usage) && (byTranscript || byScreen)))
}

func (s *Session) storeClaudeLimitProof(now time.Time, proved bool, until time.Time, hit claudeTranscriptLimit) {
	s.snapshotMu.Lock()
	if s.claudeFO.confirmedAt.IsZero() {
		s.claudeFO.confirmedAt = now
		s.claudeFO.info.EpisodeStartedAt = now
	}
	s.claudeFO.openLimitEpisodeLocked(now)
	s.claudeFO.info.ContinueHeld = false
	s.claudeFO.promoteClaudeUnprovenLocked()
	if s.claudeFO.episodeResetAt.IsZero() {
		if until.After(now) {
			s.claudeFO.episodeResetAt = until
		} else if hit.resetAt.After(now) {
			s.claudeFO.episodeResetAt = hit.resetAt
		}
	}
	s.claudeFO.limitProved = proved
	s.snapshotMu.Unlock()
	if proved && hit.markHooks {
		noteClaudeHookLimit(s.ID, hit.text)
	}
}

func (s *Session) claudeRunningAccount(current string) string {
	p := claudeSessionStateFresh(s)
	if p.status != claudeProbeFound {
		return current
	}
	running := claudeAccountForProbeDir(p.configDir)
	if running == "" || running == current {
		return current
	}
	log.Printf("[terminal/claude-failover] session %s: claude runs on account %s, the registry says %s — the limit counts against %s", s.ID, running, current, running)
	return running
}

func claudeGenericSessionLimit(text string) bool {
	n := strings.ToLower(text)
	if strings.Contains(n, "weekly") {
		return false
	}
	for _, phrase := range [...]string{"session limit", "5-hour limit", "usage limit reached"} {
		if strings.Contains(n, phrase) {
			return true
		}
	}
	return false
}

func claudeUsageBelowLimit(d ccusage.Detail) bool {
	if !d.Known || (d.FiveHourUtil == nil && d.SevenDayUtil == nil) {
		return false
	}
	for _, u := range [...]*float64{d.FiveHourUtil, d.SevenDayUtil} {
		if u != nil && *u >= claudeBelowLimitUtil {
			return false
		}
	}
	return true
}

func claudeSkipMark(limitText string, usage ccusage.Detail) bool {
	return claudeGenericSessionLimit(limitText) && claudeUsageBelowLimit(usage)
}

func (s *Session) claudeConfirmAnchor(now time.Time) time.Time {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if at := s.claudeFO.confirmedAt; !at.IsZero() {
		return at
	}
	return now
}

func (s *Session) claudeWaiting() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.claudeFO.info.WaitState != "" && s.claudeFO.info.WaitReason != claudeWaitReasonUnconfirmed
}

func (s *Session) endClaudeWait() {
	s.snapshotMu.Lock()
	s.claudeFO.stopForceTimerLocked()
	s.claudeFO.info.clearWait()
	s.claudeFO.resetLogMemory()
	s.claudeFO.clearForceRetry()
	s.snapshotMu.Unlock()
}

func (s *Session) claudePersonKeyProvenLocked(base time.Time) bool {
	latest := s.claudeFO.lastLatchAt
	if latest.Before(base) {
		latest = base
	}
	return s.operatorKeyAt.After(latest)
}

func (s *Session) claudeWaitOver(store *ClaudeAccountStore, current string, now time.Time) bool {
	s.snapshotMu.Lock()
	until := s.claudeFO.confirmedAt.Add(claudeExhaustedFallback)
	notify := !s.claudePersonKeyProvenLocked(s.claudeFO.episodeAnchorLocked()) && !s.limitContinueDoneLocked("")
	s.snapshotMu.Unlock()
	if a, err := store.Get(current); err == nil {
		until = time.UnixMilli(a.ExhaustedUntil)
	}
	if now.Before(until) {
		return false
	}
	if notify {
		s.snapshotMu.Lock()
		s.claudeFO.waitOverNotice = true
		s.snapshotMu.Unlock()
	}
	s.endClaudeWait()
	log.Printf("[terminal/claude-failover] session %s: the limit window of account %q ended — the wait is over, latch cleared", s.ID, current)
	return true
}

func (s *Session) readClaudeUsage(store *ClaudeAccountStore, current string) (usage ccusage.Detail, getErr error) {
	cur, getErr := store.Get(current)
	if getErr != nil {
		log.Printf("[terminal/claude-failover] session %s: account %q is not registered (%v); no usage to read", s.ID, current, getErr)
	} else if dir, ok := store.accountDir(cur); ok {
		usage = claudeUsageFresh(dir)
	}
	return usage, getErr
}

func (s *Session) unconfirmedClaudeLimit(byTranscript, byScreen bool, usage ccusage.Detail, exhausted bool, current string, now time.Time) (decided, resetLatch bool) {
	if byTranscript {
		return false, false
	}
	if usage.Known && !exhausted && (!byScreen || claudeUsageBelowLimit(usage)) {
		s.noteClaudeFalsePositive(current, now)
		return true, true
	}

	if !usage.Known && !byScreen {
		s.deferUnconfirmedClaudeLimit(current, now)
		return true, false
	}
	return false, false
}

func (fo *claudeFailoverState) unprovenBudgetSpentLocked() bool {
	return fo.retries >= claudeFailoverMaxRetries && fo.budgetRearmed && fo.nothingHoldsLatchLocked()
}

func (fo *claudeFailoverState) nothingHoldsLatchLocked() bool {
	return !fo.owedHereLocked() && !fo.info.AllExhausted && fo.info.WaitState == "" && fo.hold.target == ""
}

func (fo *claudeFailoverState) resetRetryBudgetLocked() {
	fo.retries, fo.budgetRearmed, fo.limitHeld = 0, false, false
}

func (s *Session) claudeLimitHeldNow(store *ClaudeAccountStore, current string, now time.Time) bool {
	if claudeLimitWindowRecorded(store, current, now) || claudeRateLimitMenuNow(s) {
		return true
	}
	_, onScreen := claudeLimitOnScreenNow(s)
	return onScreen
}

func (s *Session) endUnprovenClaudeLatch(store *ClaudeAccountStore, current string, now time.Time) bool {
	held := s.claudeLimitHeldNow(store, current, now)
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	spent := fo.unprovenBudgetSpentLocked()
	fo.limitHeld = spent && held
	cleared := spent && !held
	fo.unprovenEnded = cleared
	s.snapshotMu.Unlock()
	if cleared {
		log.Printf("[terminal/claude-failover] session %s: the retries are spent and no pass found proof of the limit of account %q; the account store has no limit window for it, the rate-limit menu is not open and no limit text is on the screen. The latch is cleared. No key is sent. No switch runs.", s.ID, current)
	}
	return cleared
}

func (s *Session) endUnprovenClaudeLatchAfterSkip(now time.Time) bool {
	s.snapshotMu.Lock()
	current := s.effectiveClaudeAccountLocked()
	s.snapshotMu.Unlock()
	return s.endUnprovenClaudeLatch(ActiveClaudeAccountStore(), s.claudeRunningAccount(current), now)
}

func (s *Session) relatchAfterUnprovenEnd() {
	s.snapshotMu.Lock()
	ended := s.claudeFO.unprovenEnded
	s.claudeFO.unprovenEnded = false
	s.snapshotMu.Unlock()
	if ended {
		s.relatchClaudeLimitIfShown()
	}
}

func (s *Session) relatchClaudeLimitIfShown() {
	if _, onScreen := claudeLimitOnScreenNow(s); !onScreen && !claudeRateLimitMenuNow(s) {
		return
	}
	if s.latchRecheckExhausted(claudeFailoverNow()) {
		log.Printf("[terminal/claude-failover] session %s: the limit shows on the screen after the latch was cleared; the latch is set again", s.ID)
		s.maybeStartClaudeFailover()
	}
}

const claudeFailoverBlockedLatchAge = claudeFailoverRearmAfter + (2*claudeFailoverMaxRetries-1)*claudeFailoverRetryAfter

func (fo *claudeFailoverState) latchGotNoPassLocked(kind QuotaKind) bool {
	return !fo.running && !fo.retryable && fo.refusedWhy == "" && !fo.autoCancelledLocked(kind)
}

func (s *Session) claudeBlockedLatchLocked(now time.Time) bool {
	fo := &s.claudeFO
	if s.quotaKind != QuotaTokensExhausted || s.dormant || !fo.latchGotNoPassLocked(s.quotaKind) || !fo.nothingHoldsLatchLocked() {
		return false
	}
	return (s.Agent == claudeAgentID || s.quotaFromClaude) && now.Sub(s.quotaLatchedAt) >= claudeFailoverBlockedLatchAge
}

func (fo *claudeFailoverState) takeBlockedCheckLocked(now time.Time) bool {
	if !fo.blockedCheckAt.IsZero() && now.Sub(fo.blockedCheckAt) < claudeFailoverRetryAfter {
		return false
	}
	fo.blockedCheckAt = now
	return true
}

func (s *Session) claudeBlockedLimitProvedNow(store *ClaudeAccountStore, current, sid string, latchAt, now time.Time) bool {
	if now.Before(latchAt.Add(claudeExhaustedFallback)) {
		return s.claudeLimitProvedNow(store, current, sid, latchAt, now)
	}
	usage, err := s.readClaudeUsage(store, current)
	_, exhausted := ClaudeUsageExhausted(usage)
	return err == nil && exhausted
}

func (s *Session) startUnblockedClaudeLatch(now time.Time) {
	s.snapshotMu.Lock()
	start := s.claudeFO.startBlocked && s.quotaKind == QuotaTokensExhausted && !s.dormant && !s.claudeFO.running &&
		now.Sub(s.quotaLatchedAt) >= claudeFailoverRetryAfter && s.claudeFailoverBlockLocked() == ""
	s.snapshotMu.Unlock()
	if start {
		s.maybeStartClaudeFailover()
	}
}

func (s *Session) endBlockedClaudeLatch(now time.Time) {
	s.snapshotMu.Lock()
	due := s.claudeBlockedLatchLocked(now) && s.claudeFO.takeBlockedCheckLocked(now)
	current, sid, latchAt := s.effectiveClaudeAccountLocked(), s.AgentSessionID, s.quotaLatchedAt
	s.snapshotMu.Unlock()
	if !due {
		return
	}
	store := ActiveClaudeAccountStore()
	if s.claudeLimitHeldNow(store, current, now) || s.claudeBlockedLimitProvedNow(store, current, sid, latchAt, now) {
		return
	}
	s.snapshotMu.Lock()
	cleared := s.claudeBlockedLatchLocked(now) && s.quotaLatchedAt.Equal(latchAt)
	if cleared {
		s.endClaudeFailoverLocked(true)
	}
	s.snapshotMu.Unlock()
	if cleared {
		log.Printf("[terminal/claude-failover] session %s: the latch got no pass for %s and no proof of the limit of account %q exists; the account store has no limit window for it, the rate-limit menu is not open and no limit text is on the screen. The latch is cleared. No key is sent. No switch runs.", s.ID, claudeFailoverBlockedLatchAge, current)
		s.relatchClaudeLimitIfShown()
	}
}

func (s *Session) noteClaudeFalsePositive(current string, now time.Time) {
	s.snapshotMu.Lock()
	s.claudeFO.cooldownUntil = now.Add(claudeFailoverCooldown)
	s.claudeFO.retryable = false
	s.claudeFO.info.clearAllExhausted()
	s.snapshotMu.Unlock()
	log.Printf("[terminal/claude-failover] session %s: limit text but account %q usage is below the limit — false positive, no switch", s.ID, current)
}

func (s *Session) deferUnconfirmedClaudeLimit(current string, now time.Time) {
	s.snapshotMu.Lock()
	s.claudeFO.retryable, s.claudeFO.refusedWhy = true, ""
	firstTry := s.claudeFO.retries == 0
	started, ended := s.noteClaudeUnprovenLocked(now, current)
	forceAt, _ := claudeForceAt(s.claudeFO.info)
	if fo := &s.claudeFO; fo.debtOwedLocked() {
		fo.noteContinueHeldLocked(now, claudeHoldUnconfirmed)
	}
	s.snapshotMu.Unlock()
	if firstTry {
		log.Printf("[terminal/claude-failover] session %s: deferred: limit not confirmed (no transcript entry, usage unknown); no key sent", s.ID)
	}
	switch {
	case started:
		s.logClaudeCountdown(current, "", claudeForceActionRecheck, forceAt)
	case ended:
		log.Printf("[terminal/claude-failover] session %s: the countdown ended and the second look found no proof of the limit; no switch, no key sent", s.ID)
	}
}

func (s *Session) markClaudeExhausted(store *ClaudeAccountStore, current string, until time.Time, hit claudeTranscriptLimit, now time.Time) {
	fallback := false
	if until.IsZero() || !until.After(now) {
		until, fallback = now.Add(claudeExhaustedFallback), true
		if hit.resetAt.After(now) {
			until, fallback = hit.resetAt, false
		}
	}
	mark := store.MarkExhausted
	if fallback {
		mark = store.MarkExhaustedFallback
	}
	if err := mark(current, until, now); err != nil {
		log.Printf("[terminal/claude-failover] session %s: mark %q exhausted: %v", s.ID, current, err)
	}
}

func (s *Session) reportClaudeAllExhausted(cands []ClaudeAccountCandidate, now time.Time) {
	resetID, resetAt, hasReset := EarliestClaudeReset(cands, now)
	s.snapshotMu.Lock()
	s.claudeFO.attempted = nil
	s.claudeFO.episodeAt = now
	s.claudeFO.info.AllExhausted = true
	s.claudeFO.info.NextResetAt, s.claudeFO.info.NextResetAccount = time.Time{}, ""
	if hasReset {
		s.claudeFO.info.NextResetAt, s.claudeFO.info.NextResetAccount = resetAt, resetID
	}
	s.snapshotMu.Unlock()
	log.Printf("[terminal/claude-failover] session %s: every claude account is exhausted or unusable — stopped (earliest reset: %q at %v)", s.ID, resetID, resetAt)
}

var claudeOSVerifiesState = runtime.GOOS == "linux"

var claudeTreeVisible = runtime.GOOS == "linux" || runtime.GOOS == "darwin"

func claudeExitedProven(s *Session) bool {
	return claudeTreeVisible && claudeLiveAgentFresh(s) != claudeAgentID
}

func (s *Session) claudeRelaunchExitProven(before claudeHookPane) bool {
	if claudeTreeVisible {
		return claudeExitedProven(s)
	}
	return s.claudeUnverifiedExitProven(before)
}

func (s *Session) noteClaudeSwitchFailure(err error, attempted []string, now time.Time, current, nextID string) {
	var be claudeBusyError
	busy := errors.As(err, &be) && !be.keysSent
	reason, bg := "", 0
	if busy {
		reason, bg = s.claudeWaitFacts()
	}
	waitStarted, waitEnded, reasonChanged := false, false, false
	var forceAt time.Time
	var forceAction string
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	fo.attempted = attempted
	fo.episodeAt = now
	fo.retryable = true
	fo.refusedWhy = ""
	refused := isLaunchPreflightRefusal(err)
	if refused {
		fo.retryable, fo.refusedWhy = false, err.Error()
	}
	s.latchClaudeWrongAccountLocked(err, now)
	if busy {
		waitStarted, reasonChanged = s.noteClaudeBusyDeferralLocked(now, reason, bg, current, nextID)
		forceAt, forceAction = claudeForceAt(fo.info)
	} else {
		waitEnded = s.noteClaudeSwitchHardFailureLocked(err)
	}
	s.snapshotMu.Unlock()
	if !busy {
		s.logClaudeHardFailure(err, current, nextID, waitEnded, refused)
		return
	}
	s.logClaudeBusyDeferral(waitStarted, reasonChanged, current, nextID, reason, bg)
	if waitStarted && !forceAt.IsZero() {
		s.logClaudeCountdown(current, nextID, forceAction, forceAt)
	}
	s.logClaudeInputBox(reason, waitStarted)
}

func (s *Session) latchClaudeWrongAccountLocked(err error, now time.Time) {
	if !errors.Is(err, ErrClaudeSwitchWrongAccount) || s.quotaKind != QuotaNone {
		return
	}
	s.quotaKind, s.quotaLatchedAt = QuotaTokensExhausted, now
	s.quotaFromClaude = true
	s.claudeFO.resetRetryBudgetLocked()
	s.claudeFO.openLimitEpisodeLocked(now)
}

func (s *Session) logClaudeHardFailure(err error, current, nextID string, waitEnded, refused bool) {
	end, why := "", ""
	var be claudeBusyError
	if errors.As(err, &be) && be.reason != "" {
		why = " (reason: " + be.reason + ")"
	}
	if waitEnded {
		end = " (the wait for an idle claude ended)"
	}
	if refused {
		end += " (refused before anything was typed; no retry until the pane changes)"
	}
	log.Printf("[terminal/claude-failover] session %s: switch %s -> %s failed: %v%s (limit banner left in place)%s", s.ID, current, nextID, err, why, end)
}

func (s *Session) noteClaudeBusyDeferralLocked(now time.Time, reason string, bg int, current, nextID string) (waitStarted, reasonChanged bool) {
	fo := &s.claudeFO
	if fo.retries > 0 {
		fo.retries--
	}
	if waitStarted = fo.info.WaitState == ""; waitStarted {
		fo.info.WaitSince = now
		fo.waitNoticeAt, fo.waitNoticeIdleSeen = time.Time{}, false
	}
	reasonChanged = !waitStarted && fo.info.WaitReason != reason
	fo.info.WaitState = claudeWaitStateText(reason)
	fo.info.WaitNextAt = now.Add(claudeFailoverWaitRecheck)
	fo.info.WaitTarget = nextID
	fo.info.noteInputBoxStart(reason, now)
	fo.info.WaitReason, fo.info.WaitBgTasks = reason, bg
	fo.info.WaitFrom, fo.info.LimitConfirmed = current, true
	fo.info.WaitRelaunch = false
	fo.contWaiting = false
	fo.info.WaitNextAt = claudeNextCheckAt(fo.info, now)
	s.armClaudeForceTimerLocked(now)
	return waitStarted, reasonChanged
}

func (s *Session) noteClaudeSwitchHardFailureLocked(err error) (waitEnded bool) {
	fo := &s.claudeFO
	waitEnded = fo.info.WaitState != ""
	fo.info.clearWait()
	fo.busyDeferLogged = false
	fo.resetLogMemory()
	fo.info.LastFailure, fo.info.FailedAt = claudeSwitchFailureReason(err), claudeFailoverNow()
	fo.info.UsageBack, fo.info.UsageBackAt = false, time.Time{}
	return waitEnded
}

func (s *Session) logClaudeBusyDeferral(waitStarted, reasonChanged bool, current, nextID, reason string, bg int) {
	switch {
	case waitStarted:
		log.Printf("[terminal/claude-failover] session %s: switch %s -> %s deferred: tool running, background work dialog, or input box not provably empty (claude is working, a draft is typed, or the screen is not readable; the limit banner stays); waiting for an idle claude, checking every %s (reason: %s, background tasks: %d)", s.ID, current, nextID, claudeFailoverWaitRecheck, reason, bg)
	case reasonChanged:
		log.Printf("[terminal/claude-failover] session %s: switch %s -> %s still waits; the reason is now %s (background tasks: %d)", s.ID, current, nextID, reason, bg)
	}
}

type claudeTranscriptLimit struct {
	markHooks bool
	text      string
	resetAt   time.Time
}

type claudeTranscriptEntry struct {
	Type        string `json:"type"`
	APIError    bool   `json:"isApiErrorMessage"`
	Error       string `json:"error"`
	Timestamp   string `json:"timestamp"`
	QuotaLimits struct {
		ResetsAt int64 `json:"resetsAt"`
	} `json:"quotaLimits"`
	Message struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
}

var claudeResetHintPattern = lazyRe(`(?i)resets (\d{1,2})(?::(\d{2}))?\s?([ap])m \(([A-Za-z0-9_+/-]+)\)`)

func findClaudeTranscript(claudeHome, sid string) string {
	if !ValidAgentSessionID(sid) {
		return ""
	}
	projects := filepath.Join(claudeHome, "projects")
	dirs, err := os.ReadDir(projects)
	if err != nil {
		return ""
	}
	var best string
	var bestMod time.Time
	for _, d := range dirs {
		p := filepath.Join(projects, d.Name(), sid+".jsonl")
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && (best == "" || fi.ModTime().After(bestMod)) {
			best, bestMod = p, fi.ModTime()
		}
	}
	return best
}

func claudeTranscriptPresentIn(configDirs []string, sid string) bool {
	for _, dir := range configDirs {
		if findClaudeTranscript(dir, sid) != "" {
			return true
		}
	}
	return false
}

func readClaudeTranscriptTail(claudeHome, sid string) []byte {
	return readClaudeFileTail(findClaudeTranscript(claudeHome, sid))
}

func readClaudeFileTail(best string) []byte {
	f, err := os.Open(best)
	if err != nil {
		return nil
	}
	defer f.Close()
	end, _ := f.Seek(0, io.SeekEnd)
	off := max(end-claudeTranscriptTailMax, 0)
	buf := make([]byte, claudeTranscriptTailMax)
	n, _ := f.ReadAt(buf, off)
	buf = buf[:n]
	if off > 0 {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return nil
		}
		buf = buf[i+1:]
	}
	return buf
}

func scanClaudeTranscriptLimit(tail []byte, notBefore time.Time) (claudeTranscriptLimit, bool) {
	for end := len(tail); end > 0; {
		start := bytes.LastIndexByte(tail[:end], '\n') + 1
		line := tail[start:end]
		end = start - 1
		e, ok := claudeTranscriptRateLimitEntry(line)
		if !ok {
			continue
		}
		return claudeTranscriptHit(e, notBefore)
	}
	return claudeTranscriptLimit{}, false
}

func claudeTranscriptRateLimitEntry(line []byte) (e claudeTranscriptEntry, ok bool) {
	if !bytes.Contains(line, []byte(`"isApiErrorMessage"`)) || json.Unmarshal(line, &e) != nil || !e.APIError || e.Error != "rate_limit" {
		return claudeTranscriptEntry{}, false
	}
	return e, true
}

func claudeTranscriptHit(e claudeTranscriptEntry, notBefore time.Time) (claudeTranscriptLimit, bool) {
	at, err := time.Parse(time.RFC3339Nano, e.Timestamp)
	if err != nil || at.Before(notBefore) {
		return claudeTranscriptLimit{}, false
	}
	var text string
	if len(e.Message.Content) > 0 {
		text = e.Message.Content[0].Text
	}
	if ClassifyProviderQuota(text) == QuotaRateLimited {
		return claudeTranscriptLimit{}, false
	}
	hit := claudeTranscriptLimit{text: text}
	if e.QuotaLimits.ResetsAt > 0 {
		hit.resetAt = time.Unix(e.QuotaLimits.ResetsAt, 0)
	} else {
		hit.resetAt = parseClaudeResetHint(text, at)
	}
	return hit, true
}

func parseClaudeResetHint(text string, ref time.Time) time.Time {
	m := claudeResetHintPattern().FindStringSubmatch(text)
	if m == nil {
		return time.Time{}
	}
	hour, _ := strconv.Atoi(m[1])
	minute := 0
	if m[2] != "" {
		minute, _ = strconv.Atoi(m[2])
	}
	if hour < 1 || hour > 12 || minute > 59 {
		return time.Time{}
	}
	hour %= 12
	if strings.EqualFold(m[3], "p") {
		hour += 12
	}
	loc, err := time.LoadLocation(m[4])
	if err != nil {
		return time.Time{}
	}
	r := ref.In(loc)
	t := time.Date(r.Year(), r.Month(), r.Day(), hour, minute, 0, 0, loc)
	if !t.After(r) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

func claudeTranscriptConfirm(store *ClaudeAccountStore, sid string, latchAt time.Time) (claudeTranscriptLimit, bool) {
	notBefore := latchAt.Add(-claudeTranscriptSlack)
	for waited := time.Duration(0); ; waited += claudeTranscriptRetryStep {
		tail := claudeTranscriptTail(store.claudeHome, sid)
		if hit, ok := scanClaudeTranscriptLimit(tail, notBefore); ok {
			return hit, true
		}
		if tail == nil || waited >= claudeTranscriptRetryWindow {
			return claudeTranscriptLimit{}, false
		}
		claudeTranscriptSleep(claudeTranscriptRetryStep)
	}
}

func pickClaudeNext(store *ClaudeAccountStore, cands []ClaudeAccountCandidate, now time.Time, attempted []string, current string, load map[string]int, perMax int, onSkip capSkipFunc) (next ClaudeAccount, attemptedOut []string, ok bool) {
	exclude := append(append([]string(nil), attempted...), current)
	spent := map[string]bool{}
	for _, c := range cands {
		if c.Email != "" && slices.Contains(exclude, c.Account.ID) {
			spent[c.Email] = true
		}
	}
	for _, c := range cands {
		if spent[c.Email] {
			exclude = append(exclude, c.Account.ID)
		}
	}
	full := claudeCapFull(store, cands, now, exclude, load, perMax, onSkip)
	for {
		n, found := claudePickUnderCap(cands, now, exclude, full, load)
		if !found {
			return ClaudeAccount{}, attempted, false
		}
		if err := store.VerifyGoverned(n); err != nil {
			log.Printf("[terminal/claude-failover] skipping account %q: %v", n.ID, err)
			attempted = addClaudeAttempt(attempted, n.ID)
			exclude = append(exclude, n.ID)
			continue
		}
		return n, attempted, true
	}
}

func claudePickUnderCap(cands []ClaudeAccountCandidate, now time.Time, exclude []string, full []claudeFullAccount, load map[string]int) (ClaudeAccount, bool) {
	skip := append([]string(nil), exclude...)
	for _, f := range full {
		skip = append(skip, f.c.Account.ID)
	}
	if n, found := selectClaudeAccount(cands, now, skip, "", load); found {
		return n, true
	}
	return claudeMostHeadroom(full, exclude)
}

type claudeFullAccount struct {
	c    ClaudeAccountCandidate
	head float64
}

func claudeCapFull(store *ClaudeAccountStore, cands []ClaudeAccountCandidate, now time.Time, exclude []string, load map[string]int, perMax int, onSkip capSkipFunc) []claudeFullAccount {
	if load == nil {
		return nil
	}
	skip := func(account string, load, limit int) {
		log.Printf("[terminal/claude-failover] account %q skipped: %d sessions, cap %d", account, load, limit)
	}
	if onSkip != nil {
		skip = onSkip
	}
	gs, byID := rebalanceGroups(store.rebalanceAccounts(cands, now))
	ld := newRebalanceLoad(gs, byID, load, perMax)
	var out []claudeFullAccount
	for _, c := range cands {
		g := byID[c.Account.ID]
		if g.rep == nil || slices.Contains(exclude, c.Account.ID) || !claudeSelectable(c, now) || !ld.full(g) {
			continue
		}
		left := 0.0
		if score, known := claudeUsageScore(c.Usage); known {
			left = 100 - score
		}
		skip(c.Account.ID, ld.by[g], ld.cap)
		out = append(out, claudeFullAccount{c: c, head: claudeHeadroom(left, ld.by[g])})
	}
	return out
}

func claudeMostHeadroom(full []claudeFullAccount, exclude []string) (ClaudeAccount, bool) {
	var best claudeFullAccount
	found := false
	for _, f := range full {
		if slices.Contains(exclude, f.c.Account.ID) {
			continue
		}
		if !found {
			best, found = f, true
			continue
		}
		c := claudeHeadroomCmp(f.c.Account.LastResort, f.head, best.c.Account.LastResort, best.head)
		if c < 0 || (c == 0 && claudeAccountLess(f.c.Account, best.c.Account)) {
			best = f
		}
	}
	return best.c.Account, found
}

func (s *Session) execClaudeSwitch(next ClaudeAccount, sid, shellPref, prompt string, manual bool) error {
	return s.execClaudeSwitchFor(next, sid, shellPref, prompt, manual, nil)
}

func (s *Session) execClaudeSwitchFor(next ClaudeAccount, sid, shellPref, prompt string, manual bool, stop *claudeLimitStop) error {
	return s.execClaudeSwitchWith(next, sid, shellPref, prompt, true, manual, stop)
}

func (s *Session) execClaudeSwitchLimit(next ClaudeAccount, sid, shellPref, prompt string, manual bool, stop *claudeLimitStop) error {
	return s.execClaudeSwitchRoute(next, sid, shellPref, prompt, true, manual, stop, claudeExitLimit)
}

func (s *Session) execClaudeSwitchNoPrompt(next ClaudeAccount, sid, shellPref string, manual bool) error {
	return s.execClaudeSwitchWith(next, sid, shellPref, "", false, manual, nil)
}

func buildClaudeSwitchResume(ag Agent, f ShellFamily, sid, prompt, mode string, withPrompt bool) (string, error) {
	var resume string
	var ok bool
	if withPrompt {
		resume, ok = ag.BuildResumeWithPromptMode(f, sid, prompt, mode)
	} else {
		resume, ok = ag.BuildResumeMode(f, sid, mode)
	}
	switch {
	case ok:
		return resume, nil
	case withPrompt:
		return "", errors.New("cannot build the claude resume command (invalid conversation id or continue prompt)")
	}
	return "", errors.New("cannot build the claude resume command (invalid conversation id)")
}

func (s *Session) claudeSwitchAgent(f ShellFamily, mode string) (Agent, string) {
	ag, _ := AgentByID(claudeAgentID)
	ag = s.claudeAgentWithModel(ag)
	l, adopted := s.claudeLaunchForRestore(ag)
	if !adopted || len(l.args) == 0 {
		return ag, mode
	}
	args, _ := sanitizeClaudeArgs(withClaudePermissionMode(l.args, mode))
	args = claudeArgsWithoutLaunchSettings(ag.serveSettings, args)
	var b strings.Builder
	b.WriteString(ag.Launch)
	for _, tok := range args {
		b.WriteByte(' ')
		b.WriteString(QuoteForShell(f, tok))
	}
	ag.Launch = b.String()
	return ag, ""
}

func (s *Session) claudeSwitchLines(next ClaudeAccount, f ShellFamily, ag Agent, sid, prompt, mode string, withPrompt bool, stop *claudeLimitStop) (claudeResumeLines, error) {
	resume, err := buildClaudeSwitchResume(ag, f, sid, prompt, mode, withPrompt)
	if err != nil {
		return claudeResumeLines{}, err
	}
	store := ActiveClaudeAccountStore()
	lines := claudeResumeLines{plain: store.ClaudeLaunchCommandWindow(f, next, s.claudeRecordedEnvCommand(f, resume), s.WindowAgentBudget())}
	if stop == nil {
		return lines, nil
	}
	build := func(p string) string {
		r, ok := ag.BuildResumeWithPromptMode(f, sid, p, mode)
		if !ok {
			return ""
		}
		return store.ClaudeLaunchCommandWindow(f, next, s.claudeRecordedEnvCommand(f, r), s.WindowAgentBudget())
	}
	if stop.manual {
		lines.stopped = build(claudeSwitchStopPrompt(prompt))
	}
	if withPrompt {
		lines.sub = build(prompt + " " + claudeSubagentsStoppedSentence)
		if stop.manual {
			lines.stoppedSub = build(claudeSwitchStopPrompt(prompt) + " " + claudeSubagentsStoppedSentence)
		}
	}
	return lines, nil
}

func (s *Session) execClaudeSwitchWith(next ClaudeAccount, sid, shellPref, prompt string, withPrompt, manual bool, stop *claudeLimitStop) error {
	return s.execClaudeSwitchRoute(next, sid, shellPref, prompt, withPrompt, manual, stop, claudeExitPlain)
}

func (s *Session) execClaudeSwitchRoute(next ClaudeAccount, sid, shellPref, prompt string, withPrompt, manual bool, stop *claudeLimitStop, route claudeExitRoute) error {
	if err := s.claudeRelaunchPreflight(); err != nil {
		return err
	}
	f := RunningShellFamily(shellPref, runtime.GOOS)
	if withPrompt && f == ShellPOSIX {
		if err := CheckPromptForPOSIXTyping(prompt); err != nil {
			log.Printf("[terminal/claude-failover] session %s: the continue prompt is not typed: %v", s.ID, err)
			withPrompt = false
		}
	}
	mode := s.claudeResumeMode(s.defaultClaudeDir(), sid)
	ag, mode := s.claudeSwitchAgent(f, mode)
	lines, err := s.claudeSwitchLines(next, f, ag, sid, prompt, mode, withPrompt, stop)
	if err != nil {
		return err
	}
	lines, withPrompt, freshSID := s.freshLaunchLines(route, next, sid, lines, withPrompt)
	defer s.holdClientInput()()
	s.snapshotMu.Lock()
	s.claudeFO.escSent = false
	s.claudeFO.draftOnShell = false
	s.snapshotMu.Unlock()
	skip, err := s.claudeExitKeysGuard(manual)
	if err != nil {
		return err
	}
	if !skip {
		if stop != nil && !stop.subagents {
			stop.subagents = claudeSubagentsNow(s)
		}
		if err := s.exitClaudeTUIRoute(manual, stop, route); err != nil {
			return err
		}
	}
	if err := s.execClaudeSwitchRouteClearLine(skip); err != nil {
		return err
	}
	if err := s.relaunchClaudeLine(lines.typed(stop), withPrompt); err != nil {
		return err
	}
	s.snapshotMu.Lock()
	s.agentRestoredAt = time.Now()
	s.snapshotMu.Unlock()
	s.adoptFreshLaunchSID(freshSID)
	s.snapshotMu.Lock()
	from := s.effectiveClaudeAccountLocked()
	s.snapshotMu.Unlock()
	answers := s.startClaudeRelaunchTrustWatch(from, next.ID)
	return s.verifyClaudeRelaunch(next, answers)
}

var claudeRelaunchPreflightHook func() error

func SetClaudeRelaunchPreflightForTest(fn func() error) (restore func()) {
	claudeSeamMu.Lock()
	prev := claudeRelaunchPreflightHook
	claudeRelaunchPreflightHook = fn
	claudeSeamMu.Unlock()
	return func() {
		claudeSeamMu.Lock()
		claudeRelaunchPreflightHook = prev
		claudeSeamMu.Unlock()
	}
}

func (s *Session) claudeRelaunchPreflight() error {
	claudeSeamMu.RLock()
	hook := claudeRelaunchPreflightHook
	claudeSeamMu.RUnlock()
	if hook != nil {
		if err := hook(); err != nil {
			return err
		}
	}
	if err := s.checkShellInference("claude"); err != nil {
		return err
	}
	return nil
}

func (s *Session) relaunchClaudeLine(line string, withPrompt bool) error {
	if err := s.claudeRelaunchPreflight(); err != nil {
		return err
	}
	if err := s.typeClaudeRelaunchLine(line); err != nil {
		return fmt.Errorf("type resume command: %w", err)
	}
	s.startAPIKeyProofForNewProcess()
	s.resetAPILimitSeen()
	if withPrompt {
		s.payContinueWithRelaunchLine()
	}
	return nil
}

func (s *Session) execClaudeSwitchRouteClearLine(skip bool) error {
	s.snapshotMu.Lock()
	escSent, draftOnShell := s.claudeFO.escSent, s.claudeFO.draftOnShell
	s.claudeFO.draftOnShell = false
	s.snapshotMu.Unlock()
	if skip || escSent || draftOnShell {
		return s.clearShellLine()
	}
	return nil
}

const (
	claudeRelaunchPolls       = 20
	claudeRelaunchPollSpacing = time.Second
)

type claudeWrongAccountError struct{ target, running string }

func (e claudeWrongAccountError) Error() string {
	running := "an unregistered config dir"
	if e.running != "" {
		running = fmt.Sprintf("account %q", e.running)
	}
	return fmt.Sprintf("%s: it runs on %s, the target is %q", ErrClaudeSwitchWrongAccount, running, e.target)
}

func (e claudeWrongAccountError) Is(target error) bool { return target == ErrClaudeSwitchWrongAccount }

const claudeRelaunchTrustPolls = 30

func claudeRelaunchTrustDialogOpen(s *Session) bool {
	screen, ok := claudeScreenFresh(s)
	return ok && readClaudeTrustDialog(screen).shown
}

func (s *Session) verifyClaudeRelaunch(next ClaudeAccount, trustAnswers bool) error {
	if !claudeOSVerifiesState {
		return nil
	}
	waits, trustWaits := 0, 0
	for {
		if p := claudeSessionStateFresh(s); p.status == claudeProbeFound {
			return s.verifyClaudeRelaunchAccount(p, next)
		}
		if claudeRelaunchTrustDialogOpen(s) {
			if s.claudeRelaunchTrustGivesUp(next, trustAnswers, trustWaits) {
				return nil
			}
			trustWaits++
		} else {
			waits++
			if waits >= claudeRelaunchPolls {
				break
			}
		}
		sleepFunc(claudeRelaunchPollSpacing)
	}
	log.Printf("[terminal/claude-failover] session %s: the relaunched claude showed no session file within %d s: its account is not confirmed", s.ID, int(claudeRelaunchPolls*claudeRelaunchPollSpacing/time.Second))
	return nil
}

func (s *Session) verifyClaudeRelaunchAccount(p claudeProbe, next ClaudeAccount) error {
	running := claudeAccountForProbeDir(p.configDir)
	if running == next.ID {
		return nil
	}
	log.Printf("[terminal/claude-failover] session %s: after the relaunch claude runs on account %q, not on the target %q: the switch did not take effect", s.ID, running, next.ID)
	return claudeWrongAccountError{target: next.ID, running: running}
}

func (s *Session) claudeRelaunchTrustGivesUp(next ClaudeAccount, trustAnswers bool, trustWaits int) bool {
	if !trustAnswers {
		log.Printf("[terminal/claude-failover] session %s: the relaunched claude shows the folder trust dialog and no key is sent for it: its account %q is not confirmed until the dialog is answered in the pane", s.ID, next.ID)
		return true
	}
	if trustWaits >= claudeRelaunchTrustPolls {
		log.Printf("[terminal/claude-failover] session %s: the relaunched claude still shows the folder trust dialog after %d s: its account %q is not confirmed", s.ID, int(claudeRelaunchTrustPolls*claudeRelaunchPollSpacing/time.Second), next.ID)
		return true
	}
	return false
}

const claudeHeldInputMax = 64 << 10

func (s *Session) holdClientInput() (release func()) {
	s.inputMu.Lock()
	s.inputHolds++
	s.inputMu.Unlock()
	return s.releaseHeldInput
}

func (s *Session) releaseHeldInput() {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	s.inputHolds--
	if s.inputHolds > 0 || len(s.inputQ) == 0 {
		return
	}
	q := s.inputQ
	s.inputQ = nil
	if _, err := s.Write(q); err != nil {
		log.Printf("[terminal/claude-failover] session %s: type %d held keystrokes: %v", s.ID, len(q), err)
	}
	at := now()
	s.snapshotMu.Lock()
	s.operatorKeyAt = at
	s.snapshotMu.Unlock()
}

func (s *Session) clientInputHeld() bool {
	if !s.inputMu.TryLock() {
		return true
	}
	defer s.inputMu.Unlock()
	return s.inputHolds > 0 || len(s.inputQ) > 0
}

func (s *Session) WriteInput(b []byte) (int, error) {
	s.noteClientStopKeys(b)
	s.clearClaudeExited()
	s.inputMu.Lock()
	if s.inputHolds == 0 {
		s.inputMu.Unlock()
		return s.Write(b)
	}
	defer s.inputMu.Unlock()
	room := claudeHeldInputMax - len(s.inputQ)
	if len(b) > room {
		log.Printf("[terminal/claude-failover] session %s: held keystrokes exceed %d bytes, dropping %d", s.ID, claudeHeldInputMax, len(b)-max(room, 0))
		b = b[:max(room, 0)]
	}
	s.inputQ = append(s.inputQ, b...)
	return len(b), nil
}

func (s *Session) sendEsc() error {
	if claudeTUIGone(s) || s.claudeExitKeysHeld() {
		return nil
	}
	s.snapshotMu.Lock()
	s.claudeFO.escSent = true
	s.snapshotMu.Unlock()
	if _, err := s.Write([]byte{0x1b}); err != nil {
		return fmt.Errorf("send Esc to claude: %w", err)
	}
	return nil
}

func (s *Session) clearShellLine() error {
	s.waitShellIdle()
	if err := s.sendCtrlC(); err != nil {
		return err
	}
	sleepFunc(claudeInterruptSpacing)
	return nil
}

func (s *Session) sendCtrlC() error {
	if _, err := s.Write([]byte{0x03}); err != nil {
		return fmt.Errorf("interrupt claude: %w", err)
	}
	return nil
}

func (s *Session) exitClaudeTUI(manual bool) error {
	return s.exitClaudeTUIFor(manual, nil)
}

func (s *Session) exitClaudeTUIFor(manual bool, stop *claudeLimitStop) error {
	return s.exitClaudeTUIRoute(manual, stop, claudeExitPlain)
}

func (s *Session) exitClaudeTUIRoute(manual bool, stop *claudeLimitStop, route claudeExitRoute) error {
	defer s.holdExitQuietRef()()
	if err := s.exitForcedHoldBack(manual, stop); err != nil {
		return err
	}
	if skip, err := s.claudeExitKeysGuard(manual); skip || err != nil {
		return err
	}
	if handled, err := s.exitClaudeOnUnverifiedOS(manual, stop); handled {
		return err
	}
	exited, signalled := s.exitClaudeViaSigtermTried(manual, stop)
	if exited {
		return nil
	}
	if done, err := s.exitClaudeTUIRouteScreen(manual, signalled); done {
		return err
	}
	s.noteClaudeExitPid()
	defer s.clearClaudeExitPid()
	if !manual {
		if err := exitClaudeAutoBusyCheckRoute(s, stop, route); err != nil {
			return err
		}
	}
	return s.exitClaudeRounds(manual, stop)
}

func (s *Session) exitClaudeTUIRouteScreen(manual, signalled bool) (done bool, err error) {
	if claudeRateLimitMenuNow(s) {
		return true, claudeMenuNoKeyError(manual, signalled)
	}
	if claudeLiveAgentFresh(s) != claudeAgentID {
		return true, s.exitClaudeBlind(manual)
	}
	if claudeExitScreenProof(s) {
		return true, nil
	}
	return false, nil
}

func (s *Session) exitForcedHoldBack(manual bool, stop *claudeLimitStop) error {
	if manual && stop != nil && stop.forced {
		why := s.claudeForceHoldBack()
		switch {
		case why != "" && !stop.overHold:
			return claudeBusyError{reason: "the forced switch waits: " + why}
		case stop.overHold:
			stop.draft = ""
			if why != "" {
				s.logClaudeForcedOver(why)
				stop.draft = s.claudeForceKeepDraft(why)
			}
			if stop.draft == "" {
				s.snapshotMu.Lock()
				stop.draft = s.claudeFO.forceDraft
				s.snapshotMu.Unlock()
			}
		}
	}
	return nil
}

func (s *Session) keepClaudeForcedDraft(stop *claudeLimitStop, err error) {
	if stop == nil || !stop.forced || stop.draft == "" || claudeForcedNoKey(err) {
		return
	}
	s.snapshotMu.Lock()
	s.claudeFO.forceDraft = stop.draft
	s.snapshotMu.Unlock()
}

func (s *Session) logClaudeForcedOver(hold string) {
	if hold == claudeWaitReasonQueuedMessage {
		log.Printf("[terminal/claude-failover] session %s: the forced switch goes on over %s (the countdown ended; SSG keeps the queued text that it can read and types it back into the box without Enter)", s.ID, claudeHoldPhrase(hold))
		return
	}
	if hold == claudeWaitReasonInputBox {
		log.Printf("[terminal/claude-failover] session %s: the forced switch goes on over %s (the countdown ended; SSG keeps a draft that it can read and puts it back)", s.ID, claudeHoldPhrase(hold))
		return
	}
	log.Printf("[terminal/claude-failover] session %s: the forced switch goes on over %s (the countdown ended)", s.ID, claudeHoldPhrase(hold))
}

func (s *Session) exitClaudeOnUnverifiedOS(manual bool, stop *claudeLimitStop) (handled bool, err error) {
	if stop == nil || claudeOSVerifiesState {
		return false, nil
	}
	if claudeRateLimitMenuNow(s) {
		return true, s.exitClaudeMenuUnverified(manual, stop)
	}
	if !manual {
		if why := s.claudeUnverifiedIdleProof(); why != "" {
			return true, claudeBusyError{reason: "the idle state of claude is not proven on this OS (" + why + ")"}
		}
		return true, s.exitClaudeUnverified()
	}
	if stop.forced {
		if exited, _ := s.exitClaudeViaSigtermTried(true, stop); exited {
			return true, nil
		}
		return true, s.exitClaudeForcedUnverified(stop)
	}
	return false, nil
}

func claudeMenuNoKeyError(manual, signalled bool) error {
	const why = "the rate-limit menu is open and claude cannot be ended by signal: no key is sent into the menu"
	if !manual {
		return claudeBusyError{reason: why}
	}
	return claudeNotExitedError{noKey: !signalled, reason: why}
}

func (s *Session) exitClaudeMenuUnverified(manual bool, stop *claudeLimitStop) error {
	if !manual {
		return claudeMenuNoKeyError(false, false)
	}
	exited, signalled := s.exitClaudeViaSigtermTried(true, stop)
	if exited {
		return nil
	}
	if !signalled {
		var gone bool
		if gone, signalled = s.exitClaudeMenuByProcess(stop); gone {
			return nil
		}
	}
	return claudeMenuNoKeyError(true, signalled)
}

func exitClaudeAutoBusyCheck(s *Session, stop *claudeLimitStop) error {
	return exitClaudeAutoBusyCheckRoute(s, stop, claudeExitPlain)
}

func exitClaudeAutoBusyCheckRoute(s *Session, stop *claudeLimitStop, route claudeExitRoute) error {
	switch {
	case claudeAutoBusyFor(s, stop):
		return claudeBusyError{reason: "claude is at work, or its state is unreadable"}
	case claudeInputDeferredForRoute(s, stop, route):
		return claudeBusyError{reason: "the input box is not provably empty"}
	case claudeDialogOpen(s):
		return claudeBusyError{reason: "a dialog is open"}
	}
	return nil
}

func (s *Session) exitClaudeRounds(manual bool, stop *claudeLimitStop) error {
	for round := 0; round < claudeExitRounds; round++ {
		if done, err := s.exitClaudeRound(round, manual, stop); done {
			var busy claudeBusyError
			if manual && errors.As(err, &busy) {
				return s.exitClaudeManualFinish(stop, false, busy.reason)
			}
			return err
		}
	}
	if manual {
		return s.exitClaudeManualFinish(stop, true, "")
	}
	return s.exitClaudeAutoFinish(stop)
}

func (s *Session) exitClaudeManualFinish(stop *claudeLimitStop, tryAnswer bool, reason string) error {
	if tryAnswer {
		gone, err := s.stopClaudeBackgroundWork(stop)
		if gone {
			return nil
		}
		var busy claudeBusyError
		if err != nil && !errors.As(err, &busy) {
			return err
		}
	}
	if claudeBackgroundDialogOpen(s) {
		if err := s.sendEsc(); err != nil {
			return err
		}
		sleepFunc(claudeInterruptSpacing)
		if claudeTUIGone(s) {
			return nil
		}
	}
	if s.claudeExitAbsent() {
		return claudeNotExitedError{absent: true, reason: "claude is no longer listed, but its process still runs"}
	}
	if reason == "" {
		reason = "claude did not exit after the exit keys"
	}
	return claudeNotExitedError{reason: reason}
}

func claudeTUIGone(s *Session) bool {
	if claudeLiveAgentFresh(s) == claudeAgentID {
		s.setClaudeExitAbsent(false)
		return claudeExitScreenProof(s)
	}
	if s.claudeShellProvenAlone() {
		s.setClaudeExitAbsent(false)
		return true
	}
	if s.claudeNotForeground() {
		s.setClaudeExitAbsent(false)
		return claudeExitScreenProof(s)
	}
	if s.claudeExitPidEnded() {
		s.setClaudeExitAbsent(false)
		return true
	}
	if claudeExitScreenProof(s) {
		s.setClaudeExitAbsent(false)
		return true
	}
	s.setClaudeExitAbsent(s.claudeExitPidKnown())
	return false
}

func (s *Session) exitClaudeBlindAutoGuard() error {
	if claudeSessionStateFresh(s).status != claudeProbeAbsent {
		return s.deferBlindAuto("the process probe cannot prove that claude is gone")
	}
	if !claudeScreenShowsShell(s) {
		return s.deferBlindAuto("the screen shows no shell prompt")
	}
	return nil
}

func (s *Session) deferBlindAuto(reason string) error {
	s.noteClaudeDeferral("the automatic switch", reason)
	return claudeBusyError{reason: reason}
}

func (s *Session) exitClaudeBlind(manual bool) error {
	if !manual {
		if err := s.exitClaudeBlindAutoGuard(); err != nil {
			return err
		}
	}
	s.noteClaudeExitPid()
	defer s.clearClaudeExitPid()
	if s.blindExitProven() {
		return nil
	}
	absent := claudeSessionStateFresh(s).status == claudeProbeAbsent
	proven, err := s.sendBlindInterrupts()
	if err != nil {
		return err
	}
	if proven {
		return nil
	}
	sleepFunc(claudeBlindWait)
	if absent && !s.blindExitProven() && !claudeScreenHasNoClaudeUI(s) {
		return blindExitUnprovenError(manual)
	}
	return nil
}

func (s *Session) sendBlindInterrupts() (proven bool, err error) {
	for i := 0; i < claudeBlindInterrupts; i++ {
		if i > 0 && s.blindExitProven() {
			return true, nil
		}
		if err := s.sendCtrlC(); err != nil {
			return false, err
		}
		if i < claudeBlindInterrupts-1 {
			sleepFunc(claudeInterruptSpacing)
		}
	}
	return false, nil
}

func blindExitUnprovenError(manual bool) error {
	reason := "no claude is listed, but the screen shows no shell prompt and no process of claude is known to have ended"
	if !manual {
		return claudeBusyError{keysSent: true, reason: reason}
	}
	return claudeNotExitedError{absent: true, reason: reason}
}

func (s *Session) blindExitProven() bool {
	if claudeExitScreenProof(s) {
		return true
	}
	if claudeSessionStateFresh(s).status != claudeProbeAbsent {
		return false
	}
	return claudeScreenShowsShell(s) || s.claudeKnownPidEnded() || claudePtyForeground(s) == claudeFgShell
}

func (s *Session) exitClaudeRound(round int, manual bool, stop *claudeLimitStop) (done bool, err error) {
	if round > 0 {
		if done, err := s.exitClaudeRoundEsc(manual, stop); done {
			return true, err
		}
	}
	if gone, err := s.exitClaudeCtrlC(stop); gone || err != nil {
		return true, err
	}
	if !manual {
		return false, nil
	}
	return s.exitClaudeTypeExit()
}

func (s *Session) exitClaudeRoundEsc(manual bool, stop *claudeLimitStop) (done bool, err error) {
	if gone, err := s.stopClaudeBackgroundWork(stop); gone || err != nil {
		return true, err
	}
	if !manual {
		if done, err := s.exitClaudeRecheckAuto(stop); done {
			return true, err
		}
	}
	if err := s.sendEsc(); err != nil {
		return true, err
	}
	sleepFunc(claudeInterruptSpacing)
	if claudeTUIGone(s) {
		return true, nil
	}
	return false, nil
}

func (s *Session) exitClaudeRecheckAuto(stop *claudeLimitStop) (done bool, err error) {
	if claudeTUIGone(s) {
		return true, nil
	}
	err = s.exitClaudeRecheckBusy(stop)
	if err == nil {
		return false, nil
	}
	for i := 0; i < claudeSlowExitRechecks; i++ {
		sleepFunc(claudeInterruptSpacing)
		if claudeTUIGone(s) {
			return true, nil
		}
	}
	return true, err
}

func (s *Session) exitClaudeRecheckBusy(stop *claudeLimitStop) error {
	busy, waiting := claudeAutoBusyDetailFor(s, stop)
	if !busy {
		return nil
	}
	if waiting || claudeBackgroundDialogOpen(s) {
		if err := s.sendEsc(); err != nil {
			return err
		}
		sleepFunc(claudeInterruptSpacing)
		return claudeBusyError{reason: "background work is running (the dialog was closed with Stay)"}
	}
	return claudeBusyError{keysSent: true, reason: "claude is at work (a turn or a tool runs)"}
}

func claudeBackgroundDialogOpen(s *Session) bool {
	screen, ok := claudeScreenFresh(s)
	return ok && claudeBackgroundDialogShown(screen)
}

func (s *Session) exitClaudeCtrlC(stop *claudeLimitStop) (gone bool, err error) {
	for i := 0; i < claudeInterruptAttempts; i++ {
		if s.claudeExitKeysHeld() {
			return false, nil
		}
		if err := s.sendCtrlC(); err != nil {
			return false, err
		}
		sleepFunc(claudeInterruptSpacing)
		if claudeTUIGone(s) {
			return true, nil
		}
		if gone, err := s.stopClaudeBackgroundWork(stop); gone || err != nil {
			return gone, err
		}
	}
	return false, nil
}

func (s *Session) exitClaudeTypeExit() (done bool, err error) {
	if claudeTurnInFlight(s) {
		return false, nil
	}
	if s.claudeExitKeysHeld() {
		return false, nil
	}
	if claudeDialogOpen(s) {
		return false, nil
	}
	if err := InjectDraft(s, "/exit"); err != nil {
		return true, fmt.Errorf("type /exit: %w", err)
	}
	s.setDraftOnShell(true)
	sleepFunc(claudeExitSubmitDelay)
	if claudeTUIGone(s) {
		return true, nil
	}
	if s.claudeEnterBlocked() {
		return false, nil
	}
	if _, err := s.Write([]byte{'\r'}); err != nil {
		return true, fmt.Errorf("confirm /exit: %w", err)
	}
	s.setDraftOnShell(false)
	for i := 0; i < claudeExitRechecks; i++ {
		sleepFunc(claudeInterruptSpacing)
		if claudeTUIGone(s) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Session) exitClaudeAutoFinish(stop *claudeLimitStop) error {
	if gone, err := s.stopClaudeBackgroundWork(stop); gone || err != nil {
		return err
	}
	dialog := claudeBackgroundDialogOpen(s)
	if err := s.sendEsc(); err != nil {
		return err
	}
	sleepFunc(claudeInterruptSpacing)
	if claudeTUIGone(s) {
		return nil
	}
	if dialog {
		return claudeBusyError{reason: "background work is running (the dialog was closed with Stay)"}
	}
	return claudeBusyError{keysSent: true, reason: "claude did not exit after the key rounds"}
}

func (s *Session) commitClaudeSwitch(from, to string, at time.Time, manual bool, attempted []string) {
	s.snapshotMu.Lock()
	s.commitClaudeSwitchLocked(from, to, at, manual, attempted)
	s.snapshotMu.Unlock()
	if s.hub != nil {
		if err := s.hub.writeManifest(); err != nil {
			log.Printf("[terminal/claude-failover] session %s: persist account binding: %v", s.ID, err)
		}
	}
	how := "auto"
	if manual {
		how = "manual"
	}
	log.Printf("[terminal/claude-failover] session %s: claude account %s -> %s (%s)", s.ID, from, to, how)
}

func (s *Session) commitClaudeSwitchLocked(from, to string, at time.Time, manual bool, attempted []string) {
	s.ClaudeAccount = to
	s.claudeLaunch = claudeServeLaunch{}
	fo := &s.claudeFO
	fo.endEpisode()
	fo.confirmedAt = time.Time{}
	fo.info = ClaudeFailoverInfo{FromAccount: from, ToAccount: to, SwitchedAt: at}
	fo.lastSwitchAt = at
	fo.episodeAt = at
	fo.cooldownUntil = time.Time{}
	fo.retryable, fo.retries, fo.budgetRearmed, fo.refusedWhy = false, 0, false, ""
	fo.hold = claudeSwitchHold{}
	fo.lastDeferral = ""
	fo.noTargetLogged = false
	if !manual {
		fo.attempted = addClaudeAttempt(attempted, to)
	}
	s.clearQuotaLatchLocked()
	s.settleLimitEpisodeLocked()
}

type ClaudeSwitchResult struct {
	FromAccount string
	ToAccount   string
	Resumed     bool
	Held        bool
	Warning     string
}

func (s *Session) SwitchClaudeAccount(accountID string) (ClaudeSwitchResult, error) {
	warn := claudeSwitchTargetWarning(accountID)
	res, err := s.switchClaudeAccount(accountID, true)
	if err != nil {
		s.snapshotMu.Lock()
		from := s.effectiveClaudeAccountLocked()
		s.snapshotMu.Unlock()
		s.logClaudeManualSwitchFailure(from, accountID, err)
		return res, err
	}
	res.Warning = warn
	return res, nil
}

func claudeSwitchTargetWarning(accountID string) string {
	store := ActiveClaudeAccountStore()
	if store == nil {
		return ""
	}
	a, err := store.Get(accountID)
	if err != nil {
		return ""
	}
	until, out := claudeAccountExhaustedNow(store, a, claudeFailoverNow())
	if !out {
		return ""
	}
	return fmt.Sprintf("account %s is at its usage limit until %s", accountID, until.Format(time.RFC3339))
}

func logClaudeSwitchOutcome(pane, kind, from, to, result string, dialog bool, answeredBy string, took time.Duration) {
	seen := "no"
	if dialog {
		seen = "yes"
	}
	if answeredBy == "" {
		answeredBy = "none"
	}
	log.Printf("[terminal/claude-failover] switch outcome: pane=%s kind=%s from=%s to=%s result=%s dialog=%s answered=%s took=%dms", pane, kind, from, to, result, seen, answeredBy, took.Milliseconds())
}

func claudeSwitchResultClass(res ClaudeSwitchResult, err error) string {
	switch {
	case errors.Is(err, ErrClaudeSwitchBusy), errors.As(err, new(claudeBusyError)):
		return "busy"
	case err != nil:
		return "error"
	case res.Held:
		return "held"
	}
	return "ok"
}

func (s *Session) SwitchClaudeAccountAuto(accountID string) (ClaudeSwitchResult, error) {
	return s.switchClaudeAccount(accountID, false)
}

func (s *Session) execClaudeSwitchKind(next ClaudeAccount, sid, shellPref, prompt string, manual bool, stop *claudeLimitStop) error {
	if manual || s.QuotaKindSnapshot() != QuotaNone || s.claudeContinueOwed() {
		return s.execClaudeSwitchFor(next, sid, shellPref, prompt, manual, stop)
	}
	return s.execClaudeSwitchNoPrompt(next, sid, shellPref, manual)
}

func (s *Session) switchClaudeAccount(accountID string, manual bool) (ClaudeSwitchResult, error) {
	start := time.Now()
	res, err := s.runClaudeSwitchAccount(accountID, manual)
	kind, from := "auto", res.FromAccount
	if manual {
		kind = "manual"
	}
	if from == "" {
		s.snapshotMu.Lock()
		from = s.effectiveClaudeAccountLocked()
		s.snapshotMu.Unlock()
	}
	s.noteSwitchOutcome(kind, from, accountID, claudeSwitchResultClass(res, err), time.Since(start))
	return res, err
}

func (s *Session) runClaudeSwitchAccount(accountID string, manual bool) (ClaudeSwitchResult, error) {
	if s.apiFallbackRunning() {
		return ClaudeSwitchResult{}, ErrClaudeSwitchBusy
	}
	sid, shellPref, current, err := s.claudeSwitchSnapshot(accountID)
	if err != nil {
		return ClaudeSwitchResult{}, err
	}
	acct, settings, err := validateClaudeSwitchTarget(accountID, current)
	if err != nil {
		return ClaudeSwitchResult{}, err
	}

	if res, held := s.manualClickHeld(manual, current, accountID); held {
		return res, nil
	}

	if !s.tryClaudeSwitchRun(manual) {
		return ClaudeSwitchResult{}, ErrClaudeSwitchBusy
	}
	defer func() {
		s.snapshotMu.Lock()
		s.claudeFO.running = false
		s.snapshotMu.Unlock()
	}()
	current = s.claudeSwitchReread()
	if current == accountID {
		return ClaudeSwitchResult{}, fmt.Errorf("%w: %q", ErrClaudeSwitchSame, accountID)
	}
	restoreAPI := s.dropAPIFallbackForSwitch()

	res := ClaudeSwitchResult{FromAccount: current, ToAccount: accountID}
	dormant := s.isDormant()
	if !dormant {
		if held, done, err := s.runClaudeSwitchExec(acct, sid, shellPref, settings.ContinuePrompt, current, accountID, manual); done {
			restoreAPI()
			return held, err
		}
		res.Resumed = true
	}
	s.commitClaudeSwitch(current, accountID, claudeFailoverNow(), manual, nil)
	if dormant {
		res.Resumed = s.startDormantAfterSwitch(accountID)
	}
	return res, nil
}

func (s *Session) manualClickHeld(manual bool, current, accountID string) (ClaudeSwitchResult, bool) {
	if !manual {
		return ClaudeSwitchResult{}, false
	}
	return s.holdTargetOfManualClick(current, accountID)
}

func (s *Session) tryClaudeSwitchRun(manual bool) bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	busy := s.claudeFO.running || (!manual && s.claudeFO.hold.target != "")
	if !busy {
		s.claudeFO.running = true
	}
	return !busy
}

func (s *Session) claudeSwitchReread() string {
	s.snapshotMu.Lock()
	s.claudeFO.exitPathWhy = ""
	s.snapshotMu.Unlock()
	s.snapshotMu.Lock()
	current := s.effectiveClaudeAccountLocked()
	s.snapshotMu.Unlock()
	return current
}

func (s *Session) runClaudeSwitchExec(acct ClaudeAccount, sid, shellPref, prompt, current, accountID string, manual bool) (res ClaudeSwitchResult, done bool, err error) {
	var stop *claudeLimitStop
	if manual {
		stop = &claudeLimitStop{from: current, to: accountID, manual: true}
	}
	err = s.execClaudeSwitchKind(acct, sid, shellPref, prompt, manual, stop)
	if err == nil {
		return ClaudeSwitchResult{}, false, nil
	}
	if manual && (errors.Is(err, ErrClaudeNotExited) || errors.Is(err, ErrClaudeBusy)) {
		return s.holdClaudeSwitchRefused(current, accountID, err, stop), true, nil
	}
	return ClaudeSwitchResult{}, true, err
}

func (s *Session) holdClaudeSwitchRefused(current, accountID string, err error, stop *claudeLimitStop) ClaudeSwitchResult {
	held := s.holdManualSwitch(current, accountID)
	var notExited claudeNotExitedError
	if errors.As(err, &notExited) && notExited.absent {
		s.noteHoldGoneSeen(accountID)
	}
	if stop != nil && stop.stopped {
		s.noteHoldStoppedWork(accountID)
	}
	return held
}

func (s *Session) startDormantAfterSwitch(to string) bool {
	if s.hub == nil || !s.hub.AutoRestore() {
		return false
	}
	if err := s.hub.liveCapRefusal(s.ID); err != nil {
		log.Printf("[terminal/claude-failover] session %s: the dormant pane is bound to %s but not started now (%v); claude resumes on %s when the pane is next made live", s.ID, to, err, to)
		return false
	}
	if err := s.EnsureLiveFrom("claude account switch of a dormant pane"); err != nil {
		log.Printf("[terminal/claude-failover] session %s: the dormant pane is bound to %s but could not start now: %v; claude resumes on %s when the pane is next made live", s.ID, to, err, to)
		return false
	}
	r := s.AgentResumed()
	return r != nil && *r
}

func (s *Session) claudeSwitchSnapshot(accountID string) (sid, shellPref, current string, err error) {
	if !ValidClaudeAccountID(accountID) {
		return "", "", "", fmt.Errorf("%w: account id must match ^[a-z0-9][a-z0-9-]{0,31}$", ErrClaudeAccountInvalid)
	}
	s.snapshotMu.Lock()
	agent, sid, shellPref, current := s.Agent, s.AgentSessionID, s.ShellPref, s.effectiveClaudeAccountLocked()
	s.snapshotMu.Unlock()
	if agent != claudeAgentID {
		return "", "", "", ErrClaudeSwitchNotClaude
	}
	if !ValidAgentSessionID(sid) {
		return "", "", "", ErrClaudeSwitchNoSession
	}
	return sid, shellPref, current, nil
}

func validateClaudeSwitchTarget(accountID, current string) (ClaudeAccount, ClaudeAccountSettings, error) {
	store := ActiveClaudeAccountStore()
	acct, err := store.Get(accountID)
	if err != nil {
		return ClaudeAccount{}, ClaudeAccountSettings{}, err
	}
	if !acct.Enabled {
		return ClaudeAccount{}, ClaudeAccountSettings{}, fmt.Errorf("%w: %q", ErrClaudeSwitchDisabled, accountID)
	}
	if !store.Identity(acct).SignedIn {
		return ClaudeAccount{}, ClaudeAccountSettings{}, fmt.Errorf("%w: %q", ErrClaudeSwitchSignedOut, accountID)
	}
	if err := store.VerifyGoverned(acct); err != nil {
		return ClaudeAccount{}, ClaudeAccountSettings{}, err
	}
	if current == accountID {
		return ClaudeAccount{}, ClaudeAccountSettings{}, fmt.Errorf("%w: %q", ErrClaudeSwitchSame, accountID)
	}
	settings, err := store.Settings()
	if err != nil {
		return ClaudeAccount{}, ClaudeAccountSettings{}, err
	}
	return acct, settings, nil
}

func (h *Hub) ClaudeAccountLoad() map[string]int {
	h.mu.RLock()
	sessions := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.RUnlock()
	load := map[string]int{}
	for _, s := range sessions {
		s.snapshotMu.Lock()
		if s.Agent == claudeAgentID && !s.dormant {
			load[s.effectiveClaudeAccountLocked()]++
		}
		s.snapshotMu.Unlock()
	}
	return load
}

func (s *Session) ClaudeFailoverEligible() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.claudeFailoverBlockLocked() == ""
}

func (s *Session) AgentOriginSnapshot() string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.agentOrigin
}

func (s *Session) retryClaudeFailover(now time.Time) {
	s.clearClaudeRefusalIfStateChanged()
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	waiting := fo.info.WaitState != "" && !fo.contWaiting
	due, ended, giveUpHanded := false, "", false
	switch {
	case fo.running, fo.hold.target != "":
	case waiting:
		due, ended = s.claudeWaitDueLocked(now)
		if due {
			fo.info.WaitNextAt = now.Add(claudeFailoverWaitRecheck)
		}
	default:
		due, giveUpHanded = s.claudeRetryDueLocked(now)
	}
	if due {
		fo.retries++
	}
	if giveUpHanded {
		claudeGiveUpEnding(s)
		s.endClaudeFailoverLocked(true)
		fo.contGivenBack = fo.debtOwedLocked()
	}
	s.snapshotMu.Unlock()
	if ended != "" {
		log.Printf("[terminal/claude-failover] session %s: the wait for an idle claude ended: %s", s.ID, ended)
	}
	if giveUpHanded {
		log.Printf("[terminal/claude-failover] session %s: the failover of a pane that is owed a continue cannot confirm the limit and its retries are spent: the continue is owed in place", s.ID)
		claudeGiveBackDone(s)
		return
	}
	if due {
		s.logClaudeRetry(waiting)
		s.maybeStartClaudeFailover()
	}
}

func (s *Session) logClaudeRetry(waiting bool) {
	if !waiting && s.noteClaudeRetryLog() {
		log.Printf("[terminal/claude-failover] session %s: retrying the failed account switch (the next retries of this episode are logged only when the reason of the failure changes)", s.ID)
	}
}

func (s *Session) noteClaudeRetryLog() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	fo := &s.claudeFO
	key := fmt.Sprintf("%d|%s", fo.limitEpisodeAt.UnixNano(), fo.info.LastFailure)
	if key == fo.retryLogKey {
		return false
	}
	fo.retryLogKey = key
	return true
}

var claudeGiveBackDone = func(*Session) {}

var claudeGiveUpEnding = func(*Session) {}

const (
	claudeHoldReset       = "reset"
	claudeHoldUnconfirmed = "unconfirmed"
	claudeHoldDoubt       = "doubt"
)

func (fo *claudeFailoverState) noteContinueHeldLocked(now time.Time, reason string) {
	fo.info.ContinueHeld, fo.info.ContinueHeldReason = true, reason
	if fo.info.ContinueHeldSince.IsZero() {
		fo.info.ContinueHeldSince = now
	}
}

func (s *Session) givenBackHoldGateLocked(base time.Time) bool {
	fo := &s.claudeFO
	return s.givenBackHoldGateDebtLocked(base) &&
		!fo.info.AllExhausted && !fo.contTyping && fo.hold.target == "" &&
		!s.claudePersonKeyProvenLocked(fo.contBase) && !s.dormant && s.Agent == claudeAgentID
}

func (s *Session) givenBackHoldGateDebtLocked(base time.Time) bool {
	fo := &s.claudeFO
	return fo.contBase.Equal(base) && !base.IsZero() && fo.contGivenBack && !fo.running && s.quotaKind == QuotaNone
}

var claudeHoldEndGap = func(*Session) {}

var claudeGivenBackHoldGap = func(*Session) {}

func (s *Session) claudeRetryDueLocked(now time.Time) (due, giveUpHanded bool) {
	fo := &s.claudeFO
	latched := s.claudeRetryDueLatchedLocked()
	if latched && s.claudeBudgetRearmDueLocked(now) {
		fo.resetRetryBudgetLocked()
		fo.budgetRearmed, fo.lastRearmAt = true, now
		log.Printf("[terminal/claude-failover] session %s: the retry budget is spent and the latch is %s old — the budget is given back once", s.ID, now.Sub(s.quotaLatchedAt).Round(time.Second))
	}
	due = latched && (fo.retries < claudeFailoverMaxRetries || s.claudeRecordedWindowPassDueLocked(now)) &&
		now.Sub(s.quotaLatchedAt) >= claudeFailoverRetryAfter
	giveUpHanded = s.claudeRetryDueGiveUpLocked(latched)
	return due, giveUpHanded
}

func (s *Session) claudeRetryDueLatchedLocked() bool {
	return s.Agent == claudeAgentID && !s.dormant && s.quotaKind == QuotaTokensExhausted && s.claudeFO.retryable
}

func (s *Session) claudeRetryDueGiveUpLocked(latched bool) bool {
	fo := &s.claudeFO
	return latched && fo.owedHereLocked() && fo.retries >= claudeFailoverMaxRetries && fo.budgetRearmed
}

func (fo *claudeFailoverState) owedHereLocked() bool {
	return fo.contHandedOff || (!fo.contBase.IsZero() && !fo.info.AllExhausted)
}

func (s *Session) claudeRecordedWindowPassDueLocked(now time.Time) bool {
	fo := &s.claudeFO
	return fo.limitHeld && fo.budgetRearmed && !fo.owedHereLocked() && !fo.info.AllExhausted &&
		now.Sub(s.quotaLatchedAt) >= claudeFailoverRearmAfter
}

func (s *Session) claudeBudgetRearmDueLocked(now time.Time) bool {
	fo := &s.claudeFO
	return fo.retries >= claudeFailoverMaxRetries && !fo.budgetRearmed &&
		now.Sub(s.quotaLatchedAt) >= claudeFailoverRearmAfter &&
		(fo.lastRearmAt.IsZero() || now.Sub(fo.lastRearmAt) >= claudeFailoverRearmFloor)
}

func (s *Session) claudeWaitDueLocked(now time.Time) (due bool, ended string) {
	fo := &s.claudeFO
	switch {
	case s.dormant:
		ended = "the session is closed"
	case s.quotaKind != QuotaTokensExhausted:
		ended = "the limit latch is gone"
	case s.claudeFailoverBlockLocked() != "":
		ended = s.claudeFailoverBlockLocked()
	default:
		return !now.Before(fo.info.WaitNextAt), ""
	}
	fo.stopForceTimerLocked()
	fo.info.clearWait()
	fo.resetLogMemory()
	fo.clearForceRetry()
	fo.confirmedAt = time.Time{}
	fo.info.clearFailureReport()
	s.settleLimitEpisodeLocked()
	fo.dropStaleLimitTextsLocked()
	return false, ended
}

func (h *Hub) retryLatchedClaudeFailovers() {
	now := claudeFailoverNow()
	h.mu.RLock()
	sessions := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.RUnlock()
	for _, s := range sessions {
		s.restoreClaudeDraft(now)
		s.noteLimitTexts()
		s.reanchorOnNewLimit(ActiveClaudeAccountStore(), now, false)
		s.runDueClaudeLimitRecheck(now)
		s.runDueSwitchHold(now)
		s.reevaluateClaudeAllExhausted(now)
		s.maybeEndClaudeAPIFallback(now)
		s.maybeCredBudgetTick(now)
		s.maybeRetryCredSwitch(now)
		s.continueClaudeAfterLimit(now)
		s.clearContinueNoticeIfMoved()
		s.showHeldWaitNotice(now)
		s.startUnblockedClaudeLatch(now)
		s.endBlockedClaudeLatch(now)
		s.retryClaudeFailover(now)
	}
}

const claudeWaitNoticeHold = 2 * time.Minute

func (s *Session) showHeldWaitNotice(now time.Time) {
	at, ran, idleSeen, sid := s.showHeldWaitNoticeRead()
	if at.IsZero() {
		return
	}
	ran, busyNow := s.showHeldWaitNoticeRan(ran, at, sid, idleSeen)
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.showHeldWaitNoticeDecideLocked(at, now, ran, busyNow) {
		s.settleLimitEpisodeLocked()
	}
}

func (s *Session) showHeldWaitNoticeRead() (at time.Time, ran, idleSeen bool, sid string) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	at = s.claudeFO.waitNoticeAt
	ran = !at.IsZero() && (s.operatorKeyAt.After(at) || s.claudeFO.turnSeenAt.After(at))
	idleSeen = s.claudeFO.waitNoticeIdleSeen
	sid = s.AgentSessionID
	return at, ran, idleSeen, sid
}

func (s *Session) showHeldWaitNoticeRan(ran bool, at time.Time, sid string, idleSeen bool) (ranOut, busyNow bool) {
	if !ran {
		ran = s.heldNoticeTranscriptReply(at, sid)
	}
	if !ran {
		if hs, ok := claudeHookLookup(s.ID); ok && hs.busySince.After(at) {
			ran = true
		}
	}
	if !ran {
		p := claudeSessionStateFresh(s)
		busyNow = p.status == claudeProbeFound && p.state == "busy"
		ran = busyNow && idleSeen
	}
	if !ran {
		screen, ok := claudeScreenFresh(s)
		ran = s.claudeFiredSeen(screen, ok)
	}
	return ran, busyNow
}

func (s *Session) showHeldWaitNoticeDecideLocked(at, now time.Time, ran, busyNow bool) (settle bool) {
	fo := &s.claudeFO
	switch {
	case !fo.waitNoticeAt.Equal(at):
		return false
	case ran:
		fo.waitNoticeAt, fo.waitNoticeIdleSeen = time.Time{}, false
	case now.Sub(at) >= claudeWaitNoticeHold:
		fo.waitNoticeAt, fo.waitNoticeIdleSeen = time.Time{}, false
		fo.info.UsageBack, fo.info.UsageBackAt = true, now
	default:
		if !busyNow {
			fo.waitNoticeIdleSeen = true
		}
		return false
	}
	return true
}

func (s *Session) heldNoticeTranscriptReply(at time.Time, sid string) bool {
	home := ActiveClaudeAccountStore().claudeHome
	st, path, ok := claudeTranscriptStamp(home, sid)
	if !ok {
		return false
	}
	s.snapshotMu.Lock()
	fresh := !s.claudeFO.waitNoticeScanned || s.claudeFO.waitNoticeScan != st
	s.snapshotMu.Unlock()
	if !fresh {
		return false
	}
	ran, complete := claudeTranscriptReplyAfter(home, sid, path, at)
	s.snapshotMu.Lock()
	if complete && s.claudeFO.waitNoticeAt.Equal(at) {
		s.claudeFO.waitNoticeScan, s.claudeFO.waitNoticeScanned = st, true
	}
	s.snapshotMu.Unlock()
	return ran
}

func (s *Session) reevaluateClaudeAllExhausted(now time.Time) {
	if !s.claudeAllExhaustedGate(now) {
		return
	}
	fo := &s.claudeFO
	store := ActiveClaudeAccountStore()
	cands, err := store.Candidates("")
	if err != nil {
		return
	}
	if _, _, usable := pickClaudeNext(store, cands, now, nil, "", nil, 0, nil); !usable {
		return
	}
	s.snapshotMu.Lock()
	cleared := fo.info.AllExhausted && !fo.running
	held := cleared && fo.restoreHeld
	if cleared {
		s.clearClaudeAllExhaustedLocked()
	}
	s.snapshotMu.Unlock()
	if cleared {
		log.Printf("[terminal/claude-failover] session %s: an account is usable again — all-exhausted report and latch cleared", s.ID)
		s.resumeHeldRestore(held, "an account is usable again")
	}
}

func (s *Session) claudeAllExhaustedGate(now time.Time) bool {
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	if !fo.info.AllExhausted || fo.running {
		s.snapshotMu.Unlock()
		return false
	}
	if reset := fo.info.NextResetAt; !reset.IsZero() && !reset.After(now) {
		held := fo.restoreHeld
		s.clearClaudeAllExhaustedLocked()
		s.snapshotMu.Unlock()
		log.Printf("[terminal/claude-failover] session %s: the earliest reset time passed — all-exhausted report and latch cleared", s.ID)
		s.resumeHeldRestore(held, "the earliest reset time passed")
		return false
	}
	if now.Sub(fo.allExhaustedCheckedAt) < claudeFailoverRetryAfter {
		s.snapshotMu.Unlock()
		return false
	}
	fo.allExhaustedCheckedAt = now
	s.snapshotMu.Unlock()
	return true
}

func (s *Session) clearClaudeAllExhaustedLocked() {
	fo := &s.claudeFO
	fo.info.clearAllExhausted()
	fo.info.clearWait()
	fo.info.clearFailureReport()
	fo.confirmedAt = time.Time{}
	fo.retryable, fo.refusedWhy = false, ""
	fo.restoreHeld = false
	fo.limitAt = time.Time{}
	s.clearQuotaLatchLocked()
	s.settleLimitEpisodeLocked()
}

func (s *Session) armClaudeLimitContinue(now time.Time) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	s.armClaudeLimitContinueLocked(now, false)
}

func (s *Session) armClaudeLimitContinueInPlace(now time.Time) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	s.armClaudeLimitContinueLocked(now, true)
}

func (s *Session) armClaudeLimitContinueLocked(now time.Time, inPlace bool) {
	fo := &s.claudeFO
	fo.openLimitEpisodeLocked(now)
	fo.waitNoticeAt, fo.waitNoticeIdleSeen = time.Time{}, false
	fo.contHandedOff, fo.contHandedBase = false, time.Time{}
	if !fo.contBase.IsZero() && !inPlace {
		return
	}
	fo.contBase, fo.contClearedAt = fo.limitEpisodeAt, time.Time{}
	fo.contInPlace, fo.contTries, fo.contIdleSeen, fo.contGivenBack = inPlace, 0, false, false
	fo.contPromptRows, fo.contPromptNoted, fo.contPromptSize = nil, false, [2]uint16{}
	fo.contPromptSettling, fo.contPromptOut = false, time.Time{}
	fo.dropStaleLimitTextsLocked()
}

func (s *Session) claudeDebtGivenBack() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.claudeFO.contGivenBack
}

func (s *Session) claudeContinueOwed() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return !s.claudeFO.contBase.IsZero()
}

func (s *Session) noteLimitContinueDone() {
	s.noteLimitContinueDoneKey("")
}

func (s *Session) noteLimitContinueDoneKey(key string) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	s.markLimitContinueDoneLocked(key)
}

func (s *Session) screenLimitKey() string {
	if screen, ok := claudeScreenFresh(s); ok {
		if key := claudeLimitTextKey(screen); key != "" {
			return key
		}
	}
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.claudeFO.limitTextsLatchedLocked() {
		return s.claudeFO.contTextKey
	}
	return ""
}

func (s *Session) markLimitContinueDoneLocked(key string) {
	s.setLimitContinueMarkLocked(key)
	s.endLimitContinueDebtLocked()
}

func (s *Session) setLimitContinueMarkLocked(key string) {
	s.claudeFO.contDoneAt, s.claudeFO.contDoneKey = claudeFailoverNow(), key
}

func (s *Session) payContinueWithRelaunchLine() {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if fo := &s.claudeFO; !fo.contBase.IsZero() || fo.contHandedOff {
		s.markLimitContinueDoneLocked("")
	}
}

func (s *Session) endLimitContinueDebt() {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	s.claudeFO.contDoneAt, s.claudeFO.contDoneKey = time.Time{}, ""
	s.endLimitContinueDebtLocked()
}

func (s *Session) endLimitContinueDebtLocked() {
	fo := &s.claudeFO
	fo.clearDebtLocked()
	fo.clearLimitTextsLocked()
	fo.clearContWait()
	s.clearContinueNoticeLocked()
	s.settleLimitEpisodeLocked()
}

func (s *Session) limitContinueDone() bool {
	return s.limitContinueDoneFor("")
}

func (s *Session) limitContinueDoneFor(key string) bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.limitContinueDoneLocked(key)
}

func (s *Session) noteMarkHeldBack(key string) bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	fo := &s.claudeFO
	if !s.limitContinueDoneLocked(key) {
		return false
	}
	if claudeBannerWindowsSame(key, fo.contDoneKey) || fo.info.UsageBack || fo.debtOwedLocked() || fo.contDoneKey == "" ||
		fo.contDoneNoticedAt.Equal(fo.contDoneAt) {
		return true
	}
	fo.contDoneNoticedAt = fo.contDoneAt
	fo.info.UsageBack, fo.info.UsageBackAt = true, claudeFailoverNow()
	log.Printf("[terminal/claude-failover] session %s: the watchdog resume held back on the mark of a typed continue for a limit text that may be another limit: the notice shows", s.ID)
	return true
}

func (s *Session) limitContinueDoneLocked(key string) bool {
	fo := &s.claudeFO
	if fo.contDoneAt.IsZero() || claudeFailoverNow().Sub(fo.contDoneAt) >= claudeContinueDoneTTL {
		return false
	}
	if claudeBannerWindowsDiffer(key, fo.contDoneKey) {
		return false
	}
	return fo.limitAt.IsZero() || !fo.limitAt.After(fo.contDoneAt)
}

func (s *Session) clearContinueNoticeLocked() {
	s.claudeFO.info.UsageBack, s.claudeFO.info.UsageBackAt = false, time.Time{}
}

func (s *Session) clearContinueNoticeIfMoved() {
	s.snapshotMu.Lock()
	shown := s.claudeFO.info.UsageBack
	shownAt := s.claudeFO.info.UsageBackAt
	keyed := s.operatorKeyAt.After(shownAt)
	s.snapshotMu.Unlock()
	if !shown {
		return
	}
	if !keyed && !claudeTurnRunning(s) {
		return
	}
	s.snapshotMu.Lock()
	s.clearContinueNoticeLocked()
	s.snapshotMu.Unlock()
}

func claudeTurnRunning(s *Session) bool {
	p := claudeSessionStateFresh(s)
	if hs, fresh := claudeHookState(s.ID); claudeHookTrusted(hs, fresh, p) && claudeHookKnowsTurn(hs) {
		return hs.busy && !(claudeHookTurnStuck(hs, p) && claudeHookIdleOverrules(s))
	}
	return p.status == claudeProbeFound && p.state == "busy"
}

const (
	claudeOwnTurnNone = iota
	claudeOwnTurnProven
	claudeOwnTurnDoubt
)

func (s *Session) claudeContinuedOnItsOwn(base time.Time) int {
	if claudeRateLimitMenuNow(s) {
		return claudeOwnTurnNone
	}
	p := claudeSessionStateFresh(s)
	hs, fresh := claudeHookState(s.ID)
	_, hooked := claudeHookLookup(s.ID)
	running, proven := s.claudeContinuedOnItsOwnTurn(base, p, hs, fresh, hooked)
	if proven {
		return claudeOwnTurnProven
	}
	if claudeHookTurnEndedAfter(s.ID, base, p) {
		return claudeOwnTurnProven
	}
	if running {
		return claudeOwnTurnNone
	}
	return s.claudeContinuedOnItsOwnDoubt(hooked)
}

func (s *Session) claudeContinuedOnItsOwnTurn(base time.Time, p claudeProbe, hs claudeHookPane, fresh, hooked bool) (running, proven bool) {
	if claudeHookTrusted(hs, fresh, p) && claudeHookKnowsTurn(hs) {
		running = hs.busy && !(claudeHookTurnStuck(hs, p) && claudeHookIdleOverrules(s))
		return running, running && hs.busySince.After(base)
	}
	running = p.status == claudeProbeFound && p.state == "busy"
	s.snapshotMu.Lock()
	seen := s.claudeFO.contIdleSeen
	if !running {
		s.claudeFO.contIdleSeen = true
	}
	s.snapshotMu.Unlock()
	return running, running && seen && !hooked
}

func (s *Session) claudeContinuedOnItsOwnDoubt(hooked bool) int {
	if s.claudeScreenShowsNewPrompt() {
		return claudeOwnTurnDoubt
	}
	if !hooked {
		screen, ok := claudeScreenFresh(s)
		if s.claudeFiredSeen(screen, ok) {
			return claudeOwnTurnDoubt
		}
	}
	return claudeOwnTurnNone
}

func claudeHookTurnEndedAfter(id string, base time.Time, p claudeProbe) bool {
	hs, ok := claudeHookLookup(id)
	if !ok || !hs.sessionEndAt.IsZero() || hs.busySince.IsZero() || !hs.busySince.After(base) ||
		!hs.lastStopAt.After(hs.busySince) {
		return false
	}
	return hs.sessionID == "" || p.sessionID == "" || hs.sessionID == p.sessionID
}

func (s *Session) claudeScreenShowsNewPrompt() bool {
	rows, ok := s.claudeScreenShowsNewPromptRows()
	if !ok {
		return false
	}
	s.mu.Lock()
	size := [2]uint16{s.Cols, s.Rows}
	s.mu.Unlock()
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.claudeScreenShowsNewPromptNoteLocked(rows, size)
}

func (s *Session) claudeScreenShowsNewPromptRows() (rows map[string]int, ok bool) {
	screen, ok := claudeScreenFresh(s)
	if !ok {
		return nil, false
	}
	if f := analyzeScreen(screen); f.Trust != "" || f.Dialog != "" {
		return nil, false
	}
	rows, ok = claudeUserPromptRows(screen)
	if !ok {
		return nil, false
	}
	return rows, true
}

func (s *Session) claudeScreenShowsNewPromptNoteLocked(rows map[string]int, size [2]uint16) bool {
	fo := &s.claudeFO
	prev, noted, prevSize := fo.contPromptRows, fo.contPromptNoted, fo.contPromptSize
	fo.contPromptRows, fo.contPromptNoted, fo.contPromptSize = rows, true, size
	out := s.claudeScreenShowsNewPromptOutLocked()
	prevOut := fo.contPromptOut
	fo.contPromptOut = out
	if !noted {
		return false
	}
	if prevSize != size {
		fo.contPromptSettling = true
		return false
	}
	if fo.contPromptSettling {
		if !out.Equal(prevOut) {
			return false
		}
		fo.contPromptSettling = false
	}
	return claudePromptRowsGrew(rows, prev)
}

func (s *Session) claudeScreenShowsNewPromptOutLocked() time.Time {
	if s.exitQuietSet {
		return s.exitQuietAt
	}
	return s.lastOutput
}

func claudePromptRowsGrew(rows, prev map[string]int) bool {
	for h, n := range rows {
		if n > prev[h] {
			return true
		}
	}
	return false
}

var claudeFiredStandDownRecheck = func(*Session) {}

func claudeAccountOutByRealReset(store *ClaudeAccountStore, a ClaudeAccount, now time.Time) bool {
	usage := store.UsageCached(a)
	if a.ExhaustedUntil > now.UnixMilli() && !claudeMarkIsFallback(a) && !claudeMarkStale(a, usage) {
		return true
	}
	if _, gated := claudeUsageGate(usage, now); gated {
		return !usage.Stale
	}
	return false
}

func (s *Session) claudeFiredTextStandDown(armedOK bool) bool {
	if _, hooked := claudeHookLookup(s.ID); !hooked {
		return false
	}
	screen, ok := claudeScreenFresh(s)
	if !s.claudeFiredSeen(screen, ok) && !(armedOK && s.claudeArmedGone()) {
		return false
	}
	claudeFiredStandDownRecheck(s)
	if s.claudeSelfResumeStandDown() {
		return true
	}
	key := s.screenLimitKey()
	s.snapshotMu.Lock()
	s.setLimitContinueMarkLocked(key)
	s.snapshotMu.Unlock()
	s.giveUpClaudeLimitContinue("the fired text of the own automatic continue is on the screen and no hook shows its turn: the pane may have continued by itself", true)
	return true
}

func (s *Session) claudeSelfResumeStandDown() bool {
	s.snapshotMu.Lock()
	base := s.claudeFO.contBase
	s.snapshotMu.Unlock()
	switch s.claudeContinuedOnItsOwn(base) {
	case claudeOwnTurnProven:
		s.noteLimitContinueDoneKey(s.screenLimitKey())
		log.Printf("[terminal/claude-failover] session %s: a turn started after the limit by itself: the pane continued, no continue is typed", s.ID)
		return true
	case claudeOwnTurnDoubt:
		key := s.screenLimitKey()
		s.snapshotMu.Lock()
		s.setLimitContinueMarkLocked(key)
		s.snapshotMu.Unlock()
		s.giveUpClaudeLimitContinue("the screen shows a new prompt row or the fired text of the own automatic continue after the limit: the pane may have continued by itself", true)
		return true
	}
	screen, ok := claudeScreenFresh(s)
	if !ok || !claudeSelfResumeArmed(screen) {
		return false
	}
	key := claudeLimitTextKey(screen)
	s.snapshotMu.Lock()
	s.setLimitContinueMarkLocked(key)
	s.snapshotMu.Unlock()
	return true
}

func (s *Session) giveUpClaudeLimitContinue(why string, notify bool) {
	s.dropClaudeLimitContinue(why, notify)
}

func (s *Session) dropClaudeLimitContinue(why string, notify bool) {
	s.snapshotMu.Lock()
	s.claudeFO.clearDebtLocked()
	s.claudeFO.clearLimitTextsLocked()
	s.claudeFO.clearContWait()
	if notify {
		s.claudeFO.info.UsageBack, s.claudeFO.info.UsageBackAt = true, claudeFailoverNow()
	}
	s.settleLimitEpisodeLocked()
	s.snapshotMu.Unlock()
	log.Printf("[terminal/claude-failover] session %s: no continue is typed after the limit: %s", s.ID, why)
}

func (s *Session) continueClaudeAfterLimit(now time.Time) {
	look, ok := s.continueClaudeAfterLimitRead(now)
	if !ok {
		return
	}
	if look.why != "" {
		s.giveUpClaudeLimitContinue(look.why, look.notify)
		return
	}

	store, settings, ok := s.continueClaudeAfterLimitSettings()
	if !ok {
		return
	}
	s.continueClaudeAfterLimitOwn(&look, store, now)
	if s.continueClaudeAfterLimitHold(&look, store, settings, now) {
		return
	}
	armedOK := look.inPlace || !look.ownOut
	if s.claudeFiredTextStandDown(armedOK) {
		return
	}
	if look.inPlace {
		s.typeClaudeContinue(settings)
		return
	}
	s.continueClaudeAfterLimitRoute(&look, store, settings, now)
}

type claudeContinueLook struct {
	base              time.Time
	why               string
	bound             string
	notify, doubt     bool
	inPlace           bool
	ownOut, givenBack bool
}

func (l *claudeContinueLook) holdEnds() bool {
	return l.inPlace && l.givenBack && !l.ownOut
}

func (l *claudeContinueLook) waitsReset() bool {
	return l.inPlace && l.ownOut && l.givenBack
}

func (s *Session) continueNeedsSettingsLocked() bool {
	fo := &s.claudeFO
	return !fo.contBase.IsZero() && !fo.contTyping && (fo.info.AllExhausted || s.quotaKind != QuotaNone)
}

func (s *Session) continueClaudeAfterLimitRead(now time.Time) (look claudeContinueLook, ok bool) {
	set := s.inferenceWhen(s.continueNeedsSettingsLocked)
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	fo := &s.claudeFO
	if fo.contBase.IsZero() || fo.contTyping {
		return look, false
	}
	if s.allExhaustedBlocksContinueForLocked(set) {
		fo.contClearedAt = time.Time{}
		return look, false
	}
	if fo.running || s.liveQuotaKindForLocked(set) != QuotaNone || fo.hold.target != "" {
		return look, false
	}
	look.why, look.notify, look.doubt = s.continueClaudeAfterLimitWhyLocked(now)
	look.bound, look.inPlace, look.base = s.effectiveClaudeAccountLocked(), fo.contInPlace, fo.contBase
	return look, true
}

func (s *Session) continueClaudeAfterLimitWhyLocked(now time.Time) (why string, notify, doubt bool) {
	fo := &s.claudeFO
	switch {
	case s.claudePersonKeyProvenLocked(fo.contBase):
		why = "a person typed in the pane after the limit"
	case s.dormant || s.Agent != claudeAgentID:
		why = "the pane is not a live claude"
	case s.operatorKeyAt.After(fo.contBase):
		doubt = true
	default:
		if fo.contClearedAt.IsZero() {
			fo.contClearedAt = now
		}
		if now.Sub(fo.contClearedAt) > claudeLimitContinueWindow {
			why, notify = "the pane did not become idle in time", true
		}
	}
	return why, notify, doubt
}

func (s *Session) continueClaudeAfterLimitSettings() (store *ClaudeAccountStore, settings ClaudeAccountSettings, ok bool) {
	store = ActiveClaudeAccountStore()
	settings, err := store.Settings()
	if err != nil {
		return nil, settings, false
	}
	if !settings.AutoSwitch {
		s.giveUpClaudeLimitContinue("auto-switch is off", true)
		return nil, settings, false
	}
	return store, settings, true
}

func (s *Session) continueClaudeAfterLimitOwn(look *claudeContinueLook, store *ClaudeAccountStore, now time.Time) {
	look.ownOut = false
	if acct, err := store.Get(s.claudeRunningAccount(look.bound)); err == nil {
		look.ownOut = claudeAccountOutByRealReset(store, acct, now)
	}
	look.givenBack = s.claudeDebtGivenBack()
}

func (s *Session) continueClaudeAfterLimitHold(look *claudeContinueLook, store *ClaudeAccountStore, settings ClaudeAccountSettings, now time.Time) bool {
	if look.doubt {
		s.continueClaudeAfterLimitDoubt(look, now)
		return true
	}
	if look.holdEnds() {
		s.continueClaudeAfterLimitHoldEnd(look.base)
	}
	if s.claudeSelfResumeStandDown() {
		return true
	}
	if s.continueClaudeAfterLimitHeldBack(look, store, settings, now) {
		return true
	}
	if look.waitsReset() {
		s.continueClaudeAfterLimitResetHold(look.base, now)
		return true
	}
	return false
}

func (s *Session) continueClaudeAfterLimitDoubt(look *claudeContinueLook, now time.Time) {
	if !(look.inPlace && look.givenBack && look.ownOut) {
		s.giveUpClaudeLimitContinue("a person typed after the limit began but before its latest banner: the key may belong to an earlier limit", true)
		return
	}
	fo := &s.claudeFO
	key := s.screenLimitKey()
	s.snapshotMu.Lock()
	if fo.armedLatchedLocked() {
		s.setLimitContinueMarkLocked(key)
	}
	if s.givenBackHoldGateLocked(look.base) {
		fo.contClearedAt = time.Time{}
		fo.noteContinueHeldLocked(now, claudeHoldDoubt)
	}
	s.snapshotMu.Unlock()
}

func (s *Session) continueClaudeAfterLimitHoldEnd(base time.Time) {
	fo := &s.claudeFO
	claudeHoldEndGap(s)
	s.snapshotMu.Lock()
	if fo.contBase.Equal(base) && !base.IsZero() && fo.contGivenBack && fo.contInPlace && !fo.running && s.quotaKind == QuotaNone {
		fo.info.ContinueHeld = false
	}
	s.snapshotMu.Unlock()
}

func (s *Session) continueClaudeAfterLimitHeldBack(look *claudeContinueLook, store *ClaudeAccountStore, settings ClaudeAccountSettings, now time.Time) bool {
	why := s.claudeContinueHoldBack()
	if why == "" {
		return false
	}
	if (why == claudeWaitReasonDialog || why == claudeWaitReasonInputBox) && claudeRateLimitMenuNow(s) {
		s.continueClaudeFromMenu(store, settings, look.bound, look.inPlace, now)
	}
	return true
}

func (s *Session) continueClaudeAfterLimitResetHold(base time.Time, now time.Time) {
	fo := &s.claudeFO
	claudeGivenBackHoldGap(s)
	s.snapshotMu.Lock()
	if s.givenBackHoldGateLocked(base) {
		fo.contClearedAt = time.Time{}
		fo.noteContinueHeldLocked(now, claudeHoldReset)
	}
	s.snapshotMu.Unlock()
}

func (s *Session) continueClaudeAfterLimitRoute(look *claudeContinueLook, store *ClaudeAccountStore, settings ClaudeAccountSettings, now time.Time) {
	bound := s.claudeRunningAccount(look.bound)
	acct, err := store.Get(bound)
	if err != nil {
		s.giveUpClaudeLimitContinue("the account of the pane is not registered", true)
		return
	}
	if _, out := claudeAccountExhaustedNow(store, acct, now); out {
		s.handClaudeContinueToFailover(store, settings, bound, now)
		return
	}
	s.typeClaudeContinue(settings)
}

func (s *Session) continueClaudeFromMenu(store *ClaudeAccountStore, settings ClaudeAccountSettings, bound string, inPlace bool, now time.Time) {
	bound = s.claudeRunningAccount(bound)
	acct, err := store.Get(bound)
	if err != nil {
		s.giveUpClaudeLimitContinue("the account of the pane is not registered", true)
		return
	}
	if _, out := claudeAccountExhaustedNow(store, acct, now); out && !inPlace {
		s.handClaudeContinueToFailover(store, settings, bound, now)
		return
	}
	s.relaunchClaudeAfterLimit(acct, settings, now)
}

func (s *Session) relaunchClaudeAfterLimit(acct ClaudeAccount, settings ClaudeAccountSettings, now time.Time) {
	base, sid, shellPref, claim := s.relaunchClaudeAfterLimitClaim()
	if !claim {
		return
	}
	defer func() {
		s.snapshotMu.Lock()
		s.claudeFO.running = false
		s.snapshotMu.Unlock()
	}()
	claudeRelaunchAfterLimitRan(s)
	limitKey := s.screenLimitKey()
	prompt := claudeLimitResetPrompt(settings.ContinuePrompt)
	stop, forced := s.relaunchClaudeAfterLimitStop(acct, now)
	before, _ := claudeHookState(s.ID)
	err := s.execClaudeSwitchFor(acct, sid, shellPref, prompt, forced, stop)
	err = s.relaunchClaudeAfterLimitRetry(err, base, before, acct, sid, shellPref, prompt, forced, stop)
	s.relaunchClaudeAfterLimitEnd(err, limitKey, before, acct, now)
}

func (s *Session) claudeContinueClaimableLocked(base time.Time, set InferenceSettings) bool {
	fo := &s.claudeFO
	return !base.IsZero() && !fo.contTyping && !fo.running && s.liveQuotaKindForLocked(set) == QuotaNone &&
		!s.allExhaustedBlocksContinueForLocked(set) && fo.hold.target == "" && !s.operatorKeyAt.After(base)
}

func (s *Session) allExhaustedBlocksContinueForLocked(set InferenceSettings) bool {
	return s.claudeFO.info.AllExhausted && !s.billsAPIKeyNowForLocked(set)
}

func (s *Session) relaunchClaudeAfterLimitClaim() (base time.Time, sid, shellPref string, claim bool) {
	set := s.inferenceWhen(s.continueNeedsSettingsLocked)
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	fo := &s.claudeFO
	base, sid, shellPref = fo.contBase, s.AgentSessionID, s.ShellPref
	claim = s.claudeContinueClaimableLocked(base, set)
	if claim {
		fo.running, fo.exitPathWhy = true, ""
	}
	return base, sid, shellPref, claim
}

func (s *Session) relaunchClaudeAfterLimitStop(acct ClaudeAccount, now time.Time) (stop *claudeLimitStop, forced bool) {
	stop = &claudeLimitStop{from: acct.ID, to: acct.ID}
	if age, why, due := s.claudeLimitForceDue(now); due {
		if hold := s.claudeForceHoldBack(); hold != "" {
			s.noteClaudeDeferral("the forced relaunch", hold)
		} else {
			stop, forced = &claudeLimitStop{from: acct.ID, to: acct.ID, manual: true, forced: true}, true
			log.Printf("[terminal/claude-failover] session %s: relaunch after the limit forced after %s (rate-limit menu open, %s)", s.ID, age.Round(time.Second), why)
		}
	}
	return stop, forced
}

func (s *Session) relaunchClaudeAfterLimitRetry(err error, base time.Time, before claudeHookPane, acct ClaudeAccount, sid, shellPref, prompt string, forced bool, stop *claudeLimitStop) error {
	if claudeRelaunchFailedBeforeTyping(err) && s.claudeRelaunchExitProven(before) {
		s.snapshotMu.Lock()
		keyed := s.operatorKeyAt.After(base)
		s.snapshotMu.Unlock()
		if keyed {
			log.Printf("[terminal/claude-failover] session %s: a person typed during the relaunch: no second try, no Ctrl-C", s.ID)
		} else {
			err = s.execClaudeSwitchFor(acct, sid, shellPref, prompt, forced, stop)
		}
	}
	return err
}

func (s *Session) relaunchClaudeAfterLimitEnd(err error, limitKey string, before claudeHookPane, acct ClaudeAccount, now time.Time) {
	var busy claudeBusyError
	switch {
	case err == nil || errors.Is(err, ErrClaudeSwitchWrongAccount):
		s.noteLimitContinueDoneKey(limitKey)
		log.Printf("[terminal/claude-failover] session %s: the limit is over and the rate-limit menu was open: claude started again on the same account with the continue prompt (%v)", s.ID, err)
	case errors.As(err, &busy) && !busy.keysSent:
		s.relaunchClaudeAfterLimitEndDeferred(busy, before, acct, now)
	default:
		s.relaunchClaudeAfterLimitEndFailed(err, before)
	}
}

func (s *Session) relaunchClaudeAfterLimitEndDeferred(busy claudeBusyError, before claudeHookPane, acct ClaudeAccount, now time.Time) {
	if s.claudeRelaunchExitProven(before) {
		s.dropClaudeLimitContinue("claude exited and the relaunch line was deferred: "+busy.reason, true)
		return
	}
	s.recordContinueWait(acct, now)
}

func (s *Session) relaunchClaudeAfterLimitEndFailed(err error, before claudeHookPane) {
	gone := s.claudeRelaunchExitProven(before)
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	fo.contTries++
	last := fo.contTries >= claudeContinueMaxTries || gone
	s.snapshotMu.Unlock()
	log.Printf("[terminal/claude-failover] session %s: the relaunch after the limit failed: %v", s.ID, err)
	switch {
	case last && gone:
		s.dropClaudeLimitContinue("the relaunch failed and claude is not running", true)
	case last:
		s.giveUpClaudeLimitContinue("the relaunch failed", true)
	}
}

var claudeRelaunchAfterLimitRan = func(*Session) {}

func claudeRelaunchFailedBeforeTyping(err error) bool {
	var busy claudeBusyError
	if err == nil || errors.Is(err, ErrClaudeSwitchWrongAccount) {
		return false
	}
	return !(errors.As(err, &busy) && !busy.keysSent)
}

func (s *Session) recordContinueWait(acct ClaudeAccount, now time.Time) {
	reason, bg := s.claudeWaitFacts()
	if s.recordContinueWaitLocked(acct, now, reason, bg) {
		s.logClaudeInputBox(reason, false)
	}
}

func (s *Session) recordContinueWaitLocked(acct ClaudeAccount, now time.Time, reason string, bg int) bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	fo := &s.claudeFO
	if fo.info.WaitState != "" && !fo.contWaiting {
		return false
	}
	if fo.info.WaitState == "" {
		fo.info.WaitSince = now
	}
	fo.contWaiting = true
	fo.info.WaitState = claudeWaitStateText(reason)
	fo.info.WaitNextAt = now.Add(claudeFailoverWaitRecheck)
	fo.info.WaitTarget, fo.info.WaitFrom = "", acct.ID
	fo.info.noteInputBoxStart(reason, now)
	fo.info.WaitReason, fo.info.WaitBgTasks, fo.info.LimitConfirmed = reason, bg, true
	fo.info.WaitRelaunch = true
	return true
}

func (s *Session) handClaudeContinueToFailover(store *ClaudeAccountStore, settings ClaudeAccountSettings, bound string, now time.Time) {
	if s.handClaudeContinueToFailoverPicked(now) {
		return
	}
	if !s.handClaudeContinueToFailoverUsable(store, settings, bound, now) {
		return
	}
	block, held, owed := s.handClaudeContinueToFailoverClaim(bound, now)
	switch {
	case block != "" && !held:
		s.giveUpClaudeLimitContinue(block, true)
	case owed:
		log.Printf("[terminal/claude-failover] session %s: the account %q is still out and another account is usable: the failover continues the pane", s.ID, bound)
		claudeFailoverStart(s)
	}
}

func (s *Session) handClaudeContinueToFailoverPicked(now time.Time) bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if at := s.claudeFO.contPickedAt; !at.IsZero() && now.Sub(at) < claudeFailoverRetryAfter {
		return true
	}
	s.claudeFO.contPickedAt = now
	return false
}

func (s *Session) handClaudeContinueToFailoverUsable(store *ClaudeAccountStore, settings ClaudeAccountSettings, bound string, now time.Time) bool {
	cands, err := store.Candidates(bound)
	if err != nil {
		return false
	}
	var load map[string]int
	if s.hub != nil {
		load = s.hub.ClaudeAccountLoad()
	}
	_, _, ok := pickClaudeNext(store, cands, now, nil, bound, load, settings.Rebalance.PerAccountMax, nil)
	return ok
}

func (s *Session) handClaudeContinueToFailoverClaim(bound string, now time.Time) (block string, held, owed bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	fo := &s.claudeFO
	block = s.claudeFailoverBlockLocked()
	held = fo.hold.target != ""
	owed = !fo.contBase.IsZero() && !fo.running && s.quotaKind == QuotaNone && !fo.info.AllExhausted && !held
	if block == "" && owed {
		s.handClaudeContinueToFailoverTakeLocked(now)
	}
	return block, held, owed
}

func (s *Session) handClaudeContinueToFailoverTakeLocked(now time.Time) {
	fo := &s.claudeFO
	fo.running = true
	s.quotaKind, s.quotaLatchedAt = QuotaTokensExhausted, now
	s.quotaFromClaude = true
	fo.openLimitEpisodeLocked(now)
	fo.contHandedBase = fo.limitEpisodeAt
	fo.contBase, fo.contClearedAt = time.Time{}, time.Time{}
	fo.contHandedOff, fo.contGivenBack = true, false
	fo.clearContWait()
	fo.limitProved = false
	fo.info.WaitRelaunch = false
	fo.info.ContinueHeld = false
	fo.retries, fo.budgetRearmed = 0, false
}

var claudeFailoverStart = func(s *Session) { s.goClaudeBg(s.autoClaudeFailover) }

type claudeBgGate struct {
	mu sync.Mutex
	n  int
}

func (g *claudeBgGate) enter() {
	g.mu.Lock()
	g.n++
	g.mu.Unlock()
}

func (g *claudeBgGate) leave() {
	g.mu.Lock()
	g.n--
	g.mu.Unlock()
}

func (g *claudeBgGate) idle() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.n == 0
}

func (s *Session) goClaudeBg(fn func()) {
	s.claudeBg.enter()
	go func() {
		defer s.claudeBg.leave()
		fn()
	}()
}

func (s *Session) typeClaudeContinue(settings ClaudeAccountSettings) {
	release, ok := s.TryInputLane()
	if !ok {
		return
	}
	defer release()
	if why := s.claudeContinueHoldBack(); why != "" {
		return
	}
	text := claudeLimitResetPrompt(settings.ContinuePrompt)
	base, claim := s.typeClaudeContinueClaim()
	if !claim {
		return
	}
	prefilled, _ := claudeScreenFresh(s)
	var err error
	prefill := s.claudeLimitPrefillOnly(prefilled)
	limitKey := claudeLimitTextKey(prefilled)
	if prefill && text != claudeLimitResetContinuePrompt {
		var done bool
		done, err = s.typeClaudeContinueClear(base)
		prefill = false
		if done {
			return
		}
	}
	if s.typeClaudeContinueText(text, base, !prefill, err) {
		return
	}
	s.typeClaudeContinueEcho(text, base, limitKey)
}

func (s *Session) typeClaudeContinueClaim() (base time.Time, claim bool) {
	set := s.inferenceWhen(s.continueNeedsSettingsLocked)
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	fo := &s.claudeFO
	base = fo.contBase
	claim = s.claudeContinueClaimableLocked(base, set)
	if claim {
		fo.contTyping = true
	}
	return base, claim
}

func (s *Session) typeClaudeContinueRetry(why string) {
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	fo.contTyping = false
	fo.contTries++
	last := fo.contTries >= claudeContinueMaxTries
	s.snapshotMu.Unlock()
	if last {
		s.giveUpClaudeLimitContinue(why, true)
	}
}

func (s *Session) typeClaudeContinueClear(base time.Time) (done bool, err error) {
	var state int
	state, err = s.clearClaudePrefill(base)
	switch {
	case err != nil:
	case state == claudeBoxUnreadable:
		s.typeClaudeContinueRetry("the screen could not be read after the text of Claude Code was cleared")
		return true, err
	case state != claudeBoxHolds:
		s.finishClaudeContinue("the box is not empty after Ctrl-U, and it is not only the text of Claude Code (or End and Ctrl-U left text): nothing is typed", false, true, "")
		return true, err
	}
	return false, err
}

func (s *Session) typeClaudeContinueText(text string, base time.Time, write bool, err error) (done bool) {
	if err == nil && write {
		err = s.WriteAcceptKeySince([]byte(text), watchdogSettle, base)
		if acceptPersonBlocked(err) {
			s.finishClaudeContinue("a person typed before the prompt was typed: nothing is typed", false, false, "")
			return true
		}
	}
	switch {
	case errors.Is(err, ErrAcceptBlocked):
		s.snapshotMu.Lock()
		s.claudeFO.contTyping = false
		s.snapshotMu.Unlock()
		return true
	case err != nil:
		s.finishClaudeContinue("the write failed", false, true, "")
		return true
	}
	return false
}

func (s *Session) typeClaudeContinueEcho(text string, base time.Time, limitKey string) {
	sleepFunc(claudeNoticeEnterGap)
	s.snapshotMu.Lock()
	typed := s.operatorKeyAt.After(base)
	s.snapshotMu.Unlock()
	if typed {
		s.finishClaudeContinue("a person typed while the prompt was typed: the text stays in the box, no Enter", false, false, "")
		return
	}
	state := s.claudeContinueBoxState(text)
	for i := 0; state == claudeBoxUnreadable && i < claudeContinueEchoTries; i++ {
		sleepFunc(claudeNoticeEnterGap)
		state = s.claudeContinueBoxState(text)
	}
	switch state {
	case claudeBoxUnreadable:
		s.takeBackClaudeContinue(base, text)
		s.typeClaudeContinueRetry("the screen could not be read after the text was typed")
	case claudeBoxOther:
		s.finishClaudeContinue("the input box does not hold the continue text: left alone, no Enter", false, true, "")
	default:
		s.typeClaudeContinueEnter(text, base, limitKey)
	}
}

func (s *Session) typeClaudeContinueEnter(text string, base time.Time, limitKey string) {
	enterErr := s.WriteAcceptKeySince([]byte{'\r'}, watchdogSettle, base)
	if acceptPersonBlocked(enterErr) {
		s.finishClaudeContinue("a person typed before the Enter: the text stays in the box, no Enter", false, false, "")
		return
	}
	if enterErr != nil {
		what := "the Enter was not sent: the text stays in the box"
		if s.takeBackClaudeContinue(base, text) {
			what = "the Enter was not sent: the text was taken back"
		}
		s.finishClaudeContinue(what, false, true, "")
		return
	}
	s.finishClaudeContinue("typed the continue prompt and Enter", true, false, limitKey)
}

func acceptPersonBlocked(err error) bool {
	return errors.Is(err, ErrAcceptBlocked) && strings.HasSuffix(err.Error(), ": "+acceptReasonPerson)
}

func (s *Session) finishClaudeContinue(what string, done, notify bool, limitKey string) {
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	fo.contTyping = false
	if done {
		s.markLimitContinueDoneLocked(limitKey)
	} else {
		fo.clearDebtLocked()
		fo.clearLimitTextsLocked()
		fo.clearContWait()
		if notify {
			fo.info.UsageBack, fo.info.UsageBackAt = true, claudeFailoverNow()
		}
		s.settleLimitEpisodeLocked()
	}
	s.snapshotMu.Unlock()
	log.Printf("[terminal/claude-failover] session %s: the limit is over for the account of the pane: %s", s.ID, what)
}

func (s *Session) takeBackClaudeContinue(base time.Time, text string) bool {
	s.snapshotMu.Lock()
	keyed := s.operatorKeyAt.After(base)
	s.snapshotMu.Unlock()
	if keyed {
		return false
	}
	if screen, ok := claudeScreenFresh(s); ok {
		switch f := analyzeScreen(screen); f.Box {
		case claudeInputEmpty:
		case claudeInputDraft:
			if d := wdNorm(f.Draft); d == "" || !strings.HasPrefix(wdNorm(text), d) {
				return false
			}
		default:
			return false
		}
	}
	return s.WriteAcceptKeySince([]byte{0x15}, watchdogSettle, base) == nil
}

func (s *Session) clearClaudePrefill(base time.Time) (int, error) {
	if err := s.WriteAcceptKeySince([]byte{0x15}, watchdogSettle, base); err != nil {
		return claudeBoxHolds, err
	}
	state := s.claudeBoxEmptyNow()
	if state != claudeBoxOther {
		return state, nil
	}
	screen, ok := claudeScreenFresh(s)
	if !ok {
		return claudeBoxUnreadable, nil
	}
	if !s.claudeLeftoverPrefill(screen) {
		return claudeBoxOther, nil
	}
	if err := s.WriteAcceptKeySince([]byte("\x1b[F"), watchdogSettle, base); err != nil {
		return claudeBoxHolds, err
	}
	if err := s.WriteAcceptKeySince([]byte{0x15}, watchdogSettle, base); err != nil {
		return claudeBoxHolds, err
	}
	return s.claudeBoxEmptyNow(), nil
}

func (s *Session) claudeLeftoverPrefill(screen string) bool {
	f := analyzeScreen(screen)
	if f.Trust != "" || f.Dialog != "" || claudeBackgroundDialogShown(screen) || claudeHookDialogShown(screen) ||
		claudeRateLimitMenuOpen(screen) {
		return false
	}
	return s.claudeLimitPrefillOnly(screen)
}

func (s *Session) claudeBoxEmptyNow() int {
	sleepFunc(claudeNoticeEnterGap)
	for i := 0; ; i++ {
		if screen, ok := claudeScreenFresh(s); ok {
			if claudeInputBox(screen) == claudeInputEmpty {
				return claudeBoxHolds
			}
			return claudeBoxOther
		}
		if i >= claudeContinueEchoTries {
			return claudeBoxUnreadable
		}
		sleepFunc(claudeNoticeEnterGap)
	}
}

const (
	claudeBoxHolds = iota
	claudeBoxUnreadable
	claudeBoxOther
)

func (s *Session) claudeContinueBoxState(text string) int {
	screen, ok := claudeScreenFresh(s)
	if !ok {
		return claudeBoxUnreadable
	}
	f := analyzeScreen(screen)
	if f.Trust != "" || f.Dialog != "" || claudeBackgroundDialogShown(screen) || claudeHookDialogShown(screen) {
		return claudeBoxOther
	}
	switch f.Box {
	case claudeInputEmpty:
		return claudeBoxHolds
	case claudeInputDraft:
		if d := wdNorm(f.Draft); d != "" && strings.HasPrefix(wdNorm(text), d) {
			return claudeBoxHolds
		}
	}
	return claudeBoxOther
}

func (s *Session) claudeContinueHoldBack() string {
	if s.claudeRecentOutput() {
		return claudeWaitReasonBusy
	}
	if !claudeOSVerifiesState {
		return s.claudeUnverifiedIdleProofFor(false)
	}
	if claudeLiveAgentFresh(s) != claudeAgentID {
		return claudeWaitReasonBusy
	}
	return s.claudeContinueHoldBackScreen(claudeSessionStateFresh(s))
}

func (s *Session) claudeContinueHoldBackScreen(p claudeProbe) string {
	if claudeContinueHoldBackDialogOpen(s, p) {
		return claudeWaitReasonDialog
	}
	screen, ok := claudeScreenFresh(s)
	if !ok || (claudeInputBox(screen) != claudeInputEmpty && !s.claudeLimitPrefillOnly(screen)) {
		return claudeWaitReasonInputBox
	}
	if claudeTurnShown(screen) || claudeContinueBusy(s, p) {
		return claudeWaitReasonBusy
	}
	return ""
}

func claudeContinueHoldBackDialogOpen(s *Session, p claudeProbe) bool {
	return (p.status == claudeProbeFound && p.state == "waiting") ||
		claudeHookDialogOpen(s) || claudeBackgroundDialogOpen(s) || claudeDialogOpen(s)
}

func (s *Session) claudeRecentOutput() bool {
	last := s.quietOutputRef()
	d := claudeFailoverNow().Sub(last)
	return !last.IsZero() && d >= 0 && d < claudeContinueQuiet
}

func claudeContinueBusy(s *Session, p claudeProbe) bool {
	if busy, _ := claudeAutoBusyDetail(s); !busy {
		return false
	}
	if p.status == claudeProbeFound && p.state == "shell" {
		hs, fresh := claudeHookState(s.ID)
		if claudeHookTrusted(hs, fresh, p) && claudeHookKnowsTurn(hs) && !hs.busy && claudeHookIdleOverrules(s) {
			return false
		}
	}
	return true
}
