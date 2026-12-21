package auditkeys

import (
	"os"
	"sync"
	"time"
)

const (
	backoffMin = time.Minute
	backoffMax = 60 * time.Minute
)

type Stamp struct {
	Exists  bool
	ModTime time.Time
	Size    int64
}

func Changed(path string, last Stamp) (Stamp, bool) {
	var cur Stamp
	if fi, err := os.Stat(path); err == nil {
		cur = Stamp{Exists: true, ModTime: fi.ModTime(), Size: fi.Size()}
	}
	return cur, cur.Exists != last.Exists || cur.Size != last.Size || !cur.ModTime.Equal(last.ModTime)
}

type Backoff struct {
	mu    sync.Mutex
	path  string
	now   func() time.Time
	delay time.Duration
	next  time.Time
	stamp Stamp
}

func NewBackoff(path string) *Backoff { return &Backoff{path: path, now: time.Now} }

func (b *Backoff) Ready() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if cur, changed := Changed(b.path, b.stamp); changed {
		b.stamp = cur
		b.delay, b.next = 0, time.Time{}
	}
	return !b.now().Before(b.next)
}

func (b *Backoff) Fail() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case b.delay == 0:
		b.delay = backoffMin
	case b.delay*2 > backoffMax:
		b.delay = backoffMax
	default:
		b.delay *= 2
	}
	b.next = b.now().Add(b.delay)
	b.stamp, _ = Changed(b.path, Stamp{})
	return b.delay
}

func (b *Backoff) Success() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.delay, b.next = 0, time.Time{}
	b.stamp, _ = Changed(b.path, Stamp{})
}
