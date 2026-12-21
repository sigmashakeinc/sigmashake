package server

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
)

const liveWatchInterval = 500 * time.Millisecond

type liveCtxKey struct{}

type liveEntry struct {
	cancel  context.CancelFunc
	current func() bool
}

type liveWatch struct {
	mu      sync.Mutex
	entries map[*liveEntry]struct{}
	running bool
	stopped bool
	stop    chan struct{}
	wg      sync.WaitGroup
}

func (w *liveWatch) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.entries)
}

func (w *liveWatch) add(e *liveEntry) (ok bool, stop <-chan struct{}) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return false, nil
	}
	if w.entries == nil {
		w.entries = map[*liveEntry]struct{}{}
	}
	w.entries[e] = struct{}{}
	if !w.running {
		w.running = true
		w.stop = make(chan struct{})
		w.wg.Add(1)
		stop = w.stop
	}
	return true, stop
}

func (w *liveWatch) remove(e *liveEntry) {
	w.mu.Lock()
	delete(w.entries, e)
	w.mu.Unlock()
}

func (w *liveWatch) snapshot() []*liveEntry {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]*liveEntry, 0, len(w.entries))
	for e := range w.entries {
		out = append(out, e)
	}
	return out
}

func (w *liveWatch) idle() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.entries) > 0 {
		return false
	}
	w.running = false
	return true
}

const (
	voiceS2SBridgePath    = "/api/voice/s2s"
	terminalPeersPrefix   = "/api/terminal/peers/"
	terminalPeersConnectS = "/connect"
)

func isPeerRelayPath(path string) bool {
	name, ok := strings.CutPrefix(path, terminalPeersPrefix)
	if !ok {
		return false
	}
	name, ok = strings.CutSuffix(name, terminalPeersConnectS)
	return ok && name != "" && !strings.Contains(name, "/")
}

func isLongLivedRequest(req *http.Request) bool {
	if req.Method != http.MethodGet {
		return false
	}
	switch path := req.URL.Path; path {
	case terminalConnectPath, voiceS2SBridgePath, auditExportPath:
		return true
	default:
		return isPeerRelayPath(path) || isSSEPath(path)
	}
}

func (r *Router) liveCheck(auth authResult) func() bool {
	if r.ownerToken() == "" {
		if r.opStore == nil {
			return nil
		}
		return func() bool { return authOffReason(r.opStore, r.now()) == "" }
	}
	p := auth.principal
	if p.ID == "" || (p.Role == roleOwner && !auth.session) {
		return nil
	}
	id := gateIdentity{p: p, credential: auth.credential, session: auth.session}
	return func() bool { return r.liveCurrent(id) }
}

func (r *Router) watchLive(req *http.Request, auth authResult) (*http.Request, func()) {
	if !isLongLivedRequest(req) {
		return req, func() {}
	}
	current := r.liveCheck(auth)
	if current == nil {
		return req, func() {}
	}
	ctx, cancel := context.WithCancel(context.WithValue(req.Context(), liveCtxKey{}, true))
	e := &liveEntry{cancel: cancel, current: current}
	ok, stop := r.live.add(e)
	if !ok {
		cancel()
		return req.WithContext(ctx), func() {}
	}
	if stop != nil {
		go r.liveLoop(stop)
	}
	return req.WithContext(ctx), func() {
		r.live.remove(e)
		cancel()
	}
}

func (r *Router) liveTicker() (<-chan time.Time, func()) {
	if r.liveTick != nil {
		return r.liveTick()
	}
	t := time.NewTicker(liveWatchInterval)
	return t.C, t.Stop
}

func (r *Router) liveLoop(stop <-chan struct{}) {
	defer r.live.wg.Done()
	ticks, stopTick := r.liveTicker()
	defer stopTick()
	for {
		select {
		case <-stop:
			return
		case <-ticks:
			r.liveSweep()
			if r.live.idle() {
				return
			}
		}
	}
}

func (r *Router) liveCurrent(id gateIdentity) bool {
	if id.session {
		return r.liveSessionCurrent(id)
	}
	res, ok := credentialAuth(id.credential, r.ownerAuthAt(r.now()), r.lookupOperator)
	return ok && res.authed && res.principal.ID == id.p.ID && res.principal.Role == id.p.Role
}

func (r *Router) liveSweep() {
	for _, e := range r.live.snapshot() {
		if e.current() {
			continue
		}
		r.live.remove(e)
		e.cancel()
	}
}

func (r *Router) stopLiveWatch() {
	w := &r.live
	w.mu.Lock()
	if !w.stopped {
		w.stopped = true
		for e := range w.entries {
			e.cancel()
		}
		w.entries = nil
		if w.running {
			close(w.stop)
		}
	}
	w.mu.Unlock()
	w.wg.Wait()
}

func watchLiveWS(ws *wsServerConn, req *http.Request, done <-chan struct{}) <-chan struct{} {
	ctx := req.Context()
	if ctx.Value(liveCtxKey{}) == nil {
		return nil
	}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case <-done:
		case <-ctx.Done():
			ws.close()
		}
	}()
	return exited
}

func watchLiveWSUntilReturn(ws *wsServerConn, req *http.Request) func() {
	done := make(chan struct{})
	exited := watchLiveWS(ws, req, done)
	return func() {
		close(done)
		if exited != nil {
			<-exited
		}
	}
}
