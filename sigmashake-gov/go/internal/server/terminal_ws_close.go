package server

import (
	"fmt"
	"log"
	"net"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const (
	wsCloseNormal         = 1000
	wsCloseGoingAway      = 1001
	wsCloseServiceRestart = 1012
)

var terminalWSRestartWait = newWSWait(2 * time.Second)

type wsWait struct{ ns atomic.Int64 }

func newWSWait(d time.Duration) *wsWait {
	w := &wsWait{}
	w.Set(d)
	return w
}

func (w *wsWait) Get() time.Duration { return time.Duration(w.ns.Load()) }

func (w *wsWait) Set(d time.Duration) { w.ns.Store(int64(d)) }

type terminalWSRegistry struct {
	reason   string
	conns    map[*wsServerConn]chan struct{}
	code     int
	writable map[*wsServerConn]string
	mu       sync.Mutex
	final    bool
	closing  bool
}

func (g *terminalWSRegistry) markWritable(ws *wsServerConn, sessionID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.conns[ws]; !ok {
		return
	}
	if g.writable == nil {
		g.writable = make(map[*wsServerConn]string)
	}
	g.writable[ws] = sessionID
}

func (g *terminalWSRegistry) freezeForRestart() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closing = true
	g.code, g.reason = wsCloseServiceRestart, "restart"
	seen := make(map[string]struct{}, len(g.writable))
	ids := make([]string, 0, len(g.writable))
	for _, id := range g.writable {
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func (g *terminalWSRegistry) add(ws *wsServerConn) (closing bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.conns == nil {
		g.conns = make(map[*wsServerConn]chan struct{})
	}
	g.conns[ws] = make(chan struct{})
	return g.closing
}

func (g *terminalWSRegistry) closeFrame() (int, string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.code == 0 {
		return wsCloseServiceRestart, "restart"
	}
	return g.code, g.reason
}

func (g *terminalWSRegistry) remove(ws *wsServerConn) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if done, ok := g.conns[ws]; ok {
		close(done)
		delete(g.conns, ws)
		delete(g.writable, ws)
	}
}

func (g *terminalWSRegistry) reopen() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.final {
		return
	}
	g.closing = false
	g.code, g.reason = 0, ""
}

func (g *terminalWSRegistry) closeForShutdown(wait time.Duration) (total, left int) {
	g.mu.Lock()
	g.final = true
	g.mu.Unlock()
	return g.closeAll(wsCloseGoingAway, "going away", wait)
}

func (g *terminalWSRegistry) closeForRestart(wait time.Duration) (total, left int) {
	return g.closeAll(wsCloseServiceRestart, "restart", wait)
}

func (g *terminalWSRegistry) closeForRestartResult(wait time.Duration) wsCloseResult {
	return g.closeAllResult(wsCloseServiceRestart, "restart", wait, nil)
}

func (g *terminalWSRegistry) closeForRestartHandoff(wait time.Duration) (wsCloseResult, *wsHandoff) {
	ho := &wsHandoff{reg: g}
	res := g.closeAllResult(wsCloseServiceRestart, "restart", wait, ho)
	return res, ho
}

type wsCloseResult struct {
	Total, Loopback, Remote, Left, HandedOff int
	Elapsed                                  time.Duration
}

func (r wsCloseResult) reexecLine() string {
	return fmt.Sprintf("[serve] reexec: closed %d ws (loopback %d, remote %d), left %d, handed off %d, elapsed %d ms\n",
		r.Total, r.Loopback, r.Remote, r.Left, r.HandedOff, r.Elapsed.Milliseconds())
}

var terminalWSPeerLoopback = wsPeerIsLoopback

func wsPeerIsLoopback(ws *wsServerConn) bool {
	if ws == nil || ws.conn == nil {
		return false
	}
	addr := ws.conn.RemoteAddr()
	if addr == nil {
		return false
	}
	var ip net.IP
	if ta, ok := addr.(*net.TCPAddr); ok {
		ip = ta.IP
	} else if host, _, err := net.SplitHostPort(addr.String()); err == nil {
		ip = net.ParseIP(host)
	}
	return ip != nil && ip.IsLoopback()
}

