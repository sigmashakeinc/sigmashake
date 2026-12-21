package server

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

const envReexecWSFDs = "SSG_REEXEC_WS_FDS"

var terminalWSReplyWait = 50 * time.Millisecond

var terminalWSHandoffFlushWait = 20 * time.Millisecond

var terminalWSHandoffStopWait = 500 * time.Millisecond

var terminalWSAdoptWait = 10 * time.Second

type wsHandoffItem struct {
	ws *wsServerConn
	fd int
}

type wsHandoff struct {
	reg   *terminalWSRegistry
	mu    sync.Mutex
	items []wsHandoffItem
	ended bool
}

func (h *wsHandoff) count() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.items)
}

func (h *wsHandoff) add(ws *wsServerConn, fd int) {
	h.mu.Lock()
	h.items = append(h.items, wsHandoffItem{ws: ws, fd: fd})
	h.mu.Unlock()
}

func (h *wsHandoff) envValue() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	parts := make([]string, 0, len(h.items))
	for _, it := range h.items {
		parts = append(parts, strconv.Itoa(it.fd))
	}
	return strings.Join(parts, ",")
}

func (h *wsHandoff) clearCloexec() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, it := range h.items {
		if err := wsSetFDCloexec(it.fd, false); err != nil {
			return err
		}
	}
	return nil
}

func (h *wsHandoff) restoreCloexec() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, it := range h.items {
		_ = wsSetFDCloexec(it.fd, true)
	}
}

func (h *wsHandoff) abort() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.ended {
		h.mu.Unlock()
		return
	}
	h.ended = true
	items := h.items
	h.items = nil
	h.mu.Unlock()
	for _, it := range items {
		wsCloseFD(it.fd)
		if it.ws.releaseHandoff() {
			go h.reg.finishParked(it.ws)
		}
	}
}

func (g *terminalWSRegistry) finishParked(ws *wsServerConn) {
	ws.awaitCloseReply(terminalWSRestartWait.Get())
	ws.close()
	g.remove(ws)
}

const handoffLateFloor = 25 * time.Millisecond

func (g *terminalWSRegistry) handoffUnanswered(ho *wsHandoff, conns []*wsServerConn, dones []chan struct{}, cand []int, until time.Time) (int, []chan struct{}) {
	waitSendQueues(conns, cand, handoffLimit(until, time.Now().Add(terminalWSHandoffFlushWait)))
	tk, fallback := dupAndRequestHandoff(conns, dones, cand)
	waitHandlersParked(conns, dones, tk, handoffLimit(until, time.Now().Add(terminalWSHandoffStopWait)))
	handed := 0
	for _, t := range tk {
		ok, fb := g.settleHandoff(ho, conns[t.i], dones[t.i], t.fd)
		if ok {
			handed++
		}
		if fb != nil {
			fallback = append(fallback, fb)
		}
	}
	return handed, fallback
}

func handoffLimit(until, end time.Time) time.Time {
	if until.IsZero() {
		return end
	}
	bound := until
	if floor := time.Now().Add(handoffLateFloor); bound.Before(floor) {
		bound = floor
	}
	if end.After(bound) {
		return bound
	}
	return end
}

func waitSendQueues(conns []*wsServerConn, cand []int, flushEnd time.Time) {
	for _, i := range cand {
		for time.Now().Before(flushEnd) {
			if empty, ok := wsSendQueueEmpty(conns[i]); !ok || empty {
				break
			}
			time.Sleep(time.Millisecond)
		}
	}
}

type handoffTaken struct{ i, fd int }

func dupAndRequestHandoff(conns []*wsServerConn, dones []chan struct{}, cand []int) ([]handoffTaken, []chan struct{}) {
	var tk []handoffTaken
	var fallback []chan struct{}
	for _, i := range cand {
		fd, err := wsDupFD(conns[i])
		if err != nil {
			fallback = append(fallback, dones[i])
			continue
		}
		conns[i].requestHandoff()
		tk = append(tk, handoffTaken{i, fd})
	}
	return tk, fallback
}

