package db

import (
	"context"
	"fmt"
)

type AskApproval struct {
	ID          string
	Tool        string
	Input       string
	RuleID      string
	RuleMessage string
	Source      string
	CreatedAt   int64
}

func (d *DB) InsertAskApproval(ctx context.Context, a AskApproval) error {
	if d == nil || d.sql == nil {
		return nil
	}
	_, err := d.sql.ExecContext(ctx,
		`INSERT OR IGNORE INTO pending_approvals
		 (id, tool, input, rule_id, rule_message, prompt, decision, created_at, resolved_at, source)
		 VALUES (?, ?, ?, ?, ?, NULL, 'ask', ?, ?, ?)`,
		a.ID, a.Tool, SealSensitive(a.Input), a.RuleID, a.RuleMessage, a.CreatedAt, a.CreatedAt, a.Source,
	)
	if err != nil {
		return fmt.Errorf("db.InsertAskApproval: %w", err)
	}
	return nil
}

const AskHistoryKeep = 2000

func (d *DB) TrimAskApprovals(ctx context.Context, keep int) error {
	if d == nil || d.sql == nil || keep <= 0 {
		return nil
	}
	_, err := d.sql.ExecContext(ctx,
		`DELETE FROM pending_approvals
		 WHERE decision = 'ask' AND id NOT IN (
		   SELECT id FROM pending_approvals
		   WHERE decision = 'ask'
		   ORDER BY created_at DESC
		   LIMIT ?
		 )`,
		keep,
	)
	if err != nil {
		return fmt.Errorf("db.TrimAskApprovals: %w", err)
	}
	return nil
}
