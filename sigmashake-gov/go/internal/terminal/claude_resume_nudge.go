package terminal

import (
	"errors"
	"log"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	claudeResumeNotice = "didn't finish before the previous session ended"

	claudeNoticeAccCap = 32 << 10
)

var (
	claudeNoticeWatch     = 60 * time.Second
	claudeNoticeReadyWait = 60 * time.Second
	claudeNoticePoll      = time.Second
	claudeNoticeSettle    = 2 * time.Second
	claudeNoticeEnterGap  = 300 * time.Millisecond

	claudeNoticeProbe = func(s *Session) claudeProbe {
		root, home := "/proc", ""
		if h := s.hub; h != nil {
			if h.claudeProcRoot != "" {
				root = h.claudeProcRoot
			}
			home = h.claudeHome
		}
		if home == "" {
			home = homeDir()
		}
		return probeClaudeSession(s, root, home)
	}
	claudeNoticeReady = defaultClaudeNoticeReady
	claudeNoticePane  = defaultClaudeNoticePane
	claudeNoticeSend  = defaultClaudeNoticeSend
)

func claudeNoticeSettled(s *Session) bool {
	s.snapshotMu.Lock()
	switching := s.claudeFO.running
	last := s.lastOutput
	s.snapshotMu.Unlock()
	return !switching && !last.IsZero() && time.Since(last) >= claudeNoticeSettle
}

func defaultClaudeNoticePane(s *Session) (claudeProbe, bool) {
	if !claudeNoticeSettled(s) {
		return claudeProbe{}, false
	}
	return claudeNoticeProbe(s), true
}

func defaultClaudeNoticeReady(s *Session) bool {
	p, probed := defaultClaudeNoticePane(s)
	return probed && p.status == claudeProbeFound && p.state == "idle" && s.claudeBoxShownEmpty()
}

func defaultClaudeNoticeSend(s *Session, prompt string) error {
	t0 := now()
	if err := InjectDraft(s, prompt); err != nil {
		return err
	}
	sleepFunc(claudeNoticeEnterGap)
	if pending, typed := s.operatorSince(t0); pending || typed {
		return errors.New("the operator typed during the send")
	}
	_, err := s.Write([]byte{'\r'})
	return err
}

func (s *Session) scrollbackTotal() uint64 {
	s.lockScroll()
	defer s.scrollMu.Unlock()
	return s.scrollback.total
}

func (s *Session) scrollbackSince(from uint64) (data []byte, total uint64) {
	s.lockScroll()
	defer s.scrollMu.Unlock()
	total = s.scrollback.total
	if total <= from {
		return nil, total
	}
	n := total - from
	if n > uint64(s.scrollback.size) {
		n = uint64(s.scrollback.size)
	}
	return s.scrollback.last(int(n)), total
}

func (s *Session) bumpResumeNudgeGen() uint64 {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	s.resumeNudgeGen++
	return s.resumeNudgeGen
}

func (s *Session) startResumeNoticeWatch(deferred, convID string) {
	s.mu.Lock()
	live := s.pty != nil && !s.killed
	s.mu.Unlock()
	if !live {
		return
	}
	from := s.scrollbackTotal()
	gen := s.bumpResumeNudgeGen()
	cfg := resumeNudgeCfg{
		watch: claudeNoticeWatch, readyWait: claudeNoticeReadyWait, poll: claudeNoticePoll,
		ready: claudeNoticeReady, pane: claudeNoticePane, send: claudeNoticeSend,
		deferred: deferred, convID: convID, since: now(),
	}
	s.goClaudeBg(func() { s.watchResumeNotice(cfg, gen, from) })
}

type resumeNudgeCfg struct {
	watch, readyWait, poll time.Duration
	ready                  func(*Session) bool
	pane                   func(*Session) (claudeProbe, bool)
	send                   func(*Session, string) error
	deferred, convID       string
	since                  time.Time
}

const (
	resumeWhyNever = iota
	resumeWhyNoClaude
	resumeWhyOtherConv
	resumeWhyOperator
	resumeWhyDraft
	resumeWhyBox
)

var resumeWhyText = [...]string{
	resumeWhyNever:     "the TUI never became ready",
	resumeWhyNoClaude:  "no claude was found in the pane",
	resumeWhyOtherConv: "another conversation is in the pane",
	resumeWhyOperator:  "the operator typed first",
	resumeWhyDraft:     "an operator draft is pending",
	resumeWhyBox:       "the input box is not shown empty",
}

func (s *Session) resumeNudgeCurrent(gen uint64) bool {
	s.mu.Lock()
	live := s.pty != nil && !s.killed
	s.mu.Unlock()
	if !live {
		return false
	}
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return !s.dormant && s.resumeNudgeGen == gen
}

func (s *Session) watchResumeNotice(cfg resumeNudgeCfg, gen uint64, from uint64) {
	st := newResumeNoticeState(cfg, from)
	for {
		if !s.resumeNudgeCurrent(gen) {
			return
		}
		if !st.seen {
			s.scanResumeNotice(cfg, &st)
		}
		if st.seen && s.resumeWatchTry(cfg, gen, &st) {
			return
		}
		if time.Now().After(st.deadline) {
			s.logResumeWatchEnd(cfg, st)
			return
		}
		time.Sleep(cfg.poll)
	}
}

