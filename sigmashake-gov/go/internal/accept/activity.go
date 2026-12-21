package accept

import (
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const NeedsManual = "manual"

type NeedsYou struct {
	Reason string `json:"reason"`
	Since  int64  `json:"since"`
}

type Activity struct {
	JudgingSince int64     `json:"judgingSince"`
	NeedsYou     *NeedsYou `json:"needsYou"`
	AnsweredAt   int64     `json:"answeredAt"`
}

type needsEntry struct {
	key    string
	reason string
	since  time.Time
}

type activityEntry struct {
	judging  time.Time
	needs    *needsEntry
	answered time.Time
}

func (a *activityEntry) empty() bool {
	return a.judging.IsZero() && a.needs == nil && a.answered.IsZero()
}

type activityStore struct {
	mu sync.Mutex
	m  map[string]*activityEntry
}

func newActivityStore() *activityStore { return &activityStore{m: map[string]*activityEntry{}} }

func (s *activityStore) entryLocked(id string) *activityEntry {
	a := s.m[id]
	if a == nil {
		a = &activityEntry{}
		s.m[id] = a
	}
	return a
}

func (s *activityStore) tidyLocked(id string) {
	if a := s.m[id]; a != nil && a.empty() {
		delete(s.m, id)
	}
}

func (s *activityStore) judgeStart(id string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.entryLocked(id)
	a.judging = now
	a.needs = nil
}

func (s *activityStore) judgeEnd(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.m[id]; a != nil {
		a.judging = time.Time{}
	}
	s.tidyLocked(id)
}

func (s *activityStore) needsHuman(id, key, reason string, since time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.entryLocked(id)
	if a.needs != nil && a.needs.key == key {
		a.needs.reason = reason
		return
	}
	a.needs = &needsEntry{key: key, reason: reason, since: since}
}

func (s *activityStore) dialogGone(id, key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.m[id]; a != nil && a.needs != nil && (key == "" || a.needs.key != key) {
		a.needs = nil
	}
	s.tidyLocked(id)
}

func (s *activityStore) answeredKey(id string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.entryLocked(id)
	a.answered = now
	a.needs = nil
}

func (s *activityStore) retain(seen map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.m {
		if !seen[id] {
			delete(s.m, id)
		}
	}
}

func (s *activityStore) idle() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, a := range s.m {
		a.judging, a.needs = time.Time{}, nil
		s.tidyLocked(id)
	}
}

func (s *activityStore) snapshot() map[string]Activity {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]Activity, len(s.m))
	for id, a := range s.m {
		row := Activity{JudgingSince: epochMs(a.judging), AnsweredAt: epochMs(a.answered)}
		if a.needs != nil {
			row.NeedsYou = &NeedsYou{Reason: a.needs.reason, Since: epochMs(a.needs.since)}
		}
		out[id] = row
	}
	return out
}

func epochMs(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

var selfClearingSkips = map[string]bool{
	SkipJudgeError:    true,
	SkipHumanInput:    true,
	SkipInputBusy:     true,
	SkipNoRepaint:     true,
	SkipStateChanged:  true,
	SkipDialogChanged: true,
	SkipNoFooter:      true,
}

var selfClearingPrefixes = [...]string{reasonFailover, "capture-error: ", "write-error: "}

var humanSkips = map[string]bool{
	SkipJudgeDeny:      true,
	SkipJudgeBudget:    true,
	SkipNoYesOption:    true,
	SkipRisky:          true,
	SkipPowerDeny:      true,
	SkipDestructive:    true,
	SkipNotAllowlisted: true,
	SkipPersistent:     true,
	SkipDialogCut:      true,
	SkipUnknown:        true,
	SkipBadOptions:     true,
	SkipNoRecommended:  true,
	SkipQuotaScreen:    true,
	SkipRepeat:         true,
	SkipStepBound:      true,
	SkipAPIKeyPrompt:   true,
	SkipAccountCopy:    true,
}

func needsReason(s skipInfo) (reason string, ok bool) {
	if selfClearingSkips[s.reason] {
		return "", false
	}
	for _, p := range selfClearingPrefixes {
		if strings.HasPrefix(s.reason, p) {
			return "", false
		}
	}
	return NeedsManual, true
}

func (e *Engine) Activity() map[string]Activity { return e.act.snapshot() }

func (e *Engine) markNeedsHuman(v terminal.AcceptView, s skipInfo) {
	reason, ok := needsReason(s)
	if !ok {
		return
	}
	since := e.cfg.Now()
	e.mu.Lock()
	if sn, found := e.seen[v.ID]; found && strings.HasPrefix(sn.key, v.StateKey+"\x00") {
		since = sn.at
	}
	e.mu.Unlock()
	e.act.needsHuman(v.ID, v.StateKey, reason, since)
}
