package supervisor

import (
	"context"
	"log"
	"os"
	"sync"
	"time"
)

type Child struct {
	Name string
	Run  func(ctx context.Context) error
}

type Opts struct {
	MaxRestarts      int
	Window           time.Duration
	WatchdogDeadline time.Duration
	Escalate         func(code int)
}

func (o *Opts) withDefaults() Opts {
	out := *o
	if out.MaxRestarts <= 0 {
		out.MaxRestarts = 5
	}
	if out.Window <= 0 {
		out.Window = 30 * time.Second
	}
	if out.WatchdogDeadline <= 0 {
		out.WatchdogDeadline = 30 * time.Second
	}
	if out.Escalate == nil {
		out.Escalate = os.Exit
	}
	return out
}

type Supervisor struct {
	opts Opts

	mu     sync.Mutex
	beats  time.Time
	beatCh chan struct{}
	nowFn  func() time.Time
}

func New(opts Opts) *Supervisor {
	o := opts.withDefaults()
	return &Supervisor{
		opts:   o,
		beats:  time.Now(),
		beatCh: make(chan struct{}, 1),
		nowFn:  time.Now,
	}
}

func (s *Supervisor) Heartbeat() {
	s.mu.Lock()
	s.beats = s.nowFn()
	s.mu.Unlock()
	select {
	case s.beatCh <- struct{}{}:
	default:
	}
	sdNotify("WATCHDOG=1")
}

func (s *Supervisor) Run(ctx context.Context, children ...Child) {
	sdNotify("READY=1")

	var wg sync.WaitGroup
	for _, ch := range children {
		ch := ch
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.runChild(ctx, ch)
		}()
	}

	if s.opts.WatchdogDeadline > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.watchdog(ctx)
		}()
	}

	wg.Wait()
}

func (s *Supervisor) runChild(ctx context.Context, ch Child) {
	var restarts []time.Time
	for {
		err := ch.Run(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("supervisor: child %q exited with error: %v — restarting", ch.Name, err)
		} else {
			log.Printf("supervisor: child %q exited cleanly — restarting", ch.Name)
		}
		now := s.nowFn()
		restarts = append(restarts, now)
		restarts = trimWindow(restarts, now, s.opts.Window)
		if shouldEscalate(restarts, s.opts.MaxRestarts) {
			log.Printf("supervisor: child %q exceeded %d restarts in %s — escalating",
				ch.Name, s.opts.MaxRestarts, s.opts.Window)
			s.opts.Escalate(1)
			return
		}
	}
}

func (s *Supervisor) watchdog(ctx context.Context) {
	ticker := time.NewTicker(s.opts.WatchdogDeadline / 2)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			last := s.beats
			s.mu.Unlock()
			if s.nowFn().Sub(last) > s.opts.WatchdogDeadline {
				log.Printf("supervisor: watchdog: no heartbeat for %s — escalating", s.opts.WatchdogDeadline)
				s.opts.Escalate(1)
				return
			}
		}
	}
}

func shouldEscalate(restarts []time.Time, maxRestarts int) bool {
	return len(restarts) > maxRestarts
}

func trimWindow(restarts []time.Time, now time.Time, window time.Duration) []time.Time {
	cutoff := now.Add(-window)
	i := 0
	for i < len(restarts) && restarts[i].Before(cutoff) {
		i++
	}
	return restarts[i:]
}
