package terminal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var ErrAcceptBlocked = errors.New("terminal: auto-accept blocked")

var ErrAcceptNoRepaint = errors.New("terminal: no repaint output")

var ErrAcceptPerson = errors.New(acceptReasonPerson)

const acceptQuietWindow = 300 * time.Millisecond

var acceptCaptureCap = 4 << 20

const (
	acceptReasonFailover = "account failover running"
	acceptReasonHold     = "client input held"
	acceptReasonQuota    = "tokens exhausted"
	acceptReasonSettle   = "account switch settling"
	acceptReasonBusy     = "client input busy"
	acceptReasonPerson   = "a person typed"

	AcceptReasonSettle = acceptReasonSettle
)

type AcceptView struct {
	//goperf:ignore GP001 the exported snapshot type shared across packages has a fixed field order
	ID                string
	Title             string
	IsClaude          bool
	Dormant           bool
	AgentSessionID    string
	ClaudeState       string
	ClaudeSessionID   string
	ClaudeConfigDir   string
	StateKey          string
	Cwd               string
	APIFallback       bool
	APIKeyFingerprint string
	Started           time.Time
}

func APIKeyTailFingerprint(tail string) string {
	sum := sha256.Sum256([]byte(tail))
	return hex.EncodeToString(sum[:])
}

const AcceptStartKeyPrefix = "api-start|"

func (v AcceptView) APIKeyStart() bool {
	return v.IsClaude && !v.Dormant && v.APIFallback && v.ClaudeState == "" && v.ClaudeSessionID == "" &&
		strings.HasPrefix(v.StateKey, AcceptStartKeyPrefix)
}

type acceptProbe struct {
	state     string
	sessionID string
	key       string
	configDir string
}

func AcceptProbeSupported() bool { return acceptProbeImplemented }

func acceptProbeKey(state, sessionID string, pid int, mtimeNano int64) string {
	return fmt.Sprintf("%s|%s|%d|%d", state, sessionID, pid, mtimeNano)
}

func (s *Session) AcceptView() AcceptView {
	v := AcceptView{
		ID:             s.ID,
		Title:          s.TitleSnapshot(),
		IsClaude:       s.AgentSnapshot() == claudeAgentID,
		Dormant:        s.isDormant(),
		AgentSessionID: s.AgentSessionIDSnapshot(),
		Cwd:            s.Cwd(),
		Started:        s.Created,
	}
	if !v.IsClaude || v.Dormant {
		return v
	}
	root, home := s.acceptProcPaths()
	p := probeAcceptSession(s, root, home)
	eng := s.apiKeyEngagement(probeAcceptClaudePid(s, root, home))
	v.ClaudeState, v.ClaudeSessionID, v.StateKey = p.state, p.sessionID, acceptStateKey(p, eng.startKey)
	v.ClaudeConfigDir = p.configDir
	v.APIFallback, v.APIKeyFingerprint = eng.engaged, eng.fingerprint
	return v
}

func acceptStateKey(p acceptProbe, startKey string) string {
	if p == (acceptProbe{}) {
		return startKey
	}
	return p.key
}

var processStartedAt = time.Now()

func acceptStartKey(engagedAt time.Time) string {
	return AcceptStartKeyPrefix + strconv.FormatInt(engagedAt.UnixMilli(), 10)
}

const apiKeyShownTail = 20

type apiKeyEngagement struct {
	engaged     bool
	startKey    string
	fingerprint string
}

func apiKeyTailOf(key string) string {
	r := []rune(key)
	return string(r[max(0, len(r)-apiKeyShownTail):])
}

func (s *Session) apiKeyEngagement(claudePid int) apiKeyEngagement {
	s.snapshotMu.Lock()
	candidate := s.apiFB.active || s.apiUsage
	s.snapshotMu.Unlock()
	if !candidate {
		return apiKeyEngagement{}
	}
	s.noteAPIKeyPid(claudePid)
	eng, proven := s.apiKeyEngagementFor(LoadInferenceSettings())
	if eng.engaged && !proven {
		s.noteAPIBillingScreen(claudePid != 0)
	}
	return eng
}