func (s *Session) resumeWatchTry(cfg resumeNudgeCfg, gen uint64, st *resumeNoticeState) bool {
	if held, over := s.operatorHeld(cfg, st); held {
		return over
	}
	if !s.resumeWatchReady(cfg, st) {
		return false
	}
	return s.typeResumePrompt(cfg, gen, st)
}

func (s *Session) operatorHeld(cfg resumeNudgeCfg, st *resumeNoticeState) (held, over bool) {
	pending, typed := s.operatorSince(cfg.since)
	switch {
	case cfg.deferred != "" && typed:
		st.why = resumeWhyOperator
		s.logResumeWatchEnd(cfg, *st)
		return true, true
	case pending:
		st.why = resumeWhyDraft
		return true, false
	}
	return false, false
}

func (s *Session) operatorSince(t time.Time) (pending, typed bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	pending = s.operatorDraftPending
	return pending, (pending && s.operatorTextAt.After(t)) || s.operatorSubmitAt.After(t)
}

func (s *Session) resumeWatchReady(cfg resumeNudgeCfg, st *resumeNoticeState) bool {
	if cfg.deferred == "" {
		return cfg.ready(s)
	}
	p, probed := cfg.pane(s)
	if !probed {
		return false
	}
	why, ready := resumePaneWhy(p, cfg.convID)
	if ready && !s.claudeBoxShownEmpty() {
		why, ready = resumeWhyBox, false
	}
	st.why = why
	return ready
}

func resumePaneWhy(p claudeProbe, convID string) (why int, ready bool) {
	switch {
	case p.status != claudeProbeFound:
		return resumeWhyNoClaude, false
	case p.state != "idle":
		return resumeWhyNever, false
	case convID == "" || p.sessionID != convID:
		return resumeWhyOtherConv, false
	}
	return resumeWhyNever, true
}

func newResumeNoticeState(cfg resumeNudgeCfg, from uint64) resumeNoticeState {
	st := resumeNoticeState{from: from, deadline: time.Now().Add(cfg.watch)}
	if cfg.deferred != "" {
		st.seen = true
		st.deadline = time.Now().Add(cfg.watch + cfg.readyWait)
	}
	return st
}

func (s *Session) logResumeWatchEnd(cfg resumeNudgeCfg, st resumeNoticeState) {
	switch {
	case cfg.deferred != "":
		log.Printf("[terminal/claude-resume] session %s: deferred resume prompt not typed, %s", s.ID, resumeWhyText[st.why])
	case st.seen:
		log.Printf("[terminal/claude-resume] session %s: TUI never became ready, no prompt typed", s.ID)
	}
}

type resumeNoticeState struct {
	from     uint64
	acc      []byte
	seen     bool
	why      int
	deadline time.Time
}

func (s *Session) scanResumeNotice(cfg resumeNudgeCfg, st *resumeNoticeState) {
	fresh, total := s.scrollbackSince(st.from)
	st.from = total
	st.acc = append(st.acc, fresh...)
	if len(st.acc) > claudeNoticeAccCap {
		st.acc = st.acc[len(st.acc)-claudeNoticeAccCap:]
	}
	if resumeNoticeIn(st.acc) {
		st.seen = true
		st.acc = nil
		st.deadline = time.Now().Add(cfg.readyWait)
		log.Printf("[terminal/claude-resume] session %s: background-work notice seen, waiting for a ready TUI", s.ID)
	}
}

func (s *Session) typeResumePrompt(cfg resumeNudgeCfg, gen uint64, st *resumeNoticeState) bool {
	if !s.resumeNudgeCurrent(gen) {
		return true
	}
	if held, over := s.operatorHeld(cfg, st); held {
		return over
	}
	prompt := claudeResumePrompt
	if cfg.deferred != "" {
		prompt = cfg.deferred
	}
	if err := cfg.send(s, prompt); err != nil {
		log.Printf("[terminal/claude-resume] session %s: could not type the resume prompt: %v", s.ID, err)
		return true
	}
	log.Printf("[terminal/claude-resume] session %s: typed the resume prompt", s.ID)
	if cfg.deferred != "" && s.markResumeTyped(true) {
		s.flushManifestNow()
	}
	return true
}

var claudeNoticeKey = matchForm([]byte(claudeResumeNotice))

func resumeNoticeIn(out []byte) bool {
	return strings.Contains(matchForm(out), claudeNoticeKey)
}

func matchForm(in []byte) string {
	var b strings.Builder
	b.Grow(len(in))
	for i := 0; i < len(in); {
		c := in[i]
		if c == 0x1b {
			i = skipEscape(in, i)
			continue
		}
		r, size := utf8.DecodeRune(in[i:])
		i += size
		switch {
		case r == '’':
			b.WriteByte('\'')
		case unicode.IsSpace(r), unicode.IsControl(r):
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func skipEscape(in []byte, i int) int {
	i++
	if i >= len(in) {
		return i
	}
	switch in[i] {
	case '[':
		return skipCSI(in, i+1)
	case ']':
		return skipOSC(in, i+1)
	}
	return i + 1
}

func skipCSI(in []byte, i int) int {
	for i < len(in) {
		c := in[i]
		i++
		if c >= 0x40 && c <= 0x7e {
			break
		}
	}
	return i
}

func skipOSC(in []byte, i int) int {
	for i < len(in) {
		if in[i] == 0x07 {
			return i + 1
		}
		if in[i] == 0x1b && i+1 < len(in) && in[i+1] == '\\' {
			return i + 2
		}
		i++
	}
	return i
}
