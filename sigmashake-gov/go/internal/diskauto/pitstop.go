package diskauto

import (
	"context"
	"sync"
	"time"

	"github.com/sigmashakeinc/diskd/engine"
)

const (
	PitstopURL         = engine.PitstopURL
	PitstopHeldTimeout = 2 * time.Second
	PitstopCacheTTL    = 5 * time.Second
)

func PitstopHeld(ctx context.Context, url string) bool {
	ctx, cancel := context.WithTimeout(ctx, PitstopHeldTimeout)
	defer cancel()
	_, held := engine.PitstopHeld(ctx, url, true)
	return held
}

type PitstopCache struct {
	Now func() time.Time

	mu   sync.Mutex
	at   time.Time
	held bool
	set  bool
	url  string
}

func (c *PitstopCache) Held(ctx context.Context, url string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	if c.set && c.url == url && now().Sub(c.at) < PitstopCacheTTL {
		return c.held
	}
	c.held = PitstopHeld(ctx, url)
	c.at = now()
	c.set, c.url = true, url
	return c.held
}
