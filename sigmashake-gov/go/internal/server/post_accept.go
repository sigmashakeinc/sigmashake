package server

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

var postAcceptStopWait = 5 * time.Second

type postAcceptStep struct {
	name string
	run  func(closed func() bool) (stop func())
	skip func()
}

type postAcceptTiming struct {
	name string
	d    time.Duration
}

type postAcceptState struct {
	mu       sync.Mutex
	steps    []postAcceptStep
	begun    bool
	closed   bool
	acceptAt time.Time
	wg       sync.WaitGroup
	pending  int
	stops    []func()
	timings  []postAcceptTiming
}

func (s *Server) afterAccept(name string, run func(closed func() bool) func(), skip func()) {
	p := &s.post
	st := postAcceptStep{name: name, run: run, skip: skip}
	p.mu.Lock()
	switch {
	case p.closed:
		p.mu.Unlock()
		if skip != nil {
			skip()
		}
	case !p.begun:
		p.steps = append(p.steps, st)
		p.mu.Unlock()
	default:
		p.pending++
		p.wg.Add(1)
		p.mu.Unlock()
		go s.runPostStep(st)
	}
}

func (s *Server) beginPostAccept(acceptAt time.Time) {
	p := &s.post
	p.mu.Lock()
	if p.begun {
		p.mu.Unlock()
		return
	}
	p.begun = true
	p.acceptAt = acceptAt
	steps := p.steps
	p.steps = nil
	if !p.closed {
		p.pending += len(steps)
		p.wg.Add(len(steps))
	}
	closed := p.closed
	p.mu.Unlock()
	for _, st := range steps {
		if closed {
			if st.skip != nil {
				st.skip()
			}
			continue
		}
		go s.runPostStep(st)
	}
}

func (s *Server) postClosed() bool {
	s.post.mu.Lock()
	defer s.post.mu.Unlock()
	return s.post.closed
}

func (s *Server) closePostAccept() {
	s.post.mu.Lock()
	s.post.closed = true
	s.post.mu.Unlock()
}

func (s *Server) stopPostAccept() {
	p := &s.post
	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(postAcceptStopWait)
	select {
	case <-done:
	case <-timer.C:
		fmt.Fprintf(os.Stderr, "serve: a post-accept boot step still runs after %s; it stops itself when it ends\n", postAcceptStopWait)
	}
	timer.Stop()
	p.mu.Lock()
	stops := p.stops
	p.stops = nil
	p.mu.Unlock()
	for i := len(stops) - 1; i >= 0; i-- {
		stops[i]()
	}
}

func (s *Server) runPostStep(st postAcceptStep) {
	p := &s.post
	defer p.wg.Done()
	if s.postClosed() {
		if st.skip != nil {
			st.skip()
		}
		s.finishPostStep(st.name, 0, nil, false)
		return
	}
	t0 := time.Now()
	stop := st.run(s.postClosed)
	s.finishPostStep(st.name, time.Since(t0), stop, true)
}

func (s *Server) finishPostStep(name string, d time.Duration, stop func(), ran bool) {
	p := &s.post
	p.mu.Lock()
	late := p.closed
	if ran {
		p.timings = append(p.timings, postAcceptTiming{name: name, d: d})
		if !late && stop != nil {
			p.stops = append(p.stops, stop)
		}
	}
	p.pending--
	last := p.pending == 0
	timings := append([]postAcceptTiming(nil), p.timings...)
	acceptAt := p.acceptAt
	p.mu.Unlock()
	if late && stop != nil {
		stop()
	}
	if last && len(timings) > 0 {
		fmt.Fprintf(os.Stderr, "serve: post-accept segments: %s\n", postAcceptSegmentsLine(timings, time.Since(acceptAt)))
	}
}

func postAcceptSegmentsLine(timings []postAcceptTiming, done time.Duration) string {
	ms := func(d time.Duration) string { return fmt.Sprintf("%.1fms", float64(d.Microseconds())/1000) }
	parts := make([]string, 0, len(timings)+1)
	for _, t := range timings {
		parts = append(parts, t.name+"="+ms(t.d))
	}
	parts = append(parts, "done="+ms(done))
	return strings.Join(parts, " ")
}