func (s *Session) apiKeyEngagementFor(set InferenceSettings) (eng apiKeyEngagement, proven bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	set, _ = pinViewFor(set, s.shellInf)
	bills, known := s.billsAPIKeyForLocked(set)
	if !bills || !known || set.APIKey == "" {
		return apiKeyEngagement{}, false
	}
	var at time.Time
	switch {
	case s.apiFB.active:
		at = s.apiFB.engagedAt
	case s.apiUsage && set.Provider == ProviderHybrid:
		at = s.apiSpawnAt
	default:
		return apiKeyEngagement{}, false
	}
	if at.IsZero() {
		at = s.apiSpawnAt
	}
	if at.IsZero() {
		at = processStartedAt
	}
	return apiKeyEngagement{
		engaged:     true,
		startKey:    acceptStartKey(at),
		fingerprint: APIKeyTailFingerprint(apiKeyTailOf(set.APIKey)),
	}, s.apiKeyAccepted
}

func (s *Session) apiKeyEngagedLocked(set InferenceSettings) bool {
	bills, known := s.billsAPIKeyForLocked(set)
	if !bills {
		return false
	}
	return s.apiFB.active || (known && s.apiUsage && set.Provider == ProviderHybrid)
}

func (s *Session) billsAPIKeyNowLocked() bool {
	return s.billsAPIKeyNowForLocked(LoadInferenceSettings())
}

func (s *Session) billsAPIKeyNowForLocked(set InferenceSettings) bool {
	return s.apiKeyAccepted && s.apiKeyEngagedLocked(set)
}

func (s *Session) inferenceWhen(need func() bool) InferenceSettings {
	s.snapshotMu.Lock()
	ok := need()
	s.snapshotMu.Unlock()
	if !ok {
		return InferenceSettings{}
	}
	return LoadInferenceSettings()
}

func (s *Session) quotaLatchedNow() bool { return s.quotaKind != QuotaNone }

func (s *Session) resetAPIKeyProofLocked(spawnAt time.Time) {
	s.apiKeyAccepted = false
	s.apiKeyPid = 0
	s.apiSpawnAt = spawnAt
	s.apiProofMark = s.ringEndA.Load()
}

func (s *Session) NoteAPIKeyAccepted() {
	set := LoadInferenceSettings()
	root, home := s.acceptProcPaths()
	pid := probeAcceptClaudePid(s, root, home)
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.apiKeyEngagedLocked(set) && !s.apiKeyAccepted {
		s.apiKeyAccepted, s.apiKeyPid = true, pid
		s.dirty = true
	}
}

func (s *Session) noteAPIKeyPid(pid int) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	s.noteAPIKeyPidLocked(pid, time.Now())
}

func (s *Session) noteAPIKeyPidLocked(pid int, now time.Time) bool {
	if pid == 0 {
		return false
	}
	switch {
	case !s.apiKeyAccepted:
	case s.apiKeyPid == 0:
		s.apiKeyPid = pid
		s.dirty = true
	case s.apiKeyPid != pid:
		s.resetAPIKeyProofLocked(now)
		s.dirty = true
		return true
	}
	return false
}

func (s *Session) noteAPIKeyClaudeExitedLocked(now time.Time) {
	if !s.apiKeyAccepted {
		return
	}
	s.resetAPIKeyProofLocked(now)
	s.dirty = true
}

func (s *Session) startAPIKeyProofForNewProcess() {
	s.snapshotMu.Lock()
	s.resetAPIKeyProofLocked(time.Now())
	s.dirty = true
	s.snapshotMu.Unlock()
}

func (s *Session) APIKeyAcceptedSnapshot() bool {
	accepted, _ := s.APIKeyProofSnapshot()
	return accepted
}

