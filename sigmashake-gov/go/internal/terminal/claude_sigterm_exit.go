package terminal

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"syscall"
	"time"
)

const (
	EnvClaudeSigterm = "SSG_TERMINAL_CLAUDE_SIGTERM"

	claudeSigtermTimeout  = 10 * time.Second
	claudeSigtermPoll     = 100 * time.Millisecond
	claudeSigtermPollFast = 20 * time.Millisecond
	claudeSigtermSettle   = claudeInterruptSpacing
)

var (
	ErrClaudeSigtermUnsupported = errors.New("terminal: exit of claude by signal is not supported on this platform")
	ErrClaudeSigtermIdentity    = errors.New("terminal: the claude process of the pane is not verified")
	ErrClaudeSigtermNoClaude    = errors.New("terminal: no claude process under the pane shell")
	ErrClaudeSigtermRemains     = errors.New("terminal: another claude process still runs under the pane shell")
)

type claudeSigtermOps struct {
	shellPid   func() int
	claudePids func(shell int) []int
	headless   func(pid int) bool
	verify     func(pid, shell int, paneID string) bool
	signal     func(pid int, sig syscall.Signal) error
	alive      func(pid int) bool
	sessionEnd func() time.Time
	sleep      func(time.Duration)
	now        func() time.Time
}

var claudeSigtermSupported = platformClaudeSigtermSupported

var claudeSigtermOpsFor = platformClaudeSigtermOps

var claudeSigtermEnv = os.Getenv

func unsupportedClaudeSigtermOps(*Session) (claudeSigtermOps, error) {
	return claudeSigtermOps{}, ErrClaudeSigtermUnsupported
}

func baseClaudeSigtermOps(s *Session) claudeSigtermOps {
	return claudeSigtermOps{
		sessionEnd: func() time.Time {
			st, _ := claudeHookState(s.ID)
			return st.sessionEndAt
		},
		sleep: func(d time.Duration) { sleepFunc(d) },
		now:   time.Now,
	}
}

func claudeSigtermDisabled() bool {
	switch strings.ToLower(strings.TrimSpace(claudeSigtermEnv(EnvClaudeSigterm))) {
	case "0", "false", "off":
		return true
	}
	return false
}

func exitClaudeBySignal(s *Session, timeout time.Duration) (exited bool, err error) {
	ops, err := claudeSigtermOpsFor(s)
	if err != nil {
		return false, err
	}
	return runClaudeSigterm(s.ID, ops, timeout)
}

func runClaudeSigterm(paneID string, ops claudeSigtermOps, timeout time.Duration) (bool, error) {
	shell := ops.shellPid()
	if shell <= 0 {
		return false, fmt.Errorf("%w: the pane has no shell process", ErrClaudeSigtermIdentity)
	}
	pid, err := claudeSigtermTarget(ops, shell)
	if err != nil {
		return false, err
	}
	if pid <= 1 || pid == os.Getpid() || !ops.verify(pid, shell, paneID) {
		return false, ErrClaudeSigtermIdentity
	}
	endBefore := ops.sessionEnd()
	if err := ops.signal(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return claudeSigtermGone(ops, shell, pid)
		}
		return false, fmt.Errorf("send SIGTERM: %w", err)
	}
	exited, err := claudeSigtermWaitExit(ops, shell, pid, endBefore, timeout)
	if err != nil {
		err = claudeSigtermSentError{err: err}
	}
	return exited, err
}

type claudeSigtermSentError struct{ err error }

func (e claudeSigtermSentError) Error() string { return e.err.Error() }
func (e claudeSigtermSentError) Unwrap() error { return e.err }

func claudeSigtermTarget(ops claudeSigtermOps, shell int) (int, error) {
	var targets []int
	for _, p := range ops.claudePids(shell) {
		if p > 0 && !ops.isHeadless(p) {
			targets = append(targets, p)
		}
	}
	switch len(targets) {
	case 0:
		return 0, ErrClaudeSigtermNoClaude
	case 1:
		return targets[0], nil
	}
	return 0, fmt.Errorf("%w: %d interactive claude processes run below the pane shell", ErrClaudeSigtermIdentity, len(targets))
}

