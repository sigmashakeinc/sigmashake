package terminal

import (
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	autoHibernateMinutesEnv  = "SSG_TERMINAL_AUTO_HIBERNATE_MINUTES"
	autoHibernateAttachedEnv = "SSG_TERMINAL_AUTO_HIBERNATE_ATTACHED"
	autoHibernateMinMinutes  = 15
	autoHibernateMaxMinutes  = 10080
	autoHibernatePeriod      = time.Minute
	autoHibernateMaxPerSweep = 4
	autoHibernateRetryAfter  = 30 * time.Minute
)

type AutoHibernatePolicy struct {
	IdleAfter       time.Duration
	IncludeAttached bool
}

func (p AutoHibernatePolicy) Enabled() bool { return p.IdleAfter > 0 }

func AutoHibernatePolicyFromEnv(getenv func(string) string) (p AutoHibernatePolicy, warn string) {
	if getenv == nil {
		getenv = os.Getenv
	}
	raw := strings.TrimSpace(getenv(autoHibernateMinutesEnv))
	if raw == "" || raw == "0" {
		return AutoHibernatePolicy{}, ""
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < autoHibernateMinMinutes || n > autoHibernateMaxMinutes {
		return AutoHibernatePolicy{}, autoHibernateMinutesEnv + " must be an integer from " +
			strconv.Itoa(autoHibernateMinMinutes) + " to " + strconv.Itoa(autoHibernateMaxMinutes) +
			": automatic hibernate is off"
	}
	p.IdleAfter = time.Duration(n) * time.Minute
	switch strings.ToLower(strings.TrimSpace(getenv(autoHibernateAttachedEnv))) {
	case "1", "true", "on", "yes":
		p.IncludeAttached = true
	}
	return p, ""
}

type AutoHibernateStatus struct {
	LastSweepAt     time.Time
	IdleMinutes     int
	Hibernated      int
	FreedBytes      uint64
	Enabled         bool
	IncludeAttached bool
}

type autoHibernateState struct {
	mu         sync.Mutex
	policy     AutoHibernatePolicy
	nextAt     time.Time
	lastSweep  time.Time
	refusedAt  map[string]time.Time
	hibernated int
	freed      uint64
	running    atomic.Bool
}

var autoHibernateStates sync.Map

var autoHibernateBoxEmpty = func(s *Session) bool {
	screen, ok := claudeScreenFresh(s)
	return ok && claudeInputBox(screen) == claudeInputEmpty
}

var autoHibernateShellJobs = detectShellForeignJobs

func autoHibernateWorkRunning(s *Session) bool {
	if claudeToolBusyFresh(s) {
		return true
	}
	if autoHibernateShellJobs(s) {
		return true
	}
	hs, ok := claudeHookLookup(s.ID)
	if !ok {
		return true
	}
	if sid := s.AgentSessionIDSnapshot(); sid == "" || hs.sessionID != sid {
		return true
	}
	return autoHibernateTurnOpen(hs) || autoHibernateStopStale(hs) || autoHibernateTimersOrTasks(hs)
}

func autoHibernateTurnOpen(hs claudeHookPane) bool {
	return hs.restored || !hs.turnKnown || hs.busy || !hs.sessionEndAt.IsZero()
}

func autoHibernateStopStale(hs claudeHookPane) bool {
	return hs.lastStopAt.IsZero() || !hs.lastStopAt.After(hs.busySince) || !hs.lastStopAt.After(hs.sessionStartAt)
}

func autoHibernateTimersOrTasks(hs claudeHookPane) bool {
	return !hs.cronKnown || hs.cronCount > 0 || hs.bgTasks > 0 || len(hs.liveSubagents) > 0
}

func (h *Hub) SetAutoHibernate(p AutoHibernatePolicy) {
	if h == nil {
		return
	}
	v, _ := autoHibernateStates.LoadOrStore(h, &autoHibernateState{refusedAt: map[string]time.Time{}})
	st := v.(*autoHibernateState)
	st.mu.Lock()
	st.policy, st.nextAt = p, time.Time{}
	st.mu.Unlock()
	if p.Enabled() {
		log.Printf("[terminal/hibernate] automatic hibernate is on: idle %d min, attached panes %v",
			int(p.IdleAfter/time.Minute), p.IncludeAttached)
	}
}

func autoHibernateStateFor(h *Hub) *autoHibernateState {
	if h == nil {
		return nil
	}
	if v, ok := autoHibernateStates.Load(h); ok {
		return v.(*autoHibernateState)
	}
	return nil
}

func (h *Hub) AutoHibernateStatus() AutoHibernateStatus {
	st := autoHibernateStateFor(h)
	if st == nil {
		return AutoHibernateStatus{}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	return AutoHibernateStatus{
		Enabled:         st.policy.Enabled(),
		IdleMinutes:     int(st.policy.IdleAfter / time.Minute),
		IncludeAttached: st.policy.IncludeAttached,
		LastSweepAt:     st.lastSweep,
		Hibernated:      st.hibernated,
		FreedBytes:      st.freed,
	}
}

func (h *Hub) autoHibernateTick() {
	st := autoHibernateStateFor(h)
	if st == nil {
		return
	}
	now := hibernateNow()
	st.mu.Lock()
	p := st.policy
	switch {
	case !p.Enabled():
		st.mu.Unlock()
		return
	case st.nextAt.IsZero():
		st.nextAt = now.Add(autoHibernatePeriod)
		st.mu.Unlock()
		return
	case now.Before(st.nextAt):
		st.mu.Unlock()
		return
	}
	st.nextAt = now.Add(autoHibernatePeriod)
	st.mu.Unlock()
	if !st.running.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer st.running.Store(false)
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[terminal/hibernate] automatic sweep panic: %v", r)
			}
		}()
		h.autoHibernateSweep(p)
	}()
}

