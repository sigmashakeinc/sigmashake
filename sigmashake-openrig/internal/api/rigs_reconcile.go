package api

import (
	"context"

	"sigmashake-openrig/internal/seat"
	"sigmashake-openrig/internal/store"
)

func (s *Server) failUnstarted(rigs []store.Rig) {
	for _, rig := range rigs {
		for _, st := range rig.Seats {
			if st.Status == store.Starting && st.SessionID == "" && st.Host == "" {
				s.setSeat(rig.Name, st.ID, func(x *store.Seat) {
					x.Status, x.Error = store.Failed, "the daemon stopped before this seat started"
				})
			}
		}
	}
}

func (s *Server) reconcileSeat(ctx context.Context, rig string, st store.Seat, byID map[string]seat.Session) ([2]string, bool) {
	if st.SessionID == "" || st.Host != "" {
		return [2]string{}, false
	}
	x, present := byID[st.SessionID]
	if st.Status == store.Exited {
		return s.reconcileExited(ctx, rig, st, x, present)
	}
	if !live(st.Status) {
		return [2]string{}, false
	}
	if present {
		st = s.trackHeld(rig, st, x)
	}
	return s.reconcileLive(ctx, rig, st, x, present)
}

func (s *Server) reconcileExited(ctx context.Context, rig string, st store.Seat, x seat.Session, present bool) ([2]string, bool) {
	if !present || x.Dormant || x.Recovering || !(s.holdNow(st, x) || rowKeepsClaude(s.d.HostGOOS, x)) {
		return [2]string{}, false
	}
	if s.reviveExited(ctx, rig, st, x).Held {
		return [2]string{}, false
	}
	return [2]string{rig, st.ID}, true
}

func (s *Server) reconcileLive(ctx context.Context, rig string, st store.Seat, x seat.Session, present bool) ([2]string, bool) {
	switch {
	case rowGone(x, present):
		s.markGone(rig, st.ID)
	case x.Asleep():
		s.markAsleep(rig, st)
	case x.ClaudeExited() && !st.Held:
		s.markClaudeExited(rig, st)
	case needsFill(st, x):
		return s.markRowRunning(ctx, rig, st, x)
	}
	return [2]string{}, false
}

func rowGone(x seat.Session, present bool) bool {
	return !present || x.Dormant && !x.Asleep()
}

func needsFill(st store.Seat, x seat.Session) bool {
	return st.Status == store.Starting || st.Mailbox == "" && x.AgentSessionID != "" || wasAsleep(st)
}

func (s *Server) markGone(rig, id string) {
	s.setSeat(rig, id, func(y *store.Seat) {
		y.Status, y.Asleep = store.Exited, false
		if y.Error == asleepNote || refusalText(y.Error) {
			y.Error = ""
		}
	})
}

func (s *Server) markAsleep(rig string, st store.Seat) {
	if st.Status == store.Ready && st.Asleep && st.Error != "" && !st.Relaunch {
		return
	}
	s.setSeat(rig, st.ID, func(y *store.Seat) {
		y.Status, y.Asleep, y.Relaunch = store.Ready, true, false
		if y.Error == "" {
			y.Error = asleepNote
		}
	})
}

func (s *Server) markClaudeExited(rig string, st store.Seat) {
	if st.Status == store.Ready && st.Asleep && st.Error != "" && st.Error != asleepNote && !(refusalText(st.Error) && !st.Relaunch) {
		return
	}
	s.setSeat(rig, st.ID, func(y *store.Seat) {
		y.Status, y.Asleep, y.Relaunch = store.Ready, true, true
		if y.Error == "" || y.Error == asleepNote {
			y.Error = claudeExitedNote
		}
	})
}

func (s *Server) markRowRunning(ctx context.Context, rig string, st store.Seat, x seat.Session) ([2]string, bool) {
	mb := st.Mailbox
	if mb == "" {
		mb = s.mailboxFor(ctx, x.AgentSessionID)
	}
	fill := st.Mailbox == "" && mb != ""
	woke := wasAsleep(st)
	if woke && refusalHolds(s.d.HostGOOS, st, x) {
		s.keepRefusal(rig, st, x)
		return [2]string{}, false
	}
	if st.Status != store.Starting && !fill && !woke {
		return [2]string{}, false
	}
	s.setSeat(rig, st.ID, func(y *store.Seat) { settleRunning(y, x, mb, fill, woke) })
	return [2]string{rig, st.ID}, woke
}

func (s *Server) keepRefusal(rig string, st store.Seat, x seat.Session) {
	if rel := stuckSeat(s.d.HostGOOS, st, x); rel != st.Relaunch {
		s.setSeat(rig, st.ID, func(y *store.Seat) { y.Relaunch = rel })
	}
}

func settleRunning(y *store.Seat, x seat.Session, mb string, fill, woke bool) {
	if y.Status == store.Starting {
		y.Status, y.Error = store.Ready, ""
	}
	y.Asleep = false
	if y.Error == asleepNote || woke && refusalText(y.Error) {
		y.Error = ""
	}
	if fill {
		y.AgentSessionID, y.Mailbox = x.AgentSessionID, mb
	}
}
