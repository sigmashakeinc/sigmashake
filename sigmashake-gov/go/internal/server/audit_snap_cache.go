package server

import (
	"sync"
	"time"
)

const (
	auditSnapTTL     = 3 * time.Second
	auditSnapMaxKeys = 64
)

var auditSnapNow = time.Now

type auditSnapEntry struct {
	mu  sync.Mutex
	ok  bool
	at  time.Time
	gen uint64
	val any
}

type auditSnapCache struct {
	mu       sync.Mutex
	ttl      time.Duration
	gen      uint64
	entries  map[string]*auditSnapEntry
	sinceVal int64
}

func (c *auditSnapCache) enable() {
	c.mu.Lock()
	c.ttl = auditSnapTTL
	c.mu.Unlock()
}

func (c *auditSnapCache) invalidate() {
	c.mu.Lock()
	c.gen++
	c.mu.Unlock()
}

func (c *auditSnapCache) stableSince(sec int64) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d := sec - c.sinceVal; c.sinceVal != 0 && d >= -1 && d <= 1 {
		return c.sinceVal
	}
	c.sinceVal = sec
	return sec
}

func auditSnapDo[T any](c *auditSnapCache, key string, strict bool, build func() (T, bool)) T {
	c.mu.Lock()
	ttl := c.ttl
	if ttl <= 0 {
		c.mu.Unlock()
		v, _ := build()
		return v
	}
	e := c.entries[key]
	if e == nil {
		if c.entries == nil || len(c.entries) >= auditSnapMaxKeys {
			c.entries = map[string]*auditSnapEntry{}
		}
		e = &auditSnapEntry{}
		c.entries[key] = e
	}
	c.mu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	c.mu.Lock()
	gen := c.gen
	c.mu.Unlock()
	if e.ok && auditSnapNow().Sub(e.at) < ttl && (!strict || e.gen == gen) {
		return e.val.(T)
	}
	v, ok := build()
	if ok {
		e.ok, e.at, e.gen, e.val = true, auditSnapNow(), gen, v
	} else {
		e.ok = false
	}
	return v
}
