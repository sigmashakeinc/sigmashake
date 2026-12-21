package accept

import (
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const usedAskMax = 1024

type seenEntry struct {
	key string
	at  time.Time
}

func (e *Engine) firstSeen(v terminal.AcceptView, d Decision) time.Time {
	key := v.StateKey + "\x00" + judgeKey(d)
	now := e.cfg.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.seen[v.ID]
	if !ok || s.key != key {
		s = seenEntry{key: key, at: now}
		e.seen[v.ID] = s
	}
	return s.at
}

func (e *Engine) pruneUsedLocked(now time.Time) {
	for id, at := range e.usedAsk {
		if at.Before(now.Add(-EgressAskWindow - askClockSkew)) {
			delete(e.usedAsk, id)
		}
	}
}

func (e *Engine) askUnavailable(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pruneUsedLocked(e.cfg.Now())
	_, used := e.usedAsk[id]
	return used || len(e.usedAsk) >= usedAskMax || e.seenFile.isClaimed(id)
}

func (e *Engine) askConsumed(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, used := e.usedAsk[id]
	return used || e.seenFile.isClaimed(id)
}

func (e *Engine) claimAsk(a EgressAsk) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pruneUsedLocked(e.cfg.Now())
	if _, used := e.usedAsk[a.ID]; used || len(e.usedAsk) >= usedAskMax || a.ID == "" || e.seenFile.isClaimed(a.ID) {
		return false
	}
	e.usedAsk[a.ID] = a.At
	e.seenFile.claim(a.ID, e.cfg.Now())
	return true
}
