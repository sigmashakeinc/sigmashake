package terminal

import (
	"errors"
	"log"
	"time"
)

var (
	restoreRetryDelay     = 2 * time.Minute
	restoreRetryMaxDelay  = 16 * time.Minute
	restoreRetryBatch     = 2
	restoreRetryMaxRounds = 30
)

func (h *Hub) liveCapAllows(ids []string) bool {
	for _, id := range ids {
		if s := h.Get(id); s == nil || !s.isDormant() {
			continue
		}
		if h.liveCapRefusal(id) == nil {
			return true
		}
	}
	return false
}

func (h *Hub) liveCapRefusal(id string) error {
	h.mu.RLock()
	defer h.mu.RUnlock()
	capWS := ""
	if s := h.sessions[id]; s != nil {
		capWS = s.capWS
	}
	return h.checkWorkspacesLocked(h.capWorkspacesForSession(id, capWS))
}

func (h *Hub) retryCapFailedRestores(ids []string) []string {
	pending := append([]string(nil), ids...)
	delay := restoreRetryDelay
	for round := 1; round <= restoreRetryMaxRounds && len(pending) > 0; round++ {
		sleepFunc(delay)
		if !h.AutoRestore() {
			log.Printf("[terminal/persist] auto-restore retry: stopped, the policy is off (%d pane(s) stay dormant)", len(pending))
			return pending
		}
		if !h.liveCapAllows(pending) {
			delay = min(delay*2, restoreRetryMaxDelay)
			log.Printf("[terminal/persist] auto-restore retry round %d: the cap check still fails, %d pane(s) wait, next try in %s", round, len(pending), delay)
			continue
		}
		delay = restoreRetryDelay
		pending = h.retryRestoreBatch(round, pending)
	}
	if len(pending) > 0 {
		log.Printf("[terminal/persist] auto-restore retry: gave up after %d rounds, %d pane(s) stay dormant", restoreRetryMaxRounds, len(pending))
	}
	return pending
}

func (h *Hub) retryRestoreBatch(round int, pending []string) []string {
	var rest []string
	done := 0
	for i, id := range pending {
		if done >= restoreRetryBatch {
			rest = append(rest, pending[i:]...)
			break
		}
		s := h.Get(id)
		if s == nil || !s.isDormant() {
			continue
		}
		done++
		err := s.EnsureLiveFrom("boot auto-restore retry")
		switch {
		case err == nil:
			log.Printf("[terminal/persist] auto-restore retry round %d: session %s recovered", round, id)
		case errors.Is(err, ErrMaxLiveSessions):
			log.Printf("[terminal/persist] auto-restore retry round %d: session %s refused again: %v", round, id, err)
			if d, ok := CapRefusalOf(err); ok && d.Limit == CapLimitWorkspace {
				done--
				rest = append(rest, id)
				continue
			}
			rest = append(rest, pending[i:]...)
			return rest
		default:
			log.Printf("[terminal/persist] auto-restore retry round %d: session %s: %v", round, id, err)
		}
	}
	return rest
}
