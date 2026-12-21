package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/errlog"
)

const auditSealBatch = 128

var (
	auditSealYield    = 5 * time.Millisecond
	auditSealTick     = 2 * time.Second
	auditSealLogEvery = time.Hour
)

type auditSealer struct {
	db    *db.DB
	ready <-chan struct{}
	done  chan struct{}

	tipMissing bool
	lastTip    time.Time
	lastWarn   time.Time
	lastFail   time.Time
}

func startAuditSealer(ctx context.Context, database *db.DB, ready <-chan struct{}) *auditSealer {
	s := &auditSealer{db: database, ready: ready, done: make(chan struct{})}
	go s.run(ctx)
	return s
}

func (s *auditSealer) run(ctx context.Context) {
	defer close(s.done)
	select {
	case <-ctx.Done():
		return
	case <-s.ready:
	}
	t := time.NewTicker(auditSealTick)
	defer t.Stop()
	for {
		s.drain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *auditSealer) drain(ctx context.Context) {
	for ctx.Err() == nil {
		n, err := s.db.SealPending(ctx, auditSealBatch)
		s.note(ctx, err)
		if err != nil || n < auditSealBatch {
			return
		}
		y := time.NewTimer(auditSealYield)
		select {
		case <-ctx.Done():
			y.Stop()
			return
		case <-y.C:
		}
	}
}

func due(last *time.Time) bool {
	if now := time.Now(); last.IsZero() || now.Sub(*last) >= auditSealLogEvery {
		*last = now
		return true
	}
	return false
}

func (s *auditSealer) note(ctx context.Context, err error) {
	switch {
	case ctx.Err() != nil:
	case errors.Is(err, db.ErrChainTipMissing):
		if !s.tipMissing {
			s.tipMissing = true
			s.lastTip = time.Time{}
			s.writeTipAlert(ctx)
		}
		if due(&s.lastTip) {
			errlog.Error("audit", "audit_chain_tip_missing")
		}
	case err == nil, errors.Is(err, db.ErrAuditKeyUnavailable), db.IsAuditChainRace(err):
		s.tipMissing = false
		if errors.Is(err, db.ErrAuditKeyUnavailable) && due(&s.lastWarn) {
			errlog.Warn("audit", "audit_seal_key_unavailable")
		}
	case errors.Is(err, db.ErrScrubPending), errors.Is(err, db.ErrNoSigner):
	default:
		if due(&s.lastFail) {
			errlog.Error("audit", "audit_seal_failed", "err", err.Error())
		}
	}
}

func randomAlertID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "alert-" + time.Now().Format("20060102T150405.000000000")
	}
	return hex.EncodeToString(b[:])
}

func (s *auditSealer) writeTipAlert(ctx context.Context) {
	raw, _ := json.Marshal(map[string]string{"event": "audit_chain_tip_missing"})
	zero := int64(0)
	source, client := "daemon", "ssg-audit"
	err := s.db.LogAudit(ctx, db.AuditEntry{
		ID: randomAlertID(), Tool: "ssg.alert", Input: string(raw), Decision: "log",
		Timestamp: time.Now().Unix(), DurationNS: &zero, RulesEvaluated: &zero,
		Source: &source, Client: &client,
	})
	if err != nil && ctx.Err() == nil {
		errlog.Error("audit", "audit_chain_tip_alert_failed", "err", err.Error())
	}
}
