package configguard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
)

type dbAuditSink struct {
	db *db.DB
}

func newDBAuditSink(database *db.DB) *dbAuditSink { return &dbAuditSink{db: database} }

const (
	auditTool     = "ConfigGuard"
	auditRuleID   = "config-integrity"
	auditDecision = "log"
)

type configGuardInput struct {
	Path     string `json:"path"`
	OldHash  string `json:"old_hash"`
	NewHash  string `json:"new_hash"`
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Action   string `json:"action,omitempty"`
}

func (s *dbAuditSink) logConfigGuard(ctx context.Context, path, oldHash, newHash string, dk DriftKind, sev Severity) {
	s.write(ctx, configGuardInput{
		Path:     path,
		OldHash:  shortHash(oldHash),
		NewHash:  shortHash(newHash),
		Kind:     string(dk),
		Severity: string(sev),
	})
}

func (s *dbAuditSink) logAction(ctx context.Context, action, path, oldHash, newHash string) {
	s.write(ctx, configGuardInput{
		Path:     path,
		OldHash:  shortHash(oldHash),
		NewHash:  shortHash(newHash),
		Kind:     action,
		Severity: "info",
		Action:   action,
	})
}

func (s *dbAuditSink) write(ctx context.Context, in configGuardInput) {
	if s == nil || s.db == nil {
		return
	}
	payload, err := json.Marshal(in)
	if err != nil {
		return
	}
	ruleID := auditRuleID
	source := "configguard"
	_ = s.db.LogAudit(ctx, db.AuditEntry{
		ID:        newEventID(),
		Tool:      auditTool,
		Input:     string(payload),
		RuleID:    &ruleID,
		Decision:  auditDecision,
		Timestamp: time.Now().Unix(),
		Source:    &source,
	})
}

func newEventID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "cg-" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return hex.EncodeToString(b[0:4]) + "-" + hex.EncodeToString(b[4:6]) + "-" +
		hex.EncodeToString(b[6:8]) + "-" + hex.EncodeToString(b[8:10]) + "-" +
		hex.EncodeToString(b[10:16])
}

func shortHash(h string) string {
	if len(h) <= 12 {
		return h
	}
	return h[:12]
}
