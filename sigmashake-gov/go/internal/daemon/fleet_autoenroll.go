package daemon

import (
	"context"
	"math/rand"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/fleetmanage"
)

type FleetAutoEnrollFunc func(ctx context.Context) (retry bool)

var (
	fleetEnrollBackoffBase = 30 * time.Second
	fleetEnrollBackoffCap  = time.Hour
	fleetPublisherRecheck  = 30 * time.Second
	fleetEnrollStartJitter = 15 * time.Second
	fleetPublisherDebounce time.Duration
	fleetPublisherPoll     time.Duration

	fleetEnrollSleepFn = fleetEnrollSleep
	fleetEnrollRandFn  = rand.Int63n
)

func fleetEnrollSleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func fleetEnrollBackoff(attempt int) time.Duration {
	d := fleetEnrollBackoffBase
	for i := 0; i < attempt && d < fleetEnrollBackoffCap; i++ {
		d *= 2
	}
	if d > fleetEnrollBackoffCap {
		d = fleetEnrollBackoffCap
	}
	half := d / 2
	if half <= 0 {
		return d
	}
	return half + time.Duration(fleetEnrollRandFn(int64(half)))
}

func (d *Daemon) startFleetAutoEnroll() {
	if d.fleetEnrollFn == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	d.fleetEnrollMu.Lock()
	d.fleetEnrollCancel, d.fleetEnrollDone = cancel, done
	d.fleetEnrollMu.Unlock()
	sleepFn, jitter, recheck := fleetEnrollSleepFn, fleetEnrollStartJitter, fleetPublisherRecheck
	go func() {
		defer close(done)
		d.runFleetAutoEnrollWith(ctx, sleepFn, jitter, recheck)
	}()
}

func (d *Daemon) cancelFleetAutoEnroll() {
	d.fleetEnrollMu.Lock()
	cancel := d.fleetEnrollCancel
	d.fleetEnrollMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (d *Daemon) waitFleetAutoEnroll() {
	d.fleetEnrollMu.Lock()
	cancel, done := d.fleetEnrollCancel, d.fleetEnrollDone
	d.fleetEnrollCancel, d.fleetEnrollDone = nil, nil
	d.fleetEnrollMu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	timer := time.NewTimer(fleetHBStopWait())
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		fleetHBLogf("warn: the auto-enroll step did not end in time. The teardown goes on")
	}
}

func (d *Daemon) runFleetAutoEnroll(ctx context.Context) {
	d.runFleetAutoEnrollWith(ctx, fleetEnrollSleepFn, fleetEnrollStartJitter, fleetPublisherRecheck)
}

func (d *Daemon) runFleetAutoEnrollWith(ctx context.Context, sleepFn func(context.Context, time.Duration) bool, jitter, recheck time.Duration) {
	if jitter > 0 {
		if !sleepFn(ctx, time.Duration(fleetEnrollRandFn(int64(jitter)))) {
			return
		}
	}
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return
		}
		if !d.fleetAutoEnrollTry(ctx) {
			break
		}
		wait := fleetEnrollBackoff(attempt)
		fleetHBLogf("info: fleet auto-enroll will try again in %v", wait.Round(time.Second))
		if !sleepFn(ctx, wait) {
			return
		}
	}
	for {
		d.syncFleetPublisher(ctx)
		if !sleepFn(ctx, recheck) {
			return
		}
	}
}

func (d *Daemon) fleetAutoEnrollTry(ctx context.Context) (retry bool) {
	defer func() {
		if r := recover(); r != nil {
			fleetHBLogf("error: recovered panic in fleet auto-enroll: %v", r)
			retry = true
		}
	}()
	return d.fleetEnrollFn(ctx)
}

func (d *Daemon) syncFleetPublisher(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	cfg, err := fleetmanage.ReadFleetConfig(fleetmanage.DefaultStateDir())
	if err != nil {
		return
	}
	active := cfg.PublisherActive()
	d.fleetPubMu.Lock()
	running := d.fleetPubStop != nil
	same := running && active && fleetPublisherSameConfig(d.fleetPubCfg, *cfg.Publisher)
	d.fleetPubMu.Unlock()
	switch {
	case running && !active:
		d.stopFleetPublisher()
		fleetHBLogf("info: the publisher setting of fleet.json is removed or disabled. The publisher stopped")
	case active && !same:
		d.startFleetPublisher()
	}
}

func fleetPublisherSameConfig(a, b fleetmanage.PublisherConfig) bool {
	if a.RulesetID != b.RulesetID || len(a.Sources) != len(b.Sources) {
		return false
	}
	for i := range a.Sources {
		if a.Sources[i] != b.Sources[i] {
			return false
		}
	}
	return true
}
