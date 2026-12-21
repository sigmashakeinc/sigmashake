package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

var operatorAccessKeyMaxRows int64 = 1_000

var operatorAccessPrincipalMaxRows int64 = 5_000

const (
	operatorAccessKeyWhere       = `decision = ? AND principal_id = ? AND pattern = ?`
	operatorAccessPrincipalWhere = `decision = ? AND principal_id = ?`
	operatorAccessDecisionWhere  = `decision = ?`
)

type OperatorAccess struct {
	ID          int64  `json:"id"`
	TS          int64  `json:"ts"`
	PrincipalID string `json:"principal_id"`
	Role        string `json:"role"`
	Method      string `json:"method"`
	Pattern     string `json:"pattern"`
	Class       string `json:"class"`
	Decision    string `json:"decision"`
	Remote      string `json:"remote"`
}

func (d *DB) InsertOperatorAccess(ctx context.Context, a OperatorAccess) error {
	_, err := d.InsertOperatorAccessTracked(ctx, a, nil)
	return err
}

func (d *DB) InsertOperatorAccessTracked(ctx context.Context, a OperatorAccess, streamKeys []string) (int64, error) {
	if d == nil || d.ro || d.sql == nil {
		return 0, errReadOnlyHandle
	}
	_, err := d.sql.ExecContext(ctx,
		`INSERT INTO operator_access_audit
		 (ts, principal_id, role, method, pattern, class, decision, remote)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		a.TS, a.PrincipalID, a.Role, a.Method, a.Pattern, a.Class, a.Decision, a.Remote)
	if err != nil {
		return 0, fmt.Errorf("db.InsertOperatorAccess: %w", err)
	}
	steps := []struct {
		where string
		args  []any
		limit int64
	}{
		{operatorAccessKeyWhere, []any{a.Decision, a.PrincipalID, a.Pattern}, operatorAccessKeyMaxRows},
		{operatorAccessPrincipalWhere, []any{a.Decision, a.PrincipalID}, operatorAccessPrincipalMaxRows},
		{operatorAccessDecisionWhere, []any{a.Decision}, auditLogMaxRows},
	}
	var unsent int64
	for _, st := range steps {
		n, err := d.rotateOperatorAccess(ctx, st.where, st.args, st.limit, streamKeys)
		unsent += n
		if err != nil {
			return unsent, fmt.Errorf("db.InsertOperatorAccess rotate: %w", err)
		}
	}
	return unsent, nil
}

func operatorAccessCutQuery(where string) string {
	return `SELECT id FROM operator_access_audit WHERE ` + where + ` ORDER BY id DESC LIMIT 1 OFFSET ?`
}

func (d *DB) rotateOperatorAccess(ctx context.Context, where string, args []any, limit int64, streamKeys []string) (int64, error) {
	var cut int64
	err := d.sql.QueryRowContext(ctx, operatorAccessCutQuery(where),
		append(append([]any{}, args...), limit)...).Scan(&cut)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var unsent int64
	if len(streamKeys) > 0 {
		base := d.operatorAccessLowestCursor(ctx, streamKeys)
		err = d.sql.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM operator_access_audit WHERE `+where+` AND id <= ? AND id > ?`,
			append(append([]any{}, args...), cut, base)...).Scan(&unsent)
		if err != nil {
			return 0, err
		}
	}
	_, err = d.sql.ExecContext(ctx,
		`DELETE FROM operator_access_audit WHERE `+where+` AND id <= ?`,
		append(append([]any{}, args...), cut)...)
	if err != nil {
		return 0, err
	}
	return unsent, nil
}

const operatorAccessRoleCursorSuffix = "#operator_access"

func (d *DB) ResetCursorsOfRemovedSink(ctx context.Context, removedID string, remainingIDs []string) error {
	if d == nil || d.ro || d.sql == nil {
		return errReadOnlyHandle
	}
	if err := d.EnsureSinkCursor(ctx); err != nil {
		return fmt.Errorf("db.ResetCursorsOfRemovedSink: %w", err)
	}
	for _, k := range removedSinkCursorKeys(removedID, remainingIDs) {
		if _, err := d.sql.ExecContext(ctx, `DELETE FROM audit_sink_cursor WHERE sink_id = ?`, k); err != nil {
			return fmt.Errorf("db.ResetCursorsOfRemovedSink: %w", err)
		}
	}
	return nil
}

