package server

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	gateStateInterval = 2 * time.Second
	gateStatusTTL     = 15 * time.Second
	gateStatusTimeout = 4 * time.Second
	gateStatusFailTTL = 5 * time.Second
)

func gateLocksDir() string {
	if d := os.Getenv("BUILD_GATE_DIR"); d != "" {
		return d
	}
	return config.Path("locks")
}

func gateScriptPath() string {
	if p := os.Getenv("SSG_GATE_SCRIPT"); p != "" {
		return p
	}
	p := filepath.Join(config.ProjectRoot(), "scripts", "build-gate.sh")
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
		return p
	}
	return ""
}

func gateStatusViaScript(gate string) *terminal.GateStatus {
	if runtime.GOOS == "windows" {
		return nil
	}
	script := gateScriptPath()
	if script == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), gateStatusTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", script, "--status-json")
	cmd.WaitDelay = time.Second
	winhide.Hide(cmd)
	cmd.Env = append(os.Environ(), "BUILD_GATE_NAME="+gate)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return terminal.ParseGateStatus(out)
}

type gateStateFeed struct {
	locksDir func() string
	statusFn func(gate string) *terminal.GateStatus
	clock    func() time.Time
	cache    terminal.GateEventCache

	mu       sync.Mutex
	status   map[string]gateStatusEntry
	inflight map[string]*gateStatusCall
}

type gateStatusEntry struct {
	st *terminal.GateStatus
	at time.Time
}

func (e gateStatusEntry) ttl() time.Duration {
	if e.st == nil {
		return gateStatusFailTTL
	}
	return gateStatusTTL
}

type gateStatusCall struct {
	done chan struct{}
	st   *terminal.GateStatus
}

func newGateStateFeed() *gateStateFeed {
	return &gateStateFeed{locksDir: gateLocksDir, statusFn: gateStatusViaScript}
}

func (f *gateStateFeed) statusFor(gate string, now time.Time) *terminal.GateStatus {
	f.mu.Lock()
	e, have := f.status[gate]
	if have && now.Sub(e.at) < e.ttl() {
		f.mu.Unlock()
		return e.st
	}
	if c, ok := f.inflight[gate]; ok {
		f.mu.Unlock()
		if have {
			return e.st
		}
		<-c.done
		return c.st
	}
	c := &gateStatusCall{done: make(chan struct{})}
	if f.inflight == nil {
		f.inflight = map[string]*gateStatusCall{}
	}
	f.inflight[gate] = c
	f.mu.Unlock()

	if have {
		go func() {
			defer func() {
				if rec := recover(); rec != nil {
					log.Printf("[gate-state] status renewal panic for %q: %v", gate, rec)
				}
			}()
			f.fetchStatus(gate, c)
		}()
		return e.st
	}
	f.fetchStatus(gate, c)
	return c.st
}

func (f *gateStateFeed) clockNow() time.Time {
	if f.clock != nil {
		return f.clock()
	}
	return time.Now()
}

func (f *gateStateFeed) fetchStatus(gate string, c *gateStatusCall) {
	defer func() {
		f.mu.Lock()
		if f.status == nil {
			f.status = map[string]gateStatusEntry{}
		}
		f.status[gate] = gateStatusEntry{st: c.st, at: f.clockNow()}
		delete(f.inflight, gate)
		f.mu.Unlock()
		close(c.done)
	}()
	c.st = f.statusFn(gate)
}

func (f *gateStateFeed) compute(now time.Time) terminal.GateState {
	files := terminal.GateEventFiles(f.locksDir())
	events := make(map[string][]terminal.GateEvent, len(files))
	for gate, path := range files {
		events[gate], _ = f.cache.Events(path)
	}
	first := terminal.BuildGateState(events, nil, now)
	need := map[string]bool{}
	mark := func(j terminal.GateJob) {
		if j.State == "queued" || j.State == "running" {
			need[j.Gate] = true
		}
	}
	for _, jobs := range first.Panes {
		for _, j := range jobs {
			mark(j)
		}
	}
	for _, j := range first.Jobs {
		mark(j)
	}
	if len(need) == 0 {
		return first
	}
	status := make(map[string]*terminal.GateStatus, len(need))
	for gate := range need {
		status[gate] = f.statusFor(gate, now)
	}
	return terminal.BuildGateState(events, status, now)
}

func (r *Router) gateFeed() *gateStateFeed {
	r.gateFeedOnce.Do(func() { r.gateFeedVal = newGateStateFeed() })
	return r.gateFeedVal
}

func (r *Router) handleTerminalGateState(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, r.gateFeed().compute(time.Now()))
}

type gateStatePoller struct {
	hub      *SSEHub
	feed     *gateStateFeed
	interval time.Duration
	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup

	last []byte
}

func newGateStatePoller(hub *SSEHub, feed *gateStateFeed, interval time.Duration) *gateStatePoller {
	return &gateStatePoller{hub: hub, feed: feed, interval: interval, stopCh: make(chan struct{})}
}

func (p *gateStatePoller) Start() {
	p.wg.Add(1)
	go p.loop()
}

func (p *gateStatePoller) Stop() {
	p.stopOnce.Do(func() { close(p.stopCh) })
	p.wg.Wait()
}

func (p *gateStatePoller) loop() {
	defer p.wg.Done()
	t := time.NewTicker(p.interval)
	defer t.Stop()
	for {
		select {
		case <-p.stopCh:
			return
		case <-t.C:
			p.tick(time.Now())
		}
	}
}

func (p *gateStatePoller) tick(now time.Time) {
	if p.hub.ClientCount() == 0 {
		p.last = nil
		return
	}
	state := p.feed.compute(now)
	body, err := json.Marshal(state)
	if err != nil || bytes.Equal(body, p.last) {
		return
	}
	p.last = body
	p.hub.Broadcast("gate-state", state)
}