func waitHandlersParked(conns []*wsServerConn, dones []chan struct{}, tk []handoffTaken, stopEnd time.Time) {
	for _, t := range tk {
		for time.Now().Before(stopEnd) && !conns[t.i].handoffParked() && !isClosedChan(dones[t.i]) {
			time.Sleep(time.Millisecond)
		}
	}
}

func (g *terminalWSRegistry) settleHandoff(ho *wsHandoff, ws *wsServerConn, done chan struct{}, fd int) (bool, chan struct{}) {
	switch {
	case isClosedChan(done):
		wsCloseFD(fd)
	case ws.peerClosed.Load():
		wsCloseFD(fd)
		if ws.releaseHandoff() {
			ws.close()
			g.remove(ws)
		}
	case ws.handoffParkedClean():
		ho.add(ws, fd)
		return true, nil
	default:
		wsCloseFD(fd)
		if ws.releaseHandoff() {
			go g.finishParked(ws)
		}
		return false, done
	}
	return false, nil
}

func isClosedChan(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func waitDonesUntil(dones []chan struct{}, end time.Time) {
	t := time.NewTimer(time.Until(end))
	defer t.Stop()
	for _, d := range dones {
		select {
		case <-d:
		case <-t.C:
			return
		}
	}
}

const (
	wsHandoffNone = iota
	wsHandoffRequested
	wsHandoffParked
)

func (c *wsServerConn) requestHandoff() {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	if c.hstate == wsHandoffNone {
		c.hstate = wsHandoffRequested
	}
	c.kickLocked()
}

func (c *wsServerConn) setReadDeadline(t time.Time) {
	c.hmu.Lock()
	c.rdl = t
	if !c.kicked {
		_ = c.conn.SetReadDeadline(t)
	}
	c.hmu.Unlock()
}

func (c *wsServerConn) kickLocked() {
	if c.hstate == wsHandoffRequested && !c.midFrame && !c.kicked {
		c.kicked = true
		_ = c.conn.SetReadDeadline(time.Unix(1, 0))
	}
}

func (c *wsServerConn) beginFrame() error {
	if _, err := c.br.Peek(1); err != nil {
		return err
	}
	c.hmu.Lock()
	c.midFrame = true
	if c.kicked {
		c.kicked = false
		_ = c.conn.SetReadDeadline(c.rdl)
	}
	c.hmu.Unlock()
	return nil
}

func (c *wsServerConn) endFrame() {
	c.hmu.Lock()
	c.midFrame = false
	c.kickLocked()
	c.hmu.Unlock()
}

func (c *wsServerConn) handoffRequested() bool {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	return c.hstate != wsHandoffNone
}

func (c *wsServerConn) handoffParked() bool {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	return c.hstate == wsHandoffParked
}

func (c *wsServerConn) handoffParkedClean() bool {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	return c.hstate == wsHandoffParked && c.parkClean
}

func (c *wsServerConn) parkForHandoff() bool {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	if c.hstate == wsHandoffRequested {
		c.hstate = wsHandoffParked
		c.parkClean = !c.midFrame && c.br.Buffered() == 0
		c.skippedWait.Store(false)
		return true
	}
	return false
}

func (c *wsServerConn) releaseHandoff() (wasParked bool) {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	wasParked = c.hstate == wsHandoffParked
	c.hstate = wsHandoffNone
	if c.kicked {
		c.kicked = false
		_ = c.conn.SetReadDeadline(c.rdl)
	}
	c.parkClean = false
	return wasParked
}

func (c *wsServerConn) takeSkippedReplyWait() bool {
	return c.skippedWait.Swap(false)
}

func (c *wsServerConn) closeFrameWritten() bool {
	if !c.wmu.TryLock() {
		return false
	}
	defer c.wmu.Unlock()
	return c.closeWritten
}
