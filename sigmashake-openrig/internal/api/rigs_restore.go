package api

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"sigmashake-openrig/internal/brief"
	"sigmashake-openrig/internal/datadir"
	"sigmashake-openrig/internal/seat"
	"sigmashake-openrig/internal/spec"
	"sigmashake-openrig/internal/store"
)

type restoreView struct {
	name       string
	rig        store.Rig
	sessions   map[string]seat.Session
	asleep     map[string]bool
	recovering map[string]bool
	revived    []string
	reread     bool
}

func (s *Server) restoreView(ctx context.Context, name string, rig store.Rig) (*restoreView, error) {
	sessions, err := s.sessionMap(ctx)
	if err == nil {
		sessions, err = s.settleWarmup(ctx, rig, sessions)
	}
	if err != nil {
		return nil, err
	}
	v := &restoreView{
		name: name, rig: s.clearUnreaped(rig, sessions), sessions: sessions,
		asleep: map[string]bool{}, recovering: map[string]bool{},
	}
	for i := range v.rig.Seats {
		s.classifySeat(ctx, v, i)
	}
	if v.reread {
		v.rig, _ = s.d.Store.Get(name)
	}
	return v, nil
}

func (s *Server) classifySeat(ctx context.Context, v *restoreView, i int) {
	st := v.rig.Seats[i]
	x, ok := v.sessions[st.SessionID]
	if !ok || st.Host != "" {
		return
	}
	if live(st.Status) {
		st = s.trackHeld(v.name, st, x)
	} else {
		var take bool
		if st, take = s.takeNotLive(ctx, v, st, x); !take {
			return
		}
	}
	v.rig.Seats[i] = st
	if x.Asleep() || stuckSeat(s.d.HostGOOS, st, x) {
		v.asleep[st.ID] = true
	}
}

func (s *Server) takeNotLive(ctx context.Context, v *restoreView, st store.Seat, x seat.Session) (store.Seat, bool) {
	switch {
	case x.Dormant:
		return st, false
	case x.Recovering:
		v.recovering[st.ID] = true
		return st, false
	case !s.holdNow(st, x) && !rowKeepsClaude(s.d.HostGOOS, x):
		return st, false
	}
	st = s.reviveExited(ctx, v.name, st, x)
	v.reread = true
	if !st.Held && !stuckSeat(s.d.HostGOOS, st, x) {
		v.revived = append(v.revived, st.ID)
	}
	return st, true
}

func (s *Server) noteRevived(name string, revived []string) {
	if len(revived) == 0 {
		return
	}
	s.notes.Add(1)
	go func() {
		defer s.notes.Done()
		nctx, cancel := context.WithTimeout(s.life, s.opLimit(len(revived)))
		defer cancel()
		for _, id := range revived {
			s.noteWoken(nctx, name, id, wokeNote)
		}
	}()
}

type restorePlan struct {
	ids      []string
	relaunch map[string]bool
	members  []spec.Member
	culture  string
}

func (s *Server) planRestore(name string, v *restoreView) (restorePlan, error) {
	order, err := v.rig.Spec.LaunchOrder()
	if err != nil {
		return restorePlan{}, err
	}
	culture, err := brief.ReadCulture(v.rig.Spec.CultureFile)
	if err != nil {
		return restorePlan{}, err
	}
	p := restorePlan{relaunch: map[string]bool{}, culture: culture}
	p.ids = s.restoreIDs(name, order, v, p.relaunch)
	for _, m := range v.rig.Spec.Members() {
		if p.relaunch[m.ID] {
			p.members = append(p.members, m)
		}
	}
	return p, nil
}

func (s *Server) restoreIDs(name string, order []string, v *restoreView, relaunch map[string]bool) []string {
	var ids []string
	for _, id := range order {
		for _, st := range v.rig.Seats {
			if st.ID != id {
				continue
			}
			pick, fresh := s.restoreChoice(name, st, v)
			if pick {
				ids = append(ids, id)
			}
			if fresh {
				relaunch[id] = true
			}
		}
	}
	return ids
}

func (s *Server) restoreChoice(name string, st store.Seat, v *restoreView) (pick, fresh bool) {
	switch {
	case v.asleep[st.ID]:
		return true, false
	case st.Host != "":
		again := relaunchHostMember(st) && !s.inFlight(name, st.ID)
		return again, again
	case v.recovering[st.ID]:
		return false, false
	case !live(st.Status) || st.SessionID == "":
		return true, true
	}
	return false, false
}

