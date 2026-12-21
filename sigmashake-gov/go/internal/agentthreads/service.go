package agentthreads

import (
	"context"
	"sync"
	"time"
)

type Service struct {
	M         *Mirror
	Pollers   []Poller
	PollEvery time.Duration
	TickEvery time.Duration
	Logf      func(format string, args ...any)
}

func (s *Service) Run(ctx context.Context) {
	if s.TickEvery <= 0 {
		s.TickEvery = time.Second
	}
	if s.PollEvery <= 0 {
		s.PollEvery = DefaultPoll
	}
	var wg sync.WaitGroup
	for _, p := range s.Pollers {
		wg.Add(1)
		go func(p Poller) {
			defer wg.Done()
			s.runPoller(ctx, p)
		}(p)
	}
	t := time.NewTicker(s.TickEvery)
	defer t.Stop()
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-t.C:
			s.M.Tick(ctx)
		}
	}
	wg.Wait()
}

func (s *Service) runPoller(ctx context.Context, p Poller) {
	defer func() {
		if r := recover(); r != nil && s.Logf != nil {
			s.Logf("poller %s stopped after a panic: %v", p.Name(), r)
		}
	}()
	for {
		for _, u := range p.Poll() {
			s.M.Observe(u)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.PollEvery):
		}
	}
}
