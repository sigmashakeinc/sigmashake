package terminal

import "time"

func (h *Hub) activityLiveSessions() []activityLive {
	var out []activityLive
	for _, s := range h.List() {
		if s.AgentSnapshot() != claudeAgentID {
			continue
		}
		l := activityLive{
			SID:     s.AgentSessionIDSnapshot(),
			Slot:    s.ClaudeAccountSnapshot(),
			Dormant: s.IsDormant(),
			Dirs:    s.claudeTranscriptDirs(),
		}
		if hs, ok := claudeHookUsable(s); ok && claudeHookKnowsTurn(hs) {
			l.HookKnown, l.HookAgents = true, len(hs.liveSubagents)
			if hs.busy {
				l.HookAgents++
			}
		}
		if info, _ := s.ClaudeFailoverSnapshot(); info.ToAccount != "" {
			l.SwitchFrom, l.SwitchTo, l.SwitchAt = info.FromAccount, info.ToAccount, info.SwitchedAt
		}
		out = append(out, l)
	}
	return out
}

func (h *Hub) ClaudeActivity(store *ClaudeAccountStore) ClaudeActivitySnapshot {
	h.activityOnce.Do(func() { h.activity = newActivityTracker() })
	return h.activity.Get(activityDeps{
		live: h.activityLiveSessions,
		windowStart: func(slot string) time.Time {
			if store == nil {
				return time.Time{}
			}
			a, err := store.Get(slot)
			if err != nil {
				return time.Time{}
			}
			reset := store.UsageCached(a).FiveHourResetsAt
			if reset <= 0 {
				return time.Time{}
			}
			return time.UnixMilli(reset).Add(-activityFallback5h)
		},
	})
}

func (h *Hub) StopClaudeActivity() {
	h.activityOnce.Do(func() { h.activity = newActivityTracker() })
	h.activity.stop()
}
