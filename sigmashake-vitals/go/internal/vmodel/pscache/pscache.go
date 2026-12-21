package pscache

import (
	"context"
	"os"
	"os/exec"
	"sync"
	"time"
)

const (
	TTL = 500 * time.Millisecond

	minBudget = 2 * time.Second
	maxBudget = 8 * time.Second
)

func Budget(last time.Duration) time.Duration {
	return clampBudget(3 * last)
}

func clampBudget(d time.Duration) time.Duration {
	if d < minBudget {
		return minBudget
	}
	if d > maxBudget {
		return maxBudget
	}
	return d
}

type ErrStale struct {
	Age time.Duration
	Err error
}

func (e *ErrStale) Error() string {
	return "ps rows are stale (" + e.Age.Round(time.Millisecond).String() + " old): " + e.Err.Error()
}

func (e *ErrStale) Unwrap() error { return e.Err }

var psArgs = []string{"-axww", "-o", "pid=,ppid=,rss=,%cpu=,comm=,args="}

type Cache struct {
	mu   sync.Mutex
	ttl  time.Duration
	run  func(ctx context.Context) ([]byte, error)
	now  func() time.Time
	at   time.Time
	rows []Row
	err  error
	ran  bool

	goodAt time.Time
	budget time.Duration
}

var Default = New()

func New() *Cache {
	return &Cache{ttl: TTL, run: runPS, now: time.Now}
}

func (c *Cache) Get() ([]Row, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.ran && now.Sub(c.at) < c.ttl && now.Sub(c.at) >= 0 {
		return c.result(now)
	}
	ctx, cancel := context.WithTimeout(context.Background(), clampBudget(c.budget))
	defer cancel()
	out, err := c.run(ctx)
	done := c.now()
	c.at = done
	c.ran = true
	if err != nil {
		c.err = err
		c.budget = clampBudget(2 * clampBudget(c.budget))
		return c.result(done)
	}
	c.rows = Parse(out)
	c.err = nil
	c.goodAt = done
	c.budget = Budget(done.Sub(now))
	return c.rows, nil
}

func (c *Cache) result(now time.Time) ([]Row, error) {
	if c.err == nil {
		return c.rows, nil
	}
	if c.goodAt.IsZero() {
		return c.rows, c.err
	}
	age := now.Sub(c.goodAt)
	if age < 0 {
		age = 0
	}
	return c.rows, &ErrStale{Age: age, Err: c.err}
}

const waitDelay = 500 * time.Millisecond

func Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.WaitDelay = waitDelay
	return cmd.Output()
}

func runPS(ctx context.Context) ([]byte, error) {
	return Output(ctx, "ps", psArgs...)
}