func (s *Session) APIKeyProofSnapshot() (accepted bool, pid int) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.apiKeyAccepted, s.apiKeyPid
}

const (
	apiBillingModelSuffix = "· API Usage Billing"
	apiBannerWindow       = 3 * time.Minute
)

var claudeHeaderRe = lazyRe(`Claude Code v\d`)

const apiToolOutputMark = "⎿"

func apiBillingHeader(screen string) bool {
	rows := nonEmptyRows(screen, 2)
	return len(rows) == 2 && apiBillingRowPair(rows[0], rows[1])
}

func nonEmptyRows(screen string, limit int) []string {
	var out []string
	for _, row := range strings.Split(screen, "\n") {
		if strings.TrimSpace(row) == "" {
			continue
		}
		if out = append(out, row); len(out) == limit {
			break
		}
	}
	return out
}

func apiBillingRowPair(first, second string) bool {
	if strings.Contains(first, apiToolOutputMark) || strings.Contains(second, apiToolOutputMark) {
		return false
	}
	return claudeHeaderRe().MatchString(first) && strings.HasSuffix(strings.TrimSpace(second), apiBillingModelSuffix)
}

func apiBillingHeaderAnywhere(screen string) bool {
	rows := nonEmptyRows(screen, -1)
	for i := 0; i+1 < len(rows); i++ {
		if apiBillingRowPair(rows[i], rows[i+1]) {
			return true
		}
	}
	return false
}

func (s *Session) apiBannerWrittenSince(mark uint64) bool {
	data, _ := s.scrollbackSince(mark)
	if len(data) == 0 {
		return false
	}
	cols, rows := s.Size()
	return apiBillingHeaderAnywhere(renderClaudeScreen(string(stripSizeMarkers(trimPartialRune(data))), int(cols), int(rows)))
}

func (s *Session) noteAPIBillingScreen(live bool) {
	s.snapshotMu.Lock()
	open := time.Since(s.apiSpawnAt) <= apiBannerWindow && (live || !acceptProbeImplemented)
	mark := s.apiProofMark
	s.snapshotMu.Unlock()
	if !open {
		return
	}
	if screen, ok := claudeScreenFresh(s); ok && apiBillingHeader(screen) && s.apiBannerWrittenSince(mark) {
		s.NoteAPIKeyAccepted()
	}
}

func (s *Session) liveQuotaKindLocked() QuotaKind {
	if s.quotaKind == QuotaNone {
		return s.quotaKind
	}
	return s.liveQuotaKindForLocked(LoadInferenceSettings())
}

func (s *Session) liveQuotaKindForLocked(set InferenceSettings) QuotaKind {
	if s.quotaKind == QuotaNone || !s.billsAPIKeyNowForLocked(set) {
		return s.quotaKind
	}
	if s.apiFB.active || s.quotaKind == QuotaTokensExhausted {
		return QuotaNone
	}
	return s.quotaKind
}

func (s *Session) acceptProcPaths() (root, home string) {
	root = "/proc"
	if h := s.hub; h != nil {
		if h.claudeProcRoot != "" {
			root = h.claudeProcRoot
		}
		home = h.claudeHome
	}
	if home == "" {
		home = defaultClaudeProbeHome()
	}
	return root, home
}

func (s *Session) CaptureRepaint(ctx context.Context, max time.Duration) (raw []byte, cols, rows int, err error) {
	done := make(chan struct{})
	defer close(done)
	_, ch, ok := s.AttachObserver(done, 0)
	if !ok {
		return nil, 0, 0, ErrSessionNotLive
	}
	drainQueued(ch)
	s.Redraw()

	limit := time.NewTimer(max)
	defer limit.Stop()
	quiet := time.NewTimer(time.Hour)
	quiet.Stop()
	defer quiet.Stop()
	var quietC <-chan time.Time
collect:
	for len(raw) < acceptCaptureCap {
		select {
		case b, open := <-ch:
			if !open {
				break collect
			}
			if b = stripSizeMarkers(b); len(b) == 0 {
				continue
			}
			raw = append(raw, b...)
			quiet.Reset(acceptQuietWindow)
			quietC = quiet.C
		case <-quietC:
			break collect
		case <-limit.C:
			break collect
		case <-ctx.Done():
			return nil, 0, 0, ctx.Err()
		}
	}
	if len(raw) == 0 {
		return nil, 0, 0, fmt.Errorf("%w: session %s", ErrAcceptNoRepaint, s.ID)
	}
	c, r := s.Size()
	return raw, int(c), int(r), nil
}