func (g *terminalWSRegistry) closeAll(code int, reason string, wait time.Duration) (total, left int) {
	r := g.closeAllResult(code, reason, wait, nil)
	return r.Total, r.Left
}

func (g *terminalWSRegistry) closeAllResult(code int, reason string, wait time.Duration, ho *wsHandoff) (res wsCloseResult) {
	start := time.Now()
	defer func() { res.Elapsed = time.Since(start) }()
	conns, dones := g.beginClose(code, reason)
	if len(conns) == 0 {
		return wsCloseResult{}
	}
	res.Total = len(conns)
	res.Loopback, res.Remote = countPeerClasses(conns)
	for _, ws := range conns {
		go func(ws *wsServerConn) { _ = ws.sendClose(code, reason) }(ws)
	}
	if ho == nil {
		waitDonesUntil(dones, start.Add(wait))
	} else {
		res.HandedOff = g.waitRepliesOrHandOff(ho, conns, dones, start, wait)
	}
	res.Left = countOpen(dones) - res.HandedOff
	if res.Left > 0 {
		log.Printf("[terminal/ws] close %d: %d of %d sockets did not answer the close frame in %v", code, res.Left, len(conns), wait)
	}
	return res
}

func (g *terminalWSRegistry) beginClose(code int, reason string) ([]*wsServerConn, []chan struct{}) {
	g.mu.Lock()
	g.closing = true
	g.code, g.reason = code, reason
	conns := make([]*wsServerConn, 0, len(g.conns))
	dones := make([]chan struct{}, 0, len(g.conns))
	for ws, done := range g.conns {
		conns = append(conns, ws)
		dones = append(dones, done)
	}
	g.mu.Unlock()
	return conns, dones
}

func countPeerClasses(conns []*wsServerConn) (loopback, remote int) {
	for _, ws := range conns {
		if terminalWSPeerLoopback(ws) {
			loopback++
		} else {
			remote++
		}
	}
	return loopback, remote
}

func countOpen(dones []chan struct{}) int {
	n := 0
	for _, done := range dones {
		if !isClosedChan(done) {
			n++
		}
	}
	return n
}

func (g *terminalWSRegistry) waitRepliesOrHandOff(ho *wsHandoff, conns []*wsServerConn, dones []chan struct{}, start time.Time, wait time.Duration) int {
	short := terminalWSReplyWait
	if short > wait {
		short = wait
	}
	waitDonesUntil(dones, start.Add(short))
	cand, pending, restDones := classifyUnanswered(conns, dones)
	handed := 0
	if len(cand) > 0 {
		h, fallback := g.handoffUnanswered(ho, conns, dones, cand, time.Time{})
		handed += h
		restDones = append(restDones, fallback...)
	}
	if len(restDones) > 0 {
		waitDonesUntil(restDones, start.Add(wait))
	}
	if late := lateCloseFrames(conns, dones, pending); len(late) > 0 {
		h, fallback := g.handoffUnanswered(ho, conns, dones, late, start.Add(wait))
		handed += h
		waitDonesUntil(fallback, start.Add(wait))
	}
	return handed
}

func classifyUnanswered(conns []*wsServerConn, dones []chan struct{}) (cand, pending []int, restDones []chan struct{}) {
	for i, done := range dones {
		if isClosedChan(done) {
			continue
		}
		switch {
		case !wsConnHasFD(conns[i]):
			restDones = append(restDones, done)
		case conns[i].closeFrameWritten():
			cand = append(cand, i)
		default:
			pending = append(pending, i)
			restDones = append(restDones, done)
		}
	}
	return cand, pending, restDones
}

func lateCloseFrames(conns []*wsServerConn, dones []chan struct{}, pending []int) []int {
	var late []int
	for _, i := range pending {
		if !isClosedChan(dones[i]) && conns[i].closeFrameWritten() {
			late = append(late, i)
		}
	}
	return late
}
