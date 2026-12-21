package terminal

import (
	"sync"
	"time"
)

const (
	APILimitCreditLow  = "credit_low"
	APILimitSpendLimit = "spend_limit"
)

const (
	apiLimitCreditPhrase    = "credit balance is too low"
	apiLimitSpendPhrase     = "reached your specified api usage limits"
	apiLimitWorkspacePhrase = "workspace api usage limits"
)

type APILimitEvent struct {
	At   int64  `json:"at"`
	Kind string `json:"kind"`
}

var (
	apiLimitMu   sync.Mutex
	apiLimitLast *APILimitEvent
)

func (s *Session) noteAPILimitFirstHit(kind string) bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.apiLimitSeen[kind] {
		return false
	}
	if s.apiLimitSeen == nil {
		s.apiLimitSeen = make(map[string]bool, 2)
	}
	s.apiLimitSeen[kind] = true
	return true
}

func (s *Session) resetAPILimitSeen() {
	s.snapshotMu.Lock()
	s.apiLimitSeen = nil
	s.snapshotMu.Unlock()
}

func (s *Session) billsAPIKeyLocked() bool {
	return s.billsAPIKeyLockedFor(LoadInferenceSettings())
}

func (s *Session) billsAPIKeyLockedFor(set InferenceSettings) bool {
	bills, _ := s.billsAPIKeyForLocked(set)
	return bills
}

func (s *Session) billsAPIKeyForLocked(set InferenceSettings) (bills, known bool) {
	set, _ = pinViewFor(set, s.shellInf)
	if set.Provider == ProviderHybrid && s.apiUsage && set.APIUsageEnabled() && set.APIKey != "" {
		set.Provider = ProviderAPIKey
	}
	if set.EffectiveProvider() != ProviderAPIKey {
		return false, false
	}
	sh := s.shellInf
	switch {
	case sh == (inferenceShell{}):
		return false, false
	case sh.unknown:
		return true, false
	}
	return sh.sig == (inferenceState{settings: set}).sig(), true
}

func (s *Session) billsAPIKey() bool {
	set := LoadInferenceSettings()
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.billsAPIKeyLockedFor(set)
}

func (s *Session) apiKeyLimitReadLocked(tail, chunk []byte) bool {
	return s.Agent == claudeAgentID && detectAPILimit(tail, chunk) != "" && s.billsAPIKeyLocked()
}

func RecordAPILimit(at time.Time, kind string) {
	apiLimitMu.Lock()
	apiLimitLast = &APILimitEvent{At: at.UnixMilli(), Kind: kind}
	apiLimitMu.Unlock()
}

func LastAPILimit() (ev APILimitEvent, ok bool) {
	apiLimitMu.Lock()
	defer apiLimitMu.Unlock()
	if apiLimitLast == nil {
		return APILimitEvent{}, false
	}
	return *apiLimitLast, true
}

func ResetAPILimitForTest() {
	apiLimitMu.Lock()
	apiLimitLast = nil
	apiLimitMu.Unlock()
}

func apiLimitAt[T ~string | ~[]byte](text T, i int) (kind string, n int) {
	switch text[i] | 0x20 {
	case 'c':
		if quotaHasFolded(text, i, apiLimitCreditPhrase) {
			return APILimitCreditLow, len(apiLimitCreditPhrase)
		}
	case 'r':
		if quotaHasFolded(text, i, apiLimitSpendPhrase) {
			return APILimitSpendLimit, len(apiLimitSpendPhrase)
		}
	case 'w':
		if quotaHasFolded(text, i, apiLimitWorkspacePhrase) {
			return APILimitSpendLimit, len(apiLimitWorkspacePhrase)
		}
	}
	return "", 0
}

func ClassifyAPILimit(text string) string {
	for i := 0; i < len(text); i++ {
		if kind, _ := apiLimitAt(text, i); kind != "" {
			return kind
		}
	}
	return ""
}

func detectAPILimit(tail, chunk []byte) string {
	for i := 0; i < len(chunk); i++ {
		if kind, _ := apiLimitAt(chunk, i); kind != "" {
			return kind
		}
	}
	if len(tail) == 0 {
		return ""
	}
	head := chunk[:min(len(chunk), quotaTailMax-1)]
	var joined [2 * quotaTailMax]byte
	n := copy(joined[:], tail)
	n += copy(joined[n:], head)
	for i := 0; i < len(tail); i++ {
		if kind, l := apiLimitAt(joined[:n], i); kind != "" && i+l > len(tail) {
			return kind
		}
	}
	return ""
}