func removedSinkCursorKeys(removedID string, remainingIDs []string) []string {
	keep := make(map[string]bool, len(remainingIDs))
	for _, id := range remainingIDs {
		keep[id] = true
	}
	keys := []string{}
	if roleKey := removedID + operatorAccessRoleCursorSuffix; !keep[roleKey] {
		keys = append(keys, roleKey)
	}
	if strings.Contains(removedID, "#") && !keep[removedID] {
		keys = append(keys, removedID)
	}
	return keys
}

func (d *DB) operatorAccessLowestCursor(ctx context.Context, keys []string) int64 {
	lowest := int64(-1)
	for _, k := range keys {
		var rowid int64
		if err := d.sql.QueryRowContext(ctx,
			`SELECT last_rowid FROM audit_sink_cursor WHERE sink_id = ?`, k).Scan(&rowid); err != nil {
			rowid = 0
		}
		if lowest < 0 || rowid < lowest {
			lowest = rowid
		}
	}
	if lowest < 0 {
		return 0
	}
	return lowest
}

func (d *DB) OperatorAccessUnforwarded(ctx context.Context, streamKeys []string) (count int64, oldestTS int64, err error) {
	if d == nil || d.sql == nil || len(streamKeys) == 0 {
		return 0, 0, nil
	}
	base := d.operatorAccessLowestCursor(ctx, streamKeys)
	var oldest sql.NullInt64
	err = d.sql.QueryRowContext(ctx,
		`SELECT COUNT(*), MIN(ts) FROM operator_access_audit WHERE id > ?`, base).Scan(&count, &oldest)
	if err != nil {
		return 0, 0, fmt.Errorf("db.OperatorAccessUnforwarded: %w", err)
	}
	return count, oldest.Int64, nil
}

func (d *DB) RecentOperatorAccess(ctx context.Context, limit int) ([]OperatorAccess, error) {
	if d == nil || d.sql == nil || limit < 1 {
		return nil, nil
	}
	rows, err := d.sql.QueryContext(ctx,
		`SELECT id, ts, COALESCE(principal_id,''), COALESCE(role,''), COALESCE(method,''),
		        COALESCE(pattern,''), COALESCE(class,''), decision, COALESCE(remote,'')
		 FROM operator_access_audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("db.RecentOperatorAccess: %w", err)
	}
	defer rows.Close()
	out := []OperatorAccess{}
	for rows.Next() {
		var a OperatorAccess
		if err := rows.Scan(&a.ID, &a.TS, &a.PrincipalID, &a.Role, &a.Method,
			&a.Pattern, &a.Class, &a.Decision, &a.Remote); err != nil {
			return nil, fmt.Errorf("db.RecentOperatorAccess scan: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db.RecentOperatorAccess rows: %w", err)
	}
	return out, nil
}

func (d *DB) CountOperatorAccess(ctx context.Context) (map[string]int64, error) {
	out := map[string]int64{"allow": 0, "deny": 0}
	if d == nil || d.sql == nil {
		return out, nil
	}
	rows, err := d.sql.QueryContext(ctx,
		`SELECT decision, COUNT(*) FROM operator_access_audit GROUP BY decision`)
	if err != nil {
		return nil, fmt.Errorf("db.CountOperatorAccess: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var decision string
		var n int64
		if err := rows.Scan(&decision, &n); err != nil {
			return nil, fmt.Errorf("db.CountOperatorAccess scan: %w", err)
		}
		out[decision] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db.CountOperatorAccess rows: %w", err)
	}
	return out, nil
}

func (d *DB) OperatorAccessAfter(ctx context.Context, afterID int64, limit int) ([]OperatorAccess, error) {
	if d == nil || d.sql == nil || limit < 1 {
		return nil, nil
	}
	rows, err := d.sql.QueryContext(ctx,
		`SELECT id, ts, COALESCE(principal_id,''), COALESCE(role,''), COALESCE(method,''),
		        COALESCE(pattern,''), COALESCE(class,''), decision, COALESCE(remote,'')
		 FROM operator_access_audit WHERE id > ? ORDER BY id ASC LIMIT ?`, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("db.OperatorAccessAfter: %w", err)
	}
	defer rows.Close()
	out := []OperatorAccess{}
	for rows.Next() {
		var a OperatorAccess
		if err := rows.Scan(&a.ID, &a.TS, &a.PrincipalID, &a.Role, &a.Method,
			&a.Pattern, &a.Class, &a.Decision, &a.Remote); err != nil {
			return nil, fmt.Errorf("db.OperatorAccessAfter scan: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db.OperatorAccessAfter rows: %w", err)
	}
	return out, nil
}
