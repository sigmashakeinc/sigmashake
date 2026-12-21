package terminal

import (
	"strings"
	"time"
)

var (
	switchOutcomePoll   = time.Second
	switchOutcomeWindow = 2 * time.Minute
	switchOutcomeAfter  = func(d time.Duration, f func()) (stop func()) {
		t := time.AfterFunc(d, f)
		return func() { t.Stop() }
	}
)

const switchOutcomeCleanPolls = 2

type claudeSwitchOutcome struct {
	kind, from, to string
	took           time.Duration
	at, deadline   time.Time
	dialog         bool
	showing        bool
	clean          int
	sentStage      string
	answeredBy     string
	stop           func()
}

func (o *claudeSwitchOutcome) observe(stage string, readable bool) {
	if !readable {
		o.clean = 0
		return
	}
	if stage == "" {
		o.clean++
		o.showing = false
	} else {
		o.clean = 0
		o.showing = true
		o.dialog = true
	}
	if o.sentStage != "" && o.answeredBy == "" && stage != o.sentStage {
		o.answeredBy = "engine"
	}
}

func (s *Session) noteSwitchOutcome(kind, from, to, result string, took time.Duration) {
	s.flushSwitchOutcome()
	if result != "ok" || s.isDormant() {
		logClaudeSwitchOutcome(s.ID, kind, from, to, result, false, "", took)
		return
	}
	at := now()
	o := &claudeSwitchOutcome{kind: kind, from: from, to: to, took: took, at: at, deadline: at.Add(switchOutcomeWindow)}
	s.snapshotMu.Lock()
	s.claudeFO.outcome = o
	s.snapshotMu.Unlock()
	s.scheduleSwitchOutcomePoll(o)
}

func (s *Session) scheduleSwitchOutcomePoll(o *claudeSwitchOutcome) {
	stop := switchOutcomeAfter(switchOutcomePoll, func() { s.pollSwitchOutcome(o) })
	s.snapshotMu.Lock()
	o.stop = stop
	s.snapshotMu.Unlock()
}

func (s *Session) pollSwitchOutcome(o *claudeSwitchOutcome) {
	stage, readable := s.accountCopyStage()
	closed := s.claudePaneClosed()
	s.snapshotMu.Lock()
	if s.claudeFO.outcome != o {
		s.snapshotMu.Unlock()
		return
	}
	o.observe(stage, readable)
	settled := o.dialog && o.clean >= switchOutcomeCleanPolls
	if !closed && !settled && now().Before(o.deadline) {
		s.snapshotMu.Unlock()
		s.scheduleSwitchOutcomePoll(o)
		return
	}
	s.claudeFO.outcome = nil
	s.snapshotMu.Unlock()
	s.finishSwitchOutcome(o)
}

func (s *Session) flushSwitchOutcome() {
	s.snapshotMu.Lock()
	o := s.claudeFO.outcome
	s.claudeFO.outcome = nil
	if o != nil && o.stop != nil {
		o.stop()
	}
	s.snapshotMu.Unlock()
	if o != nil {
		s.emitSwitchOutcome(o)
	}
}

func (s *Session) emitSwitchOutcome(o *claudeSwitchOutcome) {
	stage, readable := s.accountCopyStage()
	s.snapshotMu.Lock()
	o.observe(stage, readable)
	s.snapshotMu.Unlock()
	s.finishSwitchOutcome(o)
}

func (s *Session) finishSwitchOutcome(o *claudeSwitchOutcome) {
	s.snapshotMu.Lock()
	by := o.answeredBy
	if by == "" && o.dialog && s.operatorKeyAt.After(o.at) {
		by = "person"
	}
	result := switchOutcomeResult(o)
	dialog := o.dialog
	s.snapshotMu.Unlock()
	logClaudeSwitchOutcome(s.ID, o.kind, o.from, o.to, result, dialog, by, o.took)
}

func switchOutcomeResult(o *claudeSwitchOutcome) string {
	switch {
	case o.showing:
		return "stranded"
	case o.dialog && o.clean < switchOutcomeCleanPolls:
		return "unsettled"
	}
	return "ok"
}

func (s *Session) switchOutcomeArmed() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.claudeFO.outcome != nil
}

func (s *Session) switchOutcomeKeyStage() string {
	if !s.switchOutcomeArmed() {
		return ""
	}
	stage, _ := s.accountCopyStage()
	return stage
}

func (s *Session) noteSwitchOutcomeKeySent(stage string, confirm bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if o := s.claudeFO.outcome; o != nil {
		o.dialog = true
		o.clean = 0
		if confirm && o.sentStage == "" {
			o.sentStage = stage
		}
	}
}

func (s *Session) accountCopyStage() (string, bool) {
	screen, ok := claudeScreenFresh(s)
	if !ok {
		return "", false
	}
	if d := analyzeScreen(screen).Dialog; strings.HasPrefix(d, "account-copy") {
		return d, true
	}
	return "", true
}
