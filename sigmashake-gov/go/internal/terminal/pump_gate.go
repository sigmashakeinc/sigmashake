package terminal

import (
	"errors"
	"log"
	"os"
	"sync"
	"time"
)

const pumpPauseTimeout = 2 * time.Second

type readInterrupter interface {
	InterruptRead() error
	ClearReadInterrupt() error
}

type pumpGate struct {
	resume  chan struct{}
	running int
	reading int
	parked  int
	mu      sync.Mutex
	paused  bool
	wake    bool
}

func (s *Session) pumpEnter() {
	g := &s.pump
	g.mu.Lock()
	g.running++
	g.mu.Unlock()
}

func (s *Session) pumpLeave() {
	g := &s.pump
	g.mu.Lock()
	g.running--
	g.mu.Unlock()
}

func (s *Session) pumpBeforeRead() {
	g := &s.pump
	g.mu.Lock()
	for g.paused {
		ch := g.resume
		g.parked++
		g.mu.Unlock()
		<-ch
		g.mu.Lock()
		g.parked--
	}
	g.reading++
	g.mu.Unlock()
}

func (s *Session) pumpAfterRead() {
	g := &s.pump
	g.mu.Lock()
	g.reading--
	g.mu.Unlock()
}

func (s *Session) pumpIsPaused() bool {
	g := &s.pump
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.paused
}

func (s *Session) pausePump() {
	g := &s.pump
	g.mu.Lock()
	if g.paused {
		g.mu.Unlock()
		return
	}
	g.paused = true
	g.wake = false
	g.resume = make(chan struct{})
	g.mu.Unlock()

	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	if ri, ok := pty.(readInterrupter); ok {
		if err := ri.InterruptRead(); err == nil {
			g.mu.Lock()
			g.wake = true
			g.mu.Unlock()
		}
	}
}

func (s *Session) pumpQuiet() bool {
	g := &s.pump
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running == 0 {
		return true
	}
	idle := g.parked
	if !g.wake {
		idle += g.reading
	}
	return idle >= g.running
}

func (s *Session) resumePump() {
	g := &s.pump
	g.mu.Lock()
	if !g.paused {
		g.mu.Unlock()
		return
	}
	g.mu.Unlock()

	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	if ri, ok := pty.(readInterrupter); ok {
		_ = ri.ClearReadInterrupt()
	}

	g.mu.Lock()
	if g.paused {
		g.paused = false
		g.wake = false
		close(g.resume)
	}
	g.mu.Unlock()
}

func pumpWakeErr(err error) bool {
	return errors.Is(err, os.ErrDeadlineExceeded)
}

func (h *Hub) pausePumps() []*Session {
	h.mu.RLock()
	live := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		if s.isDormant() {
			continue
		}
		live = append(live, s)
	}
	h.mu.RUnlock()

	for _, s := range live {
		s.pausePump()
	}
	deadline := time.Now().Add(pumpPauseTimeout)
	for _, s := range live {
		for !s.pumpQuiet() {
			if time.Now().After(deadline) {
				log.Printf("[terminal/inherit] pump of session %s did not stop in %s", s.ID, pumpPauseTimeout)
				break
			}
			time.Sleep(time.Millisecond)
		}
	}
	return live
}
