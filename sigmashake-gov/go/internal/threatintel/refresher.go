package threatintel

import (
	"context"
	"sync"
	"time"
)

const DefaultRefreshInterval = 6 * time.Hour

type refreshClient interface {
	Refresh(ctx context.Context) error
}

type RefresherConfig struct {
	Enabled  bool
	HasFeed  bool
	Interval time.Duration
}

func (c RefresherConfig) shouldRun() bool {
	return c.Enabled && c.HasFeed
}

type Refresher struct {
	cfg    RefresherConfig
	client refreshClient

	newTicker func(d time.Duration) (<-chan time.Time, func())

	onTick func(err error)

	mu      sync.Mutex
	started bool
	stop    chan struct{}
	done    chan struct{}
}

type skipErr struct{}

func (skipErr) Error() string { return "threatintel: refresh skipped (not configured)" }

var ErrSkipped error = skipErr{}

func NewRefresher(client *Client, cfg RefresherConfig) *Refresher {
	return newRefresher(client, cfg)
}

func newRefresher(client refreshClient, cfg RefresherConfig) *Refresher {
	return &Refresher{cfg: cfg, client: client}
}

func (r *Refresher) interval() time.Duration {
	if r.cfg.Interval > 0 {
		return r.cfg.Interval
	}
	return DefaultRefreshInterval
}

func (r *Refresher) Enabled() bool { return r.cfg.shouldRun() }

func (r *Refresher) Start(ctx context.Context) bool {
	if !r.cfg.shouldRun() {
		return false
	}
	r.mu.Lock()
	if r.started {
		r.mu.Unlock()
		return false
	}
	r.started = true
	r.stop = make(chan struct{})
	r.done = make(chan struct{})
	stop := r.stop
	done := r.done
	r.mu.Unlock()

	tickCh, tickStop := r.makeTicker(r.interval())

	go func() {
		defer close(done)
		defer tickStop()
		r.attempt(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-tickCh:
				r.attempt(ctx)
			}
		}
	}()
	return true
}

func (r *Refresher) RunOnce(ctx context.Context) bool {
	if !r.cfg.shouldRun() {
		if r.onTick != nil {
			r.onTick(ErrSkipped)
		}
		return false
	}
	r.attempt(ctx)
	return true
}

func (r *Refresher) attempt(ctx context.Context) {
	err := r.client.Refresh(ctx)
	if r.onTick != nil {
		r.onTick(err)
	}
}

func (r *Refresher) makeTicker(d time.Duration) (<-chan time.Time, func()) {
	if r.newTicker != nil {
		return r.newTicker(d)
	}
	t := time.NewTicker(d)
	return t.C, t.Stop
}

func (r *Refresher) Stop() {
	r.mu.Lock()
	if !r.started {
		r.mu.Unlock()
		return
	}
	stop := r.stop
	done := r.done
	r.started = false
	r.mu.Unlock()

	close(stop)
	<-done
}
