package launcher

import (
	"errors"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	entryURI     = "application://sigmashake-desktop.desktop"
	entryPath    = dbus.ObjectPath("/com/canonical/unity/launcherentry/sigmashake_desktop")
	updateSignal = "com.canonical.Unity.LauncherEntry.Update"

	connectTimeout = 2 * time.Second
	maxCount       = 999
)

type emitter interface {
	Emit(path dbus.ObjectPath, name string, values ...interface{}) error
	Close() error
}

var connect = func() (emitter, error) {
	type result struct {
		conn *dbus.Conn
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		c, err := dbus.ConnectSessionBus()
		ch <- result{c, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		return r.conn, nil
	case <-time.After(connectTimeout):
		go func() {
			if r := <-ch; r.conn != nil {
				_ = r.conn.Close()
			}
		}()
		return nil, errors.New("session bus connect timed out")
	}
}

type Badge struct {
	log  func(string)
	conn emitter
	last int

	mu     sync.Mutex
	failed bool
	sent   bool
}

func New(log func(string)) *Badge { return &Badge{log: log} }

func (b *Badge) Set(n int) {
	if n < 0 {
		n = 0
	}
	if n > maxCount {
		n = maxCount
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.setLocked(n)
}

func (b *Badge) setLocked(n int) {
	if b.sent && b.last == n {
		return
	}
	if !b.ensureConnLocked() {
		return
	}
	props := map[string]dbus.Variant{
		"count":         dbus.MakeVariant(int64(n)),
		"count-visible": dbus.MakeVariant(n > 0),
	}
	if err := b.conn.Emit(entryPath, updateSignal, entryURI, props); err != nil {
		b.logf("launcher badge: emit failed: " + err.Error())
		_ = b.conn.Close()
		b.conn = nil
		return
	}
	b.last, b.sent = n, true
}

func (b *Badge) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sent && b.last != 0 {
		b.setLocked(0)
	}
	if b.conn != nil {
		_ = b.conn.Close()
		b.conn = nil
	}
}

func (b *Badge) ensureConnLocked() bool {
	if b.conn != nil {
		return true
	}
	if b.failed {
		return false
	}
	c, err := connect()
	if err != nil {
		b.failed = true
		b.logf("launcher badge: no session bus, so no dock badge: " + err.Error())
		return false
	}
	b.conn = c
	return true
}

func (b *Badge) logf(s string) {
	if b.log != nil {
		b.log(s)
	}
}
