package db

import (
	"context"
	"fmt"
)

const AuditAfterMax = 1000

func (d *DB) QueryAuditAfter(ctx context.Context, afterTS int64, afterID string, limit int) ([]AuditRow, error) {
	if limit < 1 {
		limit = 1
	}
	if limit > AuditAfterMax {
		limit = AuditAfterMax
	}
	rows, err := d.sql.QueryContext(ctx,
		`SELECT `+auditSelectColumns+`
		 FROM audit_log
		 WHERE timestamp >= ? AND (timestamp > ? OR id > ?)
		 ORDER BY timestamp ASC, id ASC LIMIT ?`, afterTS, afterTS, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("db.QueryAuditAfter: %w", err)
	}
	defer rows.Close()

	out := make([]AuditRow, 0, limit)
	for rows.Next() {
		r, err := scanAuditRow(rows)
		if err != nil {
			return nil, fmt.Errorf("db.QueryAuditAfter scan: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db.QueryAuditAfter rows: %w", err)
	}
	return out, nil
}