func (s *Server) restoreCapError(name string, v *restoreView, p restorePlan) string {
	kept := 0
	for _, st := range v.rig.Seats {
		if st.Host != "" {
			continue
		}
		if live(st.Status) && !p.relaunch[st.ID] || v.recovering[st.ID] {
			kept++
		}
		if st.Unreaped {
			kept++
		}
	}
	return s.capError(name, kept+sessionSeats(p.members), v.sessions)
}

func (s *Server) restoreRun(ctx context.Context, v *restoreView, p restorePlan, keep bool) (outcomes, launched []Outcome) {
	outcomes, ids, cleared := s.wakeOrClear(ctx, v.rig, p.ids, v.sessions)
	for _, st := range v.rig.Seats {
		if v.recovering[st.ID] {
			outcomes = append(outcomes, Outcome{Seat: st.ID, Error: recoveringNote})
		}
	}
	if len(ids) == 0 {
		return outcomes, nil
	}
	if s.sessionsOff(ctx) {
		for _, id := range ids {
			outcomes = append(outcomes, Outcome{Seat: id, Error: datadir.SessionsOffText})
		}
		return outcomes, nil
	}
	launched = s.launchSeats(ctx, v.rig.Spec, ids, keep, false, p.culture)
	for i := range launched {
		launched[i].Relaunched = launched[i].OK && cleared[launched[i].Seat]
	}
	return append(outcomes, launched...), launched
}

func seatByID(seats []store.Seat, id string) store.Seat {
	var st store.Seat
	for _, x := range seats {
		if x.ID == id {
			st = x
		}
	}
	return st
}

type wakeResult struct {
	out     *Outcome
	launch  bool
	cleared bool
}

func (s *Server) wakeStep(ctx context.Context, rig string, st store.Seat, x seat.Session, present bool, notes *sync.WaitGroup) wakeResult {
	if st.Host != "" {
		return wakeResult{launch: true}
	}
	if st.SessionID == "" {
		return s.reapThenLaunch(ctx, rig, st)
	}
	if present && x.Asleep() {
		if res, done := s.tryWake(ctx, rig, st, notes); done {
			return res
		}
	}
	return s.replaceSession(ctx, rig, st, x, present)
}

func (s *Server) reapThenLaunch(ctx context.Context, rig string, st store.Seat) wakeResult {
	if o, ok := s.reapMarked(ctx, rig, st); !ok {
		return wakeResult{out: &o}
	}
	return wakeResult{launch: true}
}

func (s *Server) tryWake(ctx context.Context, rig string, st store.Seat, notes *sync.WaitGroup) (wakeResult, bool) {
	werr := s.wake(ctx, rig, st)
	if werr == nil {
		notes.Add(1)
		go func() {
			defer notes.Done()
			s.noteWoken(ctx, rig, st.ID, wokeNote)
		}()
		return wakeResult{out: &Outcome{Seat: st.ID, OK: true}}, true
	}
	if !s.sessionGone(ctx, st.SessionID, werr) {
		return wakeResult{out: s.keepAsleep(ctx, rig, st, werr)}, true
	}
	s.d.Logf("restore %s: the session is gone, launching again: %v", st.Address, werr)
	return wakeResult{}, false
}

func (s *Server) keepAsleep(ctx context.Context, rig string, st store.Seat, werr error) *Outcome {
	s.d.Logf("restore %s: wake refused, the seat keeps its session: %v", st.Address, werr)
	msg := wakeRefused + brief.Truncate(brief.Clean(werr.Error()), 200)
	held := s.heldForReset(ctx, st.SessionID)
	relaunch := errors.Is(werr, seat.ErrNotResumed) && !held
	s.setSeat(rig, st.ID, func(x *store.Seat) {
		x.Status, x.Asleep, x.Error, x.Relaunch = store.Ready, true, msg, relaunch
		x.Held, x.HeldEnded = held, 0
	})
	return &Outcome{Seat: st.ID, OK: false, Error: msg}
}

