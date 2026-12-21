package terminal

import (
	"sync"
	"sync/atomic"
	"time"
)

var redrawNudgeDelay = 80 * time.Millisecond

var redrawQuietPeriod = 15 * time.Millisecond

var redrawQuietMax = 500 * time.Millisecond

var redrawDropInterval = 2 * time.Second

var redrawClientInterval = time.Second

type redrawState struct {
	mu            sync.Mutex
	gen           uint64
	active        atomic.Bool
	lastDrop      atomic.Int64
	lastClient    atomic.Int64
	spawnSizeSeam func()
}

func (s *Session) Size() (cols, rows uint16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Cols, s.Rows
}

func (s *Session) ptyResize(cols, rows uint16) error {
	s.mu.Lock()
	pty := s.pty
	killed := s.killed
	s.mu.Unlock()
	if pty == nil || killed {
		return ErrSessionNotLive
	}
	return s.resizePtyMarked(pty, cols, rows)
}

func (s *Session) Redraw() {
	if !s.redraw.active.CompareAndSwap(false, true) {
		return
	}
	go s.runRedraw()
}

func (s *Session) runRedraw() {
	defer s.redraw.active.Store(false)

	st := &s.redraw
	s.waitRedrawQuiet()
	st.mu.Lock()
	cols, rows := s.Size()
	if cols == 0 || rows == 0 {
		st.mu.Unlock()
		return
	}
	gen := st.gen
	nudged := rows - 1
	if rows <= 1 {
		nudged = rows + 1
	}
	err := s.ptyResize(cols, nudged)
	st.mu.Unlock()
	if err != nil {
		return
	}

	time.Sleep(redrawNudgeDelay)
	s.waitRedrawQuiet()

	st.mu.Lock()
	defer st.mu.Unlock()
	if st.gen != gen {
		return
	}
	_ = s.ptyResize(cols, rows)
}

func (s *Session) waitRedrawQuiet() {
	if redrawQuietPeriod <= 0 {
		return
	}
	deadline := time.Now().Add(redrawQuietMax)
	for {
		now := time.Now()
		last := s.LastOutput()
		if in := s.OperatorInputAt(); in.After(last) {
			last = in
		}
		wait := redrawQuietPeriod - now.Sub(last)
		if last.IsZero() || wait <= 0 || !now.Before(deadline) {
			return
		}
		time.Sleep(min(wait, time.Until(deadline)))
	}
}

func (s *Session) requestRedrawOnDrop() {
	now := time.Now().UnixNano()
	last := s.redraw.lastDrop.Load()
	if last != 0 && now-last < int64(redrawDropInterval) {
		return
	}
	s.redraw.lastDrop.Store(now)
	s.Redraw()
}

func (s *Session) RedrawRateLimited() bool {
	now := time.Now().UnixNano()
	for {
		last := s.redraw.lastClient.Load()
		if last != 0 && now-last < int64(redrawClientInterval) {
			return false
		}
		if s.redraw.lastClient.CompareAndSwap(last, now) {
			break
		}
	}
	s.Redraw()
	return true
}
