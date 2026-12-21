package server

import (
	"log"
	"sync"
	"time"
)

const (
	routeSnapTTL       = 15 * time.Second
	routeSnapMaxKeys   = 32
	routeSnapFPSoftAge = 60 * time.Second
	routeSnapFPHardAge = 3 * time.Minute
)

type routeSnapEntry struct {
	at         time.Time
	val        any
	fp         *fpReadSet
	gen        uint64
	mu         sync.Mutex
	ok         bool
	refreshing bool
}

type routeSnapCache struct {
	mu      sync.Mutex
	entries map[string]*routeSnapEntry
	now     func() time.Time
	spawn   func(func())
}

func (c *routeSnapCache) invalidate() {
	c.mu.Lock()
	c.entries = nil
	c.mu.Unlock()
}

func (c *routeSnapCache) entryFor(key string) *routeSnapEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	if e == nil {
		if c.entries == nil || len(c.entries) >= routeSnapMaxKeys {
			c.entries = map[string]*routeSnapEntry{}
		}
		e = &routeSnapEntry{}
		c.entries[key] = e
	}
	return e
}

func (c *routeSnapCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func routeSnapDo[T any](c *routeSnapCache, key string, build func() (T, bool)) T {
	e := c.entryFor(key)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ok && c.clock().Sub(e.at) < routeSnapTTL {
		return e.val.(T)
	}
	v, ok := build()
	if ok {
		e.ok, e.at, e.val = true, c.clock(), v
	} else {
		e.ok = false
	}
	return v
}

func routeSnapDoFP[T any](c *routeSnapCache, key string, build func() (T, bool)) T {
	e := c.entryFor(key)
	e.mu.Lock()
	if v, run, ok := routeSnapServe(c, e, build); ok {
		e.mu.Unlock()
		c.start(run)
		return v
	}
	defer e.mu.Unlock()
	e.gen++
	var v T
	var ok bool
	fp := fpRecord(func() { v, ok = build() })
	if ok {
		e.ok, e.at, e.val, e.fp = true, c.clock(), v, fp
	} else {
		e.ok, e.fp = false, nil
	}
	return v
}

func routeSnapServe[T any](c *routeSnapCache, e *routeSnapEntry, build func() (T, bool)) (v T, refresh func(), ok bool) {
	if !e.ok || e.fp.changed() {
		return v, nil, false
	}
	age := c.clock().Sub(e.at)
	if age >= routeSnapFPHardAge {
		return v, nil, false
	}
	if age >= routeSnapFPSoftAge && !e.refreshing {
		e.refreshing = true
		gen := e.gen
		refresh = func() { routeSnapRefresh(c, e, gen, build) }
	}
	return e.val.(T), refresh, true
}

func (c *routeSnapCache) start(refresh func()) {
	switch {
	case refresh == nil:
	case c.spawn != nil:
		c.spawn(refresh)
	default:
		go refresh()
	}
}

func routeSnapRefresh[T any](c *routeSnapCache, e *routeSnapEntry, gen uint64, build func() (T, bool)) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[route-cache] background refresh panicked, the old result stays: %v", rec)
			e.mu.Lock()
			e.refreshing = false
			e.mu.Unlock()
		}
	}()
	var v T
	var ok bool
	fp := fpRecord(func() { v, ok = build() })
	e.mu.Lock()
	defer e.mu.Unlock()
	e.refreshing = false
	if ok && e.gen == gen {
		e.ok, e.at, e.val, e.fp = true, c.clock(), v, fp
	}
}
