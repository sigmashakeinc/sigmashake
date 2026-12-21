package terminal

import (
	"errors"
	"log"
)

var claudeMenuProcessExit = platformClaudeMenuProcessExit

func (s *Session) exitClaudeMenuByProcess(stop *claudeLimitStop) (exited, sent bool) {
	if claudeSigtermDisabled() {
		return false, false
	}
	work := stop != nil && stop.manual && claudeBackgroundWorkNow(s)
	exited, err := claudeMenuProcessExit(s)
	if exited {
		if work {
			stop.stopped = true
		}
		log.Printf("[terminal/claude-failover] session %s: exit path=process (the rate-limit menu was open)", s.ID)
		sleepFunc(claudeSigtermSettle)
		return true, true
	}
	if errors.Is(err, ErrClaudeSigtermUnsupported) {
		return false, false
	}
	log.Printf("[terminal/claude-failover] session %s: process exit failed: %v", s.ID, err)
	var sentErr claudeSigtermSentError
	return false, errors.As(err, &sentErr)
}
