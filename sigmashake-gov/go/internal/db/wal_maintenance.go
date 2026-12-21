package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync"
	"time"
)

var walMaintainEvery = 15 * time.Second

var walMaintainMaxBytes int64 = 64 << 20

var walMaintainBusyMS = 50

const walMaintainRunTimeout = 5 * time.Second

var walFailLog sync.Once

func (d *DB) EnsureWALMaintenanceAsync() {
	if d.ro || d.sql == nil {
		return
	}
	walFile := dsnFilePath(d.path)
	if walFile == "" || walFile == ":memory:" {
		return
	}
	d.walMu.Lock()
	defer d.walMu.Unlock()
	if d.walDone != nil || d.walClosed {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	d.walDone, d.walCancel = done, cancel
	go d.runWALMaintenance(ctx, done, walFile)
}

func (d *DB) runWALMaintenance(ctx context.Context, done chan struct{}, walFile string) {
	defer close(done)
	h, closeH := d.buildHandle()
	defer closeH()
	t := time.NewTicker(walMaintainEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.walTick(ctx, h, walFile+"-wal")
		}
	}
}

func (d *DB) walTick(ctx context.Context, h *sql.DB, walPath string) {
	truncated, err := walMaintainOnce(ctx, h, walPath)
	switch {
	case err != nil && ctx.Err() == nil:
		walFailLog.Do(func() {
			fmt.Fprintf(os.Stderr, "ssg: WAL checkpoint failed: %v (retrying at each tick)\n", err)
		})
	case truncated:
		d.walTruncates.Add(1)
	}
}

func (d *DB) stopWALMaintenance() {
	d.walMu.Lock()
	d.walClosed = true
	done, cancel := d.walDone, d.walCancel
	d.walMu.Unlock()
	if done == nil {
		return
	}
	cancel()
	<-done
}

func walMaintainOnce(ctx context.Context, h *sql.DB, walPath string) (bool, error) {
	fi, err := os.Stat(walPath)
	if err != nil || fi.Size() < walMaintainMaxBytes {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, walMaintainRunTimeout)
	defer cancel()
	conn, err := h.Conn(ctx)
	if err != nil {
		return false, fmt.Errorf("db.walMaintain conn: %w", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout=%d", walMaintainBusyMS)); err != nil {
		return false, fmt.Errorf("db.walMaintain busy_timeout: %w", err)
	}
	var busy, logFrames, ckptFrames int
	if err := conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &logFrames, &ckptFrames); err != nil && !isBusyErr(err) {
		return false, fmt.Errorf("db.walMaintain passive checkpoint: %w", err)
	}
	if err := conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &ckptFrames); err != nil {
		if isBusyErr(err) {
			return false, nil
		}
		return false, fmt.Errorf("db.walMaintain checkpoint: %w", err)
	}
	if busy != 0 {
		return false, nil
	}
	return true, nil
}
