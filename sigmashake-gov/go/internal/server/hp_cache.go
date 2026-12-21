package server

import (
	"sync"
	"time"
)

const (
	hpCacheTTL = 15 * time.Second
	hpCacheMax = 4
	hpStaleMax = 5 * time.Minute
)

var hpCacheNow = time.Now

type hpCacheEntry struct {
	key  string
	at   time.Time
	snap hpResponse
}

type hpCacheFlight struct {
	done   chan struct{}
	snap   hpResponse
	failed bool
}

type hpSnapCache struct {
	mu      sync.Mutex
	entries []hpCacheEntry
	flights map[string]*hpCacheFlight
	gen     uint64
	builds  int
	hits    int
	stales  int
}

func (c *hpSnapCache) do(key string, build func() hpResponse) hpResponse {
	return c.doSWR(key, build, nil)
}

func (c *hpSnapCache) doSWR(key string, build func() hpResponse, spawn func(func()) bool) hpResponse {
	c.mu.Lock()
	entry, found := c.newestLocked(key)
	age := hpCacheNow().Sub(entry.at)
	if found && age < hpCacheTTL {
		c.hits++
		c.mu.Unlock()
		return entry.snap
	}
	f, running := c.flights[key]
	if found && spawn != nil && age < hpStaleMax {
		if !running {
			c.spawnRefreshLocked(key, build, spawn)
		}
		c.stales++
		c.mu.Unlock()
		return entry.snap
	}
	if running {
		c.mu.Unlock()
		<-f.done
		if f.failed {
			return c.doSWR(key, build, spawn)
		}
		return f.snap
	}
	f, gen := c.startFlightLocked(key)
	c.mu.Unlock()
	return c.run(key, f, gen, build)
}

func (c *hpSnapCache) newestLocked(key string) (hpCacheEntry, bool) {
	for i := len(c.entries) - 1; i >= 0; i-- {
		if c.entries[i].key == key {
			return c.entries[i], true
		}
	}
	return hpCacheEntry{}, false
}

func (c *hpSnapCache) spawnRefreshLocked(key string, build func() hpResponse, spawn func(func()) bool) {
	f := &hpCacheFlight{done: make(chan struct{})}
	if c.flights == nil {
		c.flights = map[string]*hpCacheFlight{}
	}
	gen := c.gen
	if spawn(func() { c.run(key, f, gen, build) }) {
		c.flights[key] = f
		c.builds++
	}
}

func (c *hpSnapCache) startFlightLocked(key string) (*hpCacheFlight, uint64) {
	if c.flights == nil {
		c.flights = map[string]*hpCacheFlight{}
	}
	f := &hpCacheFlight{done: make(chan struct{})}
	c.flights[key] = f
	c.builds++
	return f, c.gen
}

func (c *hpSnapCache) run(key string, f *hpCacheFlight, gen uint64, build func() hpResponse) hpResponse {
	var snap hpResponse
	finished := false
	defer func() {
		c.mu.Lock()
		f.snap = snap
		f.failed = !finished
		delete(c.flights, key)
		if finished && gen == c.gen {
			c.store(key, snap)
		}
		c.mu.Unlock()
		close(f.done)
	}()
	snap = build()
	finished = true
	return snap
}

func (c *hpSnapCache) store(key string, snap hpResponse) {
	kept := c.entries[:0]
	for _, e := range c.entries {
		if e.key != key {
			kept = append(kept, e)
		}
	}
	c.entries = append(kept, hpCacheEntry{key: key, at: hpCacheNow(), snap: snap})
	if len(c.entries) > hpCacheMax {
		c.entries = c.entries[len(c.entries)-hpCacheMax:]
	}
}

func (c *hpSnapCache) peek(key string) (hpResponse, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := len(c.entries) - 1; i >= 0; i-- {
		if c.entries[i].key == key {
			return c.entries[i].snap, true
		}
	}
	return hpResponse{}, false
}

func (c *hpSnapCache) invalidate() {
	c.mu.Lock()
	c.entries = nil
	c.gen++
	c.mu.Unlock()
}
