package server

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"time"
)

var reexecLogOut io.Writer = os.Stderr

var reexecFreshActive = time.Second

type connInfo struct {
	at   time.Time
	conn net.Conn
}

type connAcceptKey struct{}

func connAcceptContext(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, connAcceptKey{}, &connInfo{at: time.Now(), conn: c})
}

func connAcceptTime(ctx context.Context) (time.Time, bool) {
	if ctx == nil {
		return time.Time{}, false
	}
	ci, ok := ctx.Value(connAcceptKey{}).(*connInfo)
	if !ok || ci == nil || ci.at.IsZero() {
		return time.Time{}, false
	}
	return ci.at, true
}

func connFromContext(ctx context.Context) net.Conn {
	if ctx == nil {
		return nil
	}
	if ci, ok := ctx.Value(connAcceptKey{}).(*connInfo); ok && ci != nil {
		return ci.conn
	}
	return nil
}

type connEntry struct{ active atomic.Int64 }

type connTracker struct {
	n     atomic.Int64
	conns sync.Map
	clock func() int64
}

func (t *connTracker) now() int64 {
	if t.clock != nil {
		return t.clock()
	}
	return time.Now().UnixNano()
}

func (t *connTracker) onState(c net.Conn, st http.ConnState) {
	if c == nil || !reflect.TypeOf(c).Comparable() {
		return
	}
	switch st {
	case http.StateNew, http.StateActive:
		v, ok := t.conns.Load(c)
		if !ok {
			v, _ = t.conns.LoadOrStore(c, &connEntry{})
		}
		if v.(*connEntry).active.Swap(t.now()) == 0 {
			t.n.Add(1)
		}
	case http.StateIdle:
		if v, ok := t.conns.Load(c); ok && v.(*connEntry).active.Swap(0) != 0 {
			t.n.Add(-1)
		}
	case http.StateHijacked, http.StateClosed:
		t.release(c)
	}
}

func (t *connTracker) release(c net.Conn) {
	if c == nil || !reflect.TypeOf(c).Comparable() {
		return
	}
	if v, ok := t.conns.LoadAndDelete(c); ok && v.(*connEntry).active.Swap(0) != 0 {
		t.n.Add(-1)
	}
}

func (t *connTracker) inflight() int64 { return t.n.Load() }

func (t *connTracker) snapshot(now time.Time, fresh time.Duration) (active, freshN int64) {
	nowNS := now.UnixNano()
	t.conns.Range(func(_, v any) bool {
		if at := v.(*connEntry).active.Load(); at != 0 {
			active++
			if nowNS-at < int64(fresh) {
				freshN++
			}
		}
		return true
	})
	return active, freshN
}

func (t *connTracker) reexecInFlightLine(now time.Time) string {
	n, f := t.snapshot(now, reexecFreshActive)
	var age string
	if reexecFreshActive%time.Second == 0 {
		age = fmt.Sprintf("%d s", reexecFreshActive/time.Second)
	} else {
		age = reexecFreshActive.String()
	}
	return fmt.Sprintf("[serve] reexec: %d http conns active at exec, %d active < %s (cut)\n", n, f, age)
}

func (t *connTracker) attach(hs *http.Server) {
	prevCtx, prevState := hs.ConnContext, hs.ConnState
	hs.ConnContext = func(ctx context.Context, c net.Conn) context.Context {
		if prevCtx != nil {
			ctx = prevCtx(ctx, c)
		}
		return connAcceptContext(ctx, c)
	}
	hs.ConnState = func(c net.Conn, st http.ConnState) {
		t.onState(c, st)
		if prevState != nil {
			prevState(c, st)
		}
	}
}
