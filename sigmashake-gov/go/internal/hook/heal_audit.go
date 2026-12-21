package hook

import (
	"context"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const healSupersededSource = "daemon-superseded"

var healAuditWait = 250 * time.Millisecond

func supersedeForeignAudit(opts EvalOptions, req *wire.Request, first *wire.EvalResult, since int64) {
	supersedeForeignAuditUntil(opts, req, first, since, time.Time{})
}

func supersedeWait(hard time.Time) time.Duration {
	if hard.IsZero() {
		return daemonTimeout
	}
	return min(daemonTimeout, max(time.Until(hard), healAuditWait))
}

func supersedeForeignAuditUntil(opts EvalOptions, req *wire.Request, first *wire.EvalResult, since int64, hard time.Time) {
	_ = supersedeForeignAuditFor(opts, req, first, since, supersedeWait(hard))
}

var healMarkInflight sync.WaitGroup

func waitHealMarks() { healMarkInflight.Wait() }

var closedChan = func() <-chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}()

func supersedeForeignAuditFor(opts EvalOptions, req *wire.Request, first *wire.EvalResult, since int64, wait time.Duration) <-chan struct{} {
	switch first.Decision {
	case wire.Allow, wire.Log, wire.Shadow:
	default:
		return closedChan
	}
	if first.DurationNs <= 0 {
		logv(opts, "heal: the first verdict has no duration, so both audit rows stay")
		return closedChan
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	key := auditMarkKey{
		tool:       req.Tool,
		session:    req.SessionID,
		decision:   first.Decision,
		ruleID:     first.RuleID,
		durationNs: first.DurationNs,
	}
	done := make(chan struct{})
	healMarkInflight.Add(1)
	go func() {
		defer healMarkInflight.Done()
		defer close(done)
		markForeignAuditRow(ctx, opts, key, since)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		logv(opts, "heal: the audit mark did not end in %v; both rows stay as they are", wait)
	}
	return done
}

type auditMarkKey struct {
	tool, session, decision, ruleID string
	durationNs                      int64
}

func markForeignAuditRow(ctx context.Context, opts EvalOptions, key auditMarkKey, since int64) {
	database, err := db.OpenContext(ctx, config.DBPath())
	if err != nil {
		logv(opts, "heal: audit database open: %v", err)
		return
	}
	defer func() { _ = database.Close() }()

	const supersede = `UPDATE audit_log SET source = ? WHERE id = (
		SELECT id FROM audit_log
		WHERE source = 'daemon' AND tool = ? AND decision = ? AND duration_ns = ?
		  AND COALESCE(rule_id, '') = ? AND COALESCE(session_id, '') = ? AND timestamp >= ?
		ORDER BY rowid LIMIT 1)`
	deadline := time.Now().Add(healAuditWait)
	for {
		res, err := database.SQLDB().ExecContext(ctx, supersede, healSupersededSource,
			key.tool, key.decision, key.durationNs, key.ruleID, key.session, since)
		if err != nil {
			logv(opts, "heal: mark the audit row of the foreign daemon: %v", err)
			return
		}
		if n, _ := res.RowsAffected(); n > 0 {
			logv(opts, "heal: the audit row of the foreign daemon is now %q", healSupersededSource)
			return
		}
		if !time.Now().Before(deadline) {
			logv(opts, "heal: no audit row of the foreign daemon found; both rows stay")
			return
		}
		time.Sleep(autostartPoll)
	}
}