func claudeSigtermWaitExit(ops claudeSigtermOps, shell, pid int, endBefore time.Time, timeout time.Duration) (bool, error) {
	deadline := ops.now().Add(timeout)
	gap := claudeSigtermPoll
	for {
		if !ops.alive(pid) {
			return claudeSigtermGone(ops, shell, pid)
		}
		now := ops.now()
		if ops.sessionEnd().After(endBefore) {
			gap = claudeSigtermPollFast
		}
		if !now.Before(deadline) {
			return false, fmt.Errorf("claude did not exit within %s of the SIGTERM", timeout)
		}
		ops.sleep(gap)
	}
}

func (o claudeSigtermOps) isHeadless(pid int) bool {
	return o.headless != nil && o.headless(pid)
}

func claudeSigtermGone(ops claudeSigtermOps, shell, pid int) (bool, error) {
	for _, other := range ops.claudePids(shell) {
		if other > 0 && other != pid && !ops.isHeadless(other) && ops.alive(other) {
			return false, ErrClaudeSigtermRemains
		}
	}
	return true, nil
}

func (s *Session) claudeSigtermRefusal(manual bool, stop *claudeLimitStop) string {
	if claudeSigtermDisabled() {
		return "the kill switch " + EnvClaudeSigterm + " is off"
	}
	if manual {
		return ""
	}
	if stop != nil {
		if claudeAutoBusyFor(s, stop) {
			return "claude is busy (a foreground tool, a dialog or an unreadable state)"
		}
		if claudeInputDeferredFor(s, stop) {
			return "the input box is not provably empty"
		}
		return ""
	}
	return s.claudePoliteSigtermRefusal()
}

func (s *Session) claudePoliteSigtermRefusal() string {
	if why := s.claudeHookSigtermRefusal(); why != "" {
		return why
	}
	if busy, _ := claudeAutoBusyDetailScreen(s); busy {
		return "claude is not provably idle"
	}
	if claudeToolBusyFresh(s) {
		return "a tool shell runs below claude"
	}
	if claudeInputDeferred(s) {
		return "the input box is not provably empty"
	}
	return ""
}

func (s *Session) claudeHookSigtermRefusal() string {
	st, fresh := claudeHookState(s.ID)
	if !fresh {
		return ""
	}
	stuck := st.busy && claudeHookTurnStuck(st, claudeSessionStateFresh(s)) && claudeHookIdleOverrules(s)
	switch {
	case st.busy && !stuck:
		return "claude is busy (hook state)"
	case st.bgTasks > 0:
		return "claude has background tasks (hook state)"
	case len(st.liveSubagents) > 0:
		return "claude has live subagents (hook state)"
	}
	return ""
}

func (s *Session) exitClaudeViaSigtermTried(manual bool, stop *claudeLimitStop) (exited, signalled bool) {
	if !claudeSigtermSupported() {
		return false, false
	}
	if why := s.claudeSigtermRefusal(manual, stop); why != "" {
		s.logClaudeExitPath(why)
		return false, false
	}
	work := stop != nil && stop.manual && claudeBackgroundWorkNow(s)
	exited, err := exitClaudeBySignal(s, claudeSigtermTimeout)
	if !exited {
		log.Printf("[terminal/claude-failover] session %s: exit path=keystrokes (SIGTERM exit failed: %v)", s.ID, err)
		var sent claudeSigtermSentError
		return false, errors.As(err, &sent)
	}
	if work {
		stop.stopped = true
	}
	log.Printf("[terminal/claude-failover] session %s: exit path=sigterm", s.ID)
	sleepFunc(claudeSigtermSettle)
	return true, true
}
