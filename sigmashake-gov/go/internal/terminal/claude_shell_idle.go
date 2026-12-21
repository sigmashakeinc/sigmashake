package terminal

import (
	"bytes"
	"log"
	"runtime"
	"time"
)

const (
	claudeShellQuiet           = 200 * time.Millisecond
	claudeShellIdlePollSpacing = 50 * time.Millisecond
	claudeShellIdlePolls       = 120
	claudeShellTailBytes       = 4096
)

var shellIdleNow = time.Now

var (
	markBracketedOn  = []byte("\x1b[?2004h")
	markBracketedOff = []byte("\x1b[?2004l")
	markCommandStart = []byte("\x1b]133;C")
)

var (
	markPromptStart = []byte("\x1b]133;A")
	markCommandDone = []byte("\x1b]133;D")
)

const shellMarkMaxLen = 8

type shellMarkState struct {
	last  byte
	seq   uint64
	dirty bool
	carry [shellMarkMaxLen - 1]byte
	n     int
}

func (s *Session) resetShellMarks() {
	s.shellOnMark.Store(false)
	s.shellMarks = shellMarkState{seq: s.inputSeq.Load()}
}

var shellMarkKinds = [...]struct {
	mark []byte
	kind byte
}{
	{markBracketedOn, 'h'},
	{markBracketedOff, 'l'},
	{markPromptStart, 'A'},
	{markCommandDone, 'A'},
	{markCommandStart, 'C'},
}

func matchShellMark(b []byte) (kind byte, n int, partial bool) {
	for _, m := range shellMarkKinds {
		if bytes.HasPrefix(b, m.mark) {
			return m.kind, len(m.mark), false
		}
		if len(b) < len(m.mark) && bytes.HasPrefix(m.mark, b) {
			partial = true
		}
	}
	return 0, 0, partial
}

func escMaybeMark(b []byte) bool {
	switch {
	case len(b) < 2:
		return true
	case b[1] == ']':
		return true
	case b[1] == '[':
		return len(b) < 3 || b[2] == '?'
	}
	return false
}

func (s *Session) learnShellMarks(chunk []byte) {
	if s.shellOnMark.Load() {
		return
	}
	st := &s.shellMarks
	if st.n > 0 {
		var tmp [2 * shellMarkMaxLen]byte
		n := copy(tmp[:], st.carry[:st.n])
		n += copy(tmp[n:], chunk[:min(len(chunk), shellMarkMaxLen)])
		kind, _, partial := matchShellMark(tmp[:n])
		st.n = 0
		if kind != 0 {
			s.noteShellMark(kind)
		} else if partial {
			st.n = copy(st.carry[:], tmp[:n])
			return
		}
	}
	for i := bytes.IndexByte(chunk, 0x1b); i >= 0; {
		if escMaybeMark(chunk[i:]) {
			kind, n, partial := matchShellMark(chunk[i:])
			if kind != 0 {
				s.noteShellMark(kind)
				i += n - 1
			} else if partial {
				st.n = copy(st.carry[:], chunk[i:])
				return
			}
		}
		i++
		j := bytes.IndexByte(chunk[i:], 0x1b)
		if j < 0 {
			return
		}
		i += j
	}
}

func (s *Session) noteShellMark(kind byte) {
	st := &s.shellMarks
	cur := s.inputSeq.Load()
	between := st.seq != cur
	if !st.dirty && !between {
		if kind == 'A' && st.last == 'h' || kind == 'h' && st.last == 'A' {
			s.shellOnMark.Store(true)
		}
	}
	st.dirty = st.dirty || between
	st.last, st.seq = kind, cur
}

func shellMarksIdle(tail []byte) (idle, marked bool) {
	on := bytes.LastIndex(tail, markBracketedOn)
	off := bytes.LastIndex(tail, markBracketedOff)
	if on < 0 && off < 0 {
		return false, false
	}
	return on > off && on > bytes.LastIndex(tail, markCommandStart), true
}

func (s *Session) shellIdle() bool {
	last := s.LastOutput()
	if last.IsZero() {
		return true
	}
	if shellIdleNow().Sub(last) < claudeShellQuiet {
		return false
	}
	if !s.shellOnMark.Load() || RunningShellFamily(s.ShellPref, runtime.GOOS) == ShellPowerShell {
		return true
	}
	tail, _ := s.Peek(claudeShellTailBytes)
	idle, marked := shellMarksIdle(tail)
	return idle || !marked
}

func (s *Session) ptyLive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pty != nil && !s.killed
}

func (s *Session) waitShellIdle() bool {
	if !s.ptyLive() {
		return true
	}
	for range claudeShellIdlePolls {
		if s.shellIdle() {
			return true
		}
		sleepFunc(claudeShellIdlePollSpacing)
	}
	log.Printf("[terminal/claude-failover] session %s: no idle shell prompt within %d ms: the keys go out anyway", s.ID, int(claudeShellIdlePolls*claudeShellIdlePollSpacing/time.Millisecond))
	return false
}

func (s *Session) typeClaudeRelaunchLine(line string) error {
	s.waitShellIdle()
	return agentInjectFunc(s, s.claudeLineWithoutAPIEnv(line))
}