func drainQueued(ch <-chan []byte) {
	for drained := false; !drained; {
		select {
		case _, open := <-ch:
			drained = !open
		default:
			drained = true
		}
	}
}

func acceptBlockReason(failover bool, holds int, quota QuotaKind, lastSwitch, now time.Time, settle time.Duration) string {
	switch {
	case failover:
		return acceptReasonFailover
	case holds > 0:
		return acceptReasonHold
	case quota == QuotaTokensExhausted:
		return acceptReasonQuota
	case !lastSwitch.IsZero() && now.Sub(lastSwitch) < settle:
		return acceptReasonSettle
	}
	return ""
}

func (s *Session) acceptCheck(settle time.Duration) (reason string, locked bool) {
	return s.acceptCheckSince(settle, time.Time{})
}

func (s *Session) acceptCheckSince(settle time.Duration, since time.Time) (reason string, locked bool) {
	set := s.inferenceWhen(s.quotaLatchedNow)
	s.snapshotMu.Lock()
	if !s.inputMu.TryLock() {
		s.snapshotMu.Unlock()
		return acceptReasonBusy, false
	}
	reason = acceptBlockReason(s.claudeFO.running, s.inputHolds, s.liveQuotaKindForLocked(set), s.claudeFO.lastSwitchAt, time.Now(), settle)
	if reason == "" && !since.IsZero() && s.operatorKeyAt.After(since) {
		reason = acceptReasonPerson
	}
	s.snapshotMu.Unlock()
	return reason, true
}

func (s *Session) AcceptBlocked(settle time.Duration) string {
	reason, locked := s.acceptCheck(settle)
	if locked {
		s.inputMu.Unlock()
	}
	return reason
}

func (s *Session) AcceptAccountEmail() string {
	store := ActiveClaudeAccountStore()
	if store == nil {
		return ""
	}
	s.snapshotMu.Lock()
	id := s.effectiveClaudeAccountLocked()
	s.snapshotMu.Unlock()
	acct, err := store.Get(id)
	if err != nil || !acct.Enabled {
		return ""
	}
	ident := store.Identity(acct)
	if !ident.SignedIn {
		return ""
	}
	return asciiLowerEmail(strings.TrimSpace(ident.Email))
}

func acceptBlockedError(reason string) error {
	if reason == acceptReasonPerson {
		return fmt.Errorf("%w: %w", ErrAcceptBlocked, ErrAcceptPerson)
	}
	return fmt.Errorf("%w: %s", ErrAcceptBlocked, reason)
}

func (s *Session) WriteAcceptKey(b []byte, settle time.Duration) error {
	return s.WriteAcceptKeySince(b, settle, time.Time{})
}

func (s *Session) WriteAcceptKeySince(b []byte, settle time.Duration, since time.Time) error {
	reason, locked := s.acceptCheckSince(settle, since)
	if reason != "" {
		if locked {
			s.inputMu.Unlock()
		}
		return acceptBlockedError(reason)
	}
	defer s.inputMu.Unlock()
	stage := s.switchOutcomeKeyStage()
	if _, err := s.Write(b); err != nil {
		return fmt.Errorf("accept key: %w", err)
	}
	if stage != "" {
		s.noteSwitchOutcomeKeySent(stage, string(b) == "\r")
	}
	return nil
}

func (s *Session) AcceptPeekScreen() (string, bool) {
	return readClaudeScreen(s)
}