func autoHibernateRetryable(code string) bool {
	switch code {
	case HibernateReasonBusy, HibernateReasonWaiting, HibernateReasonActive:
		return true
	}
	return false
}

func (h *Hub) autoHibernateSweep(p AutoHibernatePolicy) int {
	st := autoHibernateStateFor(h)
	if st == nil || !p.Enabled() {
		return 0
	}
	now := hibernateNow()
	cands := h.HibernateCandidates(p.IdleAfter)
	st.noteSweepCandidates(cands, now)

	done := 0
	for _, c := range cands {
		if done >= autoHibernateMaxPerSweep {
			break
		}
		if h.autoHibernateOne(st, p, c, now) {
			done++
		}
	}
	return done
}

func (st *autoHibernateState) noteSweepCandidates(cands []HibernateCandidate, now time.Time) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.lastSweep = now
	present := make(map[string]bool, len(cands))
	for _, c := range cands {
		present[c.ID] = true
	}
	for id := range st.refusedAt {
		if !present[id] {
			delete(st.refusedAt, id)
		}
	}
}

func (h *Hub) autoHibernateOne(st *autoHibernateState, p AutoHibernatePolicy, c HibernateCandidate, now time.Time) bool {
	if !c.Hibernatable || (c.Attached > 0 && !p.IncludeAttached) {
		return false
	}
	if st.refusalWaiting(c.ID, now) {
		return false
	}
	s := h.Get(c.ID)
	if s == nil || !autoHibernateBoxEmpty(s) || autoHibernateWorkRunning(s) {
		return false
	}
	res, err := s.Hibernate(p.IdleAfter)
	if err != nil {
		st.noteRefusal(c.ID, err, now)
		return false
	}
	st.mu.Lock()
	st.hibernated++
	if res.MemKnown {
		st.freed += res.FreedBytes
	}
	delete(st.refusedAt, c.ID)
	st.mu.Unlock()
	log.Printf("[terminal/hibernate] automatic hibernate of %s: idle %d min, freed %d MiB, reaped %d",
		c.ID, int(c.IdleSeconds/60), res.FreedBytes>>20, res.Reaped)
	return true
}

func (st *autoHibernateState) refusalWaiting(id string, now time.Time) bool {
	st.mu.Lock()
	at, waiting := st.refusedAt[id]
	st.mu.Unlock()
	return waiting && now.Sub(at) < autoHibernateRetryAfter
}

func (st *autoHibernateState) noteRefusal(id string, err error, now time.Time) {
	code := HibernateReasonCode(err)
	if autoHibernateRetryable(code) {
		return
	}
	st.mu.Lock()
	st.refusedAt[id] = now
	st.mu.Unlock()
	log.Printf("[terminal/hibernate] automatic hibernate of %s refused: %s", id, code)
}
