package hook

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
)

func fallbackUntil(evalStart time.Time) time.Time {
	until := time.Now().Add(daemonTimeout)
	if evalStart.IsZero() {
		return until
	}
	if end := evalStart.Add(daemonRecoveryWindow - healAuditWait); end.Before(until) {
		return end
	}
	return until
}

func fallbackContext(evalStart time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadline(context.Background(), fallbackUntil(evalStart))
}

func fallbackStep[T any](ctx context.Context, fn func() T) (v T, done bool) {
	if ctx.Err() != nil {
		return v, false
	}
	ch := make(chan T, 1)
	go func() { ch <- fn() }()
	select {
	case v = <-ch:
		return v, true
	case <-ctx.Done():
		return v, false
	}
}

var fallbackDBOpen = db.OpenContext

func openBounded(ctx context.Context, path string) (*db.DB, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("database open skipped: %w", err)
	}
	type opened struct {
		d   *db.DB
		err error
	}
	var mu sync.Mutex
	gaveUp := false
	ch := make(chan opened, 1)
	go func() {
		d, err := fallbackDBOpen(ctx, path)
		mu.Lock()
		defer mu.Unlock()
		if gaveUp {
			if d != nil {
				_ = d.Close()
			}
			return
		}
		ch <- opened{d, err}
	}()
	select {
	case r := <-ch:
		return r.d, r.err
	case <-ctx.Done():
		mu.Lock()
		gaveUp = true
		select {
		case r := <-ch:
			if r.d != nil {
				go func() { _ = r.d.Close() }()
			}
		default:
		}
		mu.Unlock()
		return nil, fmt.Errorf("database open did not end in time: %w", ctx.Err())
	}
}

func releaseBounded(ctx context.Context, database *db.DB) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		if ctx.Err() == nil {
			_ = database.RotateAuditLog(ctx)
		}
		_ = database.Close()
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func closeBounded(ctx context.Context, database *db.DB) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = database.Close()
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}
