package db

import (
	"context"
	"database/sql"
	"fmt"
)

type AuditRow struct {
	ID         string  `json:"id"`
	Tool       string  `json:"tool"`
	Input      string  `json:"input"`
	RuleID     *string `json:"rule_id"`
	Decision   string  `json:"decision"`
	Timestamp  int64   `json:"timestamp"`
	DurationNS *int64  `json:"duration_ns"`
	Source     *string `json:"source"`
	Client     *string `json:"client"`
	SessionID  *string `json:"session_id"`
}

const auditSelectColumns = `id, tool, input, rule_id, decision, timestamp,
	duration_ns, source, client, session_id`

func scanAuditRow(s interface{ Scan(...any) error }) (AuditRow, error) {
	var r AuditRow
	err := s.Scan(&r.ID, &r.Tool, &r.Input, &r.RuleID, &r.Decision, &r.Timestamp,
		&r.DurationNS, &r.Source, &r.Client, &r.SessionID)
	return r, err
}

func (d *DB) QueryAuditRecent(ctx context.Context, limit int) ([]AuditRow, error) {
	if limit < 1 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := d.sql.QueryContext(ctx,
		`SELECT `+auditSelectColumns+`
		 FROM audit_log ORDER BY timestamp DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("db.QueryAuditRecent: %w", err)
	}
	defer rows.Close()

	out := make([]AuditRow, 0, limit)
	for rows.Next() {
		r, err := scanAuditRow(rows)
		if err != nil {
			return nil, fmt.Errorf("db.QueryAuditRecent scan: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db.QueryAuditRecent rows: %w", err)
	}
	return out, nil
}

func (d *DB) QueryAuditByID(ctx context.Context, id string) (*AuditRow, error) {
	row := d.sql.QueryRowContext(ctx,
		`SELECT `+auditSelectColumns+` FROM audit_log WHERE id = ?`, id)
	r, err := scanAuditRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("db.QueryAuditByID: %w", err)
	}
	return &r, nil
}

type DebugFrameRow struct {
	FrameID       string
	TraceID       string
	ParentFrameID *string
	Stage         string
	Tool          string
	RuleID        *string
	TsStartNs     string
	TsEndNs       string
	TimestampMs   int64
	Result        string
	ErrorJSON     *string
	InputPreview  *string
	SnapshotHash  string
}

type DebugFrameQuery struct {
	TraceID string
	SinceMs *int64
	Limit   int
}

func (d *DB) QueryDebugFrames(ctx context.Context, q DebugFrameQuery) ([]DebugFrameRow, error) {
	limit, where, args := debugFrameFilter(q)

	rows, err := d.sql.QueryContext(ctx, `
		SELECT frame_id, trace_id, parent_frame_id, stage, tool, rule_id,
		       ts_start_ns, ts_end_ns, timestamp_ms, result, error_json,
		       input_preview, snapshot_hash
		FROM debug_frames`+where+`
		ORDER BY timestamp_ms DESC LIMIT ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("db.QueryDebugFrames: %w", err)
	}
	defer rows.Close()

	out, err := scanDebugFrames(rows, limit)
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

func debugFrameFilter(q DebugFrameQuery) (int, string, []any) {
	limit := q.Limit
	if limit <= 0 {
		limit = 128
	}
	if limit > 5000 {
		limit = 5000
	}

	where := ""
	args := make([]any, 0, 3)
	if q.TraceID != "" {
		where = " WHERE trace_id = ?"
		args = append(args, q.TraceID)
	}
	if q.SinceMs != nil {
		if where == "" {
			where = " WHERE timestamp_ms >= ?"
		} else {
			where += " AND timestamp_ms >= ?"
		}
		args = append(args, *q.SinceMs)
	}
	args = append(args, limit)
	return limit, where, args
}

func scanDebugFrames(rows *sql.Rows, limit int) ([]DebugFrameRow, error) {
	out := make([]DebugFrameRow, 0, limit)
	for rows.Next() {
		var r DebugFrameRow
		if err := rows.Scan(&r.FrameID, &r.TraceID, &r.ParentFrameID, &r.Stage,
			&r.Tool, &r.RuleID, &r.TsStartNs, &r.TsEndNs, &r.TimestampMs,
			&r.Result, &r.ErrorJSON, &r.InputPreview, &r.SnapshotHash); err != nil {
			return nil, fmt.Errorf("db.QueryDebugFrames scan: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db.QueryDebugFrames rows: %w", err)
	}
	return out, nil
}

func (d *DB) InsertDebugFrame(ctx context.Context, r DebugFrameRow) error {
	_, err := d.sql.ExecContext(ctx, `
		INSERT OR REPLACE INTO debug_frames
		  (frame_id, trace_id, parent_frame_id, stage, tool, rule_id,
		   ts_start_ns, ts_end_ns, timestamp_ms, result, error_json,
		   input_preview, snapshot_hash)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.FrameID, r.TraceID, r.ParentFrameID, r.Stage, r.Tool, r.RuleID,
		r.TsStartNs, r.TsEndNs, r.TimestampMs, r.Result, r.ErrorJSON,
		r.InputPreview, r.SnapshotHash)
	if err != nil {
		return fmt.Errorf("db.InsertDebugFrame: %w", err)
	}
	return nil
}
