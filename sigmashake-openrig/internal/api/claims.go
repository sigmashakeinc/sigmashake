package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"sigmashake-openrig/internal/brief"
	"sigmashake-openrig/internal/clients"
	"sigmashake-openrig/internal/seat"
	"sigmashake-openrig/internal/store"
)

const wokeNote = "You were asleep. Run queue %s list, then heartbeat or claim again."

const relaunchNote = "You run in a new conversation: openrig launched this seat again and released its claims. Read your inbox every 30 s for up to 2 minutes for the slice state, then run queue %s list and claim."

func (s *Server) releaseSeatClaims(ctx context.Context, rig string, seats []string, reason string) {
	if s.d.Mail == nil || len(seats) == 0 {
		return
	}
	cur, ok := s.d.Store.Get(rig)
	if !ok || cur.Swarm == "" {
		return
	}
	rows, listed := s.swarmTaskRows(ctx, rig, cur.Swarm)
	if !listed {
		return
	}
	for _, t := range claimedBy(rows, seatSet(seats)) {
		s.releaseClaim(ctx, rig, t.id, t.by, reason)
	}
}

func seatSet(ids []string) map[string]bool {
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	return set
}

func (s *Server) swarmTaskRows(ctx context.Context, rig, swarm string) (rows []any, listed bool) {
	out, status, err := s.d.Mail.Op(ctx, "swarm", "tasks", map[string]any{"swarm": swarm})
	if err != nil || status != http.StatusOK {
		s.d.Logf("release claims of %s: task list failed (HTTP %d): %v", rig, status, err)
		return nil, false
	}
	rows, _ = out["tasks"].([]any)
	return rows, true
}

type heldTaskRef struct{ id, by string }

func claimedBy(rows []any, want map[string]bool) []heldTaskRef {
	var held []heldTaskRef
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		id, _ := row["id"].(string)
		by, _ := row["claimed_by"].(string)
		if row["status"] == "claimed" && id != "" && want[by] {
			held = append(held, heldTaskRef{id: id, by: by})
		}
	}
	return held
}

func (s *Server) releaseClaim(ctx context.Context, rig, id, by, reason string) {
	_, status, err := s.d.Mail.Op(ctx, "swarm", "done", map[string]any{
		"task": id, "worker": by, "ok": false, "result": "seat stopped: " + reason,
	})
	if err != nil || status != http.StatusOK {
		s.d.Logf("release claim %s of seat %s failed (HTTP %d): %v", id, by, status, err)
		return
	}
	s.clearBlock(rig, id)
}

func (s *Server) cancelSwarm(ctx context.Context, swarm string) {
	if s.d.Mail == nil || swarm == "" {
		return
	}
	_, status, err := s.d.Mail.Op(ctx, "swarm", "cancel", map[string]any{"swarm": swarm})
	if err != nil || status != http.StatusOK && status != http.StatusConflict {
		s.d.Logf("swarm cancel %s failed (HTTP %d): %v", swarm, status, err)
	}
}

const wakeNoteTries = 5

func unknownRecipient(err error) bool {
	return err != nil && strings.Contains(err.Error(), "unknown_recipient")
}

func (s *Server) noteWoken(ctx context.Context, rig, seatID, format string) {
	n := &wakeNote{rig: rig, text: fmt.Sprintf(format, rig), mailOpen: s.d.Mail != nil, nudgeOpen: true}
	for try := 0; try < wakeNoteTries; try++ {
		if !s.pollWait(ctx, try) {
			return
		}
		st, ok := s.wakeNoteSeat(rig, seatID)
		if !ok {
			return
		}
		mailAgain := s.wakeMail(ctx, n, &st)
		nudgeAgain, done := s.wakeNudge(ctx, n, st)
		if done {
			return
		}
		if !mailAgain && !nudgeAgain {
			break
		}
	}
	if n.last != "" {
		s.d.Logf("wake note to %s failed: %s", rig+"/"+seatID, brief.Truncate(brief.Clean(n.last), 200))
	}
}

type wakeNote struct {
	rig, text string
	mailSent  bool
	mailOpen  bool
	nudgeOpen bool
	last      string
}

func (s *Server) pollWait(ctx context.Context, try int) bool {
	if try == 0 {
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(8 * s.d.Poll):
		return true
	}
}

func (s *Server) wakeNoteSeat(rig, seatID string) (st store.Seat, ok bool) {
	cur, found := s.d.Store.Get(rig)
	if !found {
		return store.Seat{}, false
	}
	for _, x := range cur.Seats {
		if x.ID == seatID {
			st = x
		}
	}
	return st, st.ID != ""
}

func (s *Server) wakeMail(ctx context.Context, n *wakeNote, st *store.Seat) bool {
	if !n.mailOpen || n.mailSent {
		return false
	}
	if st.Mailbox == "" {
		*st = s.refreshMailbox(ctx, n.rig, *st)
	}
	if st.Mailbox == "" {
		return true
	}
	err := s.d.Mail.Send(ctx, senderID, st.Mailbox, "rig:"+n.rig, n.text+"\n"+replyFooter(n.rig, st.ID))
	switch {
	case err == nil:
		n.mailSent = true
		return false
	case errors.Is(err, clients.ErrRecipientDead) || unknownRecipient(err):
		n.last = err.Error()
		*st = s.refreshMailbox(ctx, n.rig, *st)
		return true
	}
	n.mailOpen, n.last = false, err.Error()
	return false
}

func (s *Server) wakeNudge(ctx context.Context, n *wakeNote, st store.Seat) (again, done bool) {
	if !n.nudgeOpen {
		return false, false
	}
	line := nudgeText
	if !n.mailSent {
		line = "Rig message: " + oneLine(n.text)
	}
	_, err := s.nudgeSeat(ctx, n.rig, st, line)
	if err == nil {
		return false, true
	}
	n.last = err.Error()
	if errors.Is(err, seat.ErrNotReady) {
		again = !errors.Is(err, seat.ErrNoClaude) || liveAgentReported(s.d.HostGOOS)
	}
	n.nudgeOpen = again
	return again, false
}