func (s *Server) replaceSession(ctx context.Context, rig string, st store.Seat, x seat.Session, present bool) wakeResult {
	if present && x.HeldForReset() {
		s.d.Logf("restore %s: the session is held until a Claude account resets; not deleted", st.Address)
		return wakeResult{out: &Outcome{Seat: st.ID, OK: false, Error: errHeld}}
	}
	if o := s.stopOld(ctx, rig, st); o != nil {
		return wakeResult{out: o}
	}
	if o, ok := s.reapMarked(ctx, rig, st); !ok {
		return wakeResult{out: &o}
	}
	return wakeResult{launch: true, cleared: true}
}

func (s *Server) stopOld(ctx context.Context, rig string, st store.Seat) *Outcome {
	cctx, cancel := cleanupContext(ctx, 1)
	err := s.d.Seats.Stop(cctx, st.SessionID)
	cancel()
	if err == nil {
		return nil
	}
	s.d.Logf("restore %s: old session did not stop: %v", st.Address, err)
	msg := "the old session did not stop, so no new one started: " + err.Error()
	if !refusalText(st.Error) {
		s.setSeat(rig, st.ID, func(x *store.Seat) { x.Error = msg })
	}
	return &Outcome{Seat: st.ID, OK: false, Error: msg}
}

func (s *Server) anyWarming(rig store.Rig, by map[string]seat.Session) bool {
	for _, st := range rig.Seats {
		if x, ok := by[st.SessionID]; ok && st.SessionID != "" && s.warmingSeat(st, x) {
			return true
		}
	}
	return false
}

func settleEnd(ctx context.Context, sessions map[string]seat.Session) (map[string]seat.Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return sessions, nil
}

func settleListError(ctx, wctx context.Context, sessions map[string]seat.Session, err error) (map[string]seat.Session, error) {
	if ctx.Err() == nil && wctx.Err() != nil {
		return sessions, nil
	}
	return nil, err
}

var errWakeTimeout = errors.New("the session did not wake in the ssg serve list in time")

func (s *Server) sessionRow(ctx context.Context, id string) (seat.Session, bool, error) {
	list, err := s.d.Seats.Sessions(ctx)
	if err != nil {
		return seat.Session{}, false, err
	}
	for _, x := range list {
		if x.ID == id {
			return x, true, nil
		}
	}
	return seat.Session{}, false, nil
}

func rowFailure(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return errWakeTimeout
	case err != nil:
		return fmt.Errorf("readiness check failed: %w", err)
	}
	return nil
}

func (s *Server) pollRow(ctx context.Context, id string, limit time.Duration, stop func(seat.Session) bool) (seat.Session, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var last seat.Session
	for {
		x, found, err := s.sessionRow(ctx, id)
		if e := rowFailure(ctx, err); e != nil {
			return last, e
		}
		if found {
			last = x
			if stop(x) {
				return x, nil
			}
		}
		select {
		case <-ctx.Done():
			return last, errWakeTimeout
		case <-time.After(s.d.Poll):
		}
	}
}

func (s *Server) waitRecovered(ctx context.Context, id string, x seat.Session) (seat.Session, error) {
	if !x.Recovering {
		return x, nil
	}
	y, err := s.pollRow(ctx, id, s.d.ReadyTimeout, func(x seat.Session) bool { return !x.Recovering })
	if err != nil {
		return x, errors.New("ssg serve was still waking the session when the wait ended")
	}
	if y.Dormant {
		return x, errors.New("the session went dormant again while ssg serve woke it")
	}
	return y, nil
}

func (s *Server) waitClaudeShows(ctx context.Context, id string, x seat.Session) seat.Session {
	if !liveAgentReported(s.d.HostGOOS) || x.LiveAgent == "claude" || x.NoAgentResumed() {
		return x
	}
	y, err := s.pollRow(ctx, id, 2*s.d.ReadyTimeout, func(x seat.Session) bool {
		return x.LiveAgent == "claude" || x.Dormant || x.NoAgentResumed() && !x.Recovering
	})
	if err != nil {
		s.d.Logf("wake %s: Claude did not show under the pane yet: %v", id, err)
	}
	if y.ID == id {
		return y
	}
	return x
}

func wakeRefusedRow(goos string, x seat.Session) bool {
	return x.NoAgentResumed() && !(liveAgentReported(goos) && x.LiveAgent == "claude")
}
