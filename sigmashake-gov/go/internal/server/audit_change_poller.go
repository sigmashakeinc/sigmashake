package server

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

const auditBurstBatchMax = evalModeBurstBatchMax

const auditChangeInterval = time.Second

const auditChangeQueryTimeout = 2 * time.Second

type auditChangePoller struct {
	hub            *SSEHub
	maxRowID       func(ctx context.Context) (int64, error)
	newBursts      func(ctx context.Context, after, upto int64) []statsEvalBurst
	onChange       func()
	pendingChanged func() bool
	interval       time.Duration
	stopCh         chan struct{}
	stopOnce       sync.Once
	wg             sync.WaitGroup
	ctx            context.Context
	cancel         context.CancelFunc
	ready          chan struct{}
	seedNudges     atomic.Int64

	last int64
}

func newAuditChangePoller(hub *SSEHub, maxRowID func(ctx context.Context) (int64, error), interval time.Duration) *auditChangePoller {
	ctx, cancel := context.WithCancel(context.Background())
	return &auditChangePoller{
		hub: hub, maxRowID: maxRowID, interval: interval, stopCh: make(chan struct{}),
		ctx: ctx, cancel: cancel, ready: make(chan struct{}),
	}
}

func routerAuditMaxRowID(r *Router) func(ctx context.Context) (int64, error) {
	var last atomic.Int64
	return func(ctx context.Context) (int64, error) {
		if r == nil || r.db == nil || r.db.SQLDB() == nil {
			return 0, nil
		}
		var m int64
		err := r.db.ReadSQL().QueryRowContext(ctx, `SELECT COALESCE(MAX(rowid), 0) FROM audit_log`).Scan(&m)
		if err == nil && last.Swap(m) != m {
			snapshotsFor(r.db.SQLDB()).invalidate()
		}
		return m, err
	}
}

func routerAuditNewBursts(r *Router) func(ctx context.Context, after, upto int64) []statsEvalBurst {
	return func(ctx context.Context, after, upto int64) []statsEvalBurst {
		if r == nil || r.db == nil {
			return nil
		}
		return auditBurstsBetween(ctx, r.db.ReadSQL(), after, upto, auditBurstBatchMax)
	}
}

func auditBurstsBetween(ctx context.Context, sqlDB *sql.DB, after, upto int64, limit int) []statsEvalBurst {
	if sqlDB == nil || upto <= after || limit <= 0 {
		return nil
	}
	rows := statsScanGraphRows(ctx, sqlDB, statsGraphSelect+`
	 WHERE a.rowid > ? AND a.rowid <= ? AND a.tool != '__session'
	 ORDER BY a.rowid DESC LIMIT ?`, after, upto, limit)
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	bursts, _ := statsGraphRowsToActivity(rows)
	return bursts
}

func (p *auditChangePoller) Start() {
	p.wg.Add(1)
	go p.loop()
}

func (p *auditChangePoller) Stop() {
	p.stopOnce.Do(func() {
		close(p.stopCh)
		p.cancel()
	})
	p.wg.Wait()
}

func (p *auditChangePoller) seed() bool {
	select {
	case <-p.stopCh:
		return false
	default:
	}
	ctx, cancel := context.WithTimeout(p.ctx, auditChangeQueryTimeout)
	defer cancel()
	m, err := p.maxRowID(ctx)
	if err != nil {
		if p.ctx.Err() == nil {
			auditSeedFailLog.Do(func() {
				fmt.Fprintf(os.Stderr, "server: audit-change poller baseline failed: %v (retrying at each tick)\n", err)
			})
		}
		return false
	}
	p.last = m
	if p.hub != nil && p.hub.ClientCount() > 0 {
		p.seedNudges.Add(1)
		p.broadcastChange()
	}
	close(p.ready)
	return true
}

var auditSeedFailLog sync.Once

func (p *auditChangePoller) broadcastChange() {
	if p.onChange != nil {
		p.onChange()
	}
	p.hub.Broadcast("activity-updated", nil)
	p.hub.Broadcast("counters-updated", nil)
}

func (p *auditChangePoller) broadcastPending() {
	if p.pendingChanged != nil && p.pendingChanged() {
		p.hub.Broadcast("pending-changed", nil)
	}
}

func (p *auditChangePoller) loop() {
	defer p.wg.Done()
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	seeded := p.seed()
	for {
		select {
		case <-p.stopCh:
			return
		case <-ticker.C:
			if !seeded {
				seeded = p.seed()
				p.broadcastPending()
				continue
			}
			p.tick()
		}
	}
}

func (p *auditChangePoller) tick() {
	defer p.broadcastPending()
	ctx, cancel := context.WithTimeout(p.ctx, auditChangeQueryTimeout)
	defer cancel()
	cur, err := p.maxRowID(ctx)
	if err != nil {
		return
	}
	switch {
	case cur > p.last:
		prev := p.last
		p.last = cur
		if p.newBursts != nil {
			if bursts := p.newBursts(ctx, prev, cur); len(bursts) > 0 {
				p.hub.Broadcast("eval-burst", map[string]any{"bursts": bursts})
			}
		}
		p.broadcastChange()
	case cur < p.last:
		p.last = cur
	}
}
