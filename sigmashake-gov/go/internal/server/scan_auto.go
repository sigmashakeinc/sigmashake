package server

import (
	"context"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/scanstore"
)

const (
	scanAutoFirstDelay = 10 * time.Minute
	scanAutoWorkers    = 2
)

func (r *Router) startAutoScan() func() {
	if testing.Testing() {
		return nil
	}
	return r.startAutoScanAfter(scanAutoFirstDelay)
}

func (r *Router) startAutoScanAfter(first time.Duration) func() {
	go r.autoScanLoop(r.scan.context(), first)
	return r.scan.stop
}

func (r *Router) autoScanLoop(ctx context.Context, first time.Duration) {
	defer scanRecover("background scan loop")
	wait := first
	for {
		r.scan.setNext(time.Now().Add(wait))
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		r.autoScanTick(ctx)
		wait = time.Duration(config.ScanIntervalHours()) * time.Hour
	}
}

func (r *Router) autoScanTick(ctx context.Context) {
	if !config.ScanAutoEnabled() {
		return
	}
	if !r.scan.begin() {
		return
	}
	defer r.scan.end()
	defer scanRecover("background scan")
	r.runScanJob(ctx, scanstore.SourceAuto, scanAutoWorkers)
}
