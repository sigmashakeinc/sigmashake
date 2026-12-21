package emergency

import (
	"sync"
	"time"
)

const (
	GateWaitStart   = 60 * time.Second
	PromptWaitStart = 30 * time.Second
	ResumeAfter     = 5 * time.Minute
	HardLimit       = 30 * time.Minute
)

const (
	PauseGateWait   = "gate-wait"
	PausePromptWait = "prompt-wait"
)

type PauseInputs struct {
	GateWait   map[string]time.Duration
	PromptWait map[string]time.Duration
}

type PauseState struct {
	Active bool
	Since  time.Time
	Until  time.Time
	Reason string
}

type Pause struct {
	mu           sync.Mutex
	now          func() time.Time
	active       bool
	since        time.Time
	reason       string
	hardUntil    time.Time
	quietSince   time.Time
	ignoreBefore time.Time
}

func NewPause(now func() time.Time) *Pause { return &Pause{now: now} }

func (p *Pause) Eval(honored []string, in PauseInputs) PauseState {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if len(honored) == 0 {
		p.reset()
		p.ignoreBefore = time.Time{}
		return p.stateLocked()
	}
	if p.active {
		p.stepActive(now, honored, in)
	}
	if !p.active {
		p.maybeStart(now, honored, in)
	}
	return p.stateLocked()
}

func (p *Pause) stepActive(now time.Time, honored []string, in PauseInputs) {
	if !now.Before(p.hardUntil) {
		p.endAt(now)
		return
	}
	if anyWait(honored, in) {
		p.quietSince = time.Time{}
		return
	}
	if p.quietSince.IsZero() {
		p.quietSince = now
	}
	if now.Sub(p.quietSince) >= ResumeAfter {
		p.endAt(now)
	}
}

func (p *Pause) maybeStart(now time.Time, honored []string, in PauseInputs) {
	for _, kind := range []struct {
		waits  map[string]time.Duration
		over   time.Duration
		reason string
	}{
		{in.GateWait, GateWaitStart, PauseGateWait},
		{in.PromptWait, PromptWaitStart, PausePromptWait},
	} {
		for _, id := range honored {
			w := kind.waits[id]
			if w > kind.over && now.Add(-w).After(p.ignoreBefore) {
				p.active, p.since, p.reason = true, now, kind.reason
				p.hardUntil = now.Add(HardLimit)
				p.quietSince = time.Time{}
				return
			}
		}
	}
}

func anyWait(honored []string, in PauseInputs) bool {
	for _, id := range honored {
		if _, ok := in.GateWait[id]; ok {
			return true
		}
		if _, ok := in.PromptWait[id]; ok {
			return true
		}
	}
	return false
}

func (p *Pause) endAt(now time.Time) {
	p.reset()
	p.ignoreBefore = now
}

func (p *Pause) reset() {
	p.active, p.reason = false, ""
	p.since, p.hardUntil, p.quietSince = time.Time{}, time.Time{}, time.Time{}
}

func (p *Pause) Resume() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active {
		p.endAt(p.now())
	}
}

func (p *Pause) State() PauseState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stateLocked()
}

func (p *Pause) stateLocked() PauseState {
	if !p.active {
		return PauseState{}
	}
	until := p.hardUntil
	if !p.quietSince.IsZero() {
		if q := p.quietSince.Add(ResumeAfter); q.Before(until) {
			until = q
		}
	}
	return PauseState{Active: true, Since: p.since, Until: until, Reason: p.reason}
}
