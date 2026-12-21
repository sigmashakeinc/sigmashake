package db

import (
	"context"
	"errors"
	"fmt"
)

var ErrBadKid = errors.New("db: audit key counts: invalid kid")

const (
	countKidAuditSQL     = `SELECT COUNT(*) FROM audit_log WHERE input LIKE 'ssgenc1.' || ? || '.%'`
	countKidApprovalsSQL = `SELECT COUNT(*) FROM pending_approvals WHERE input LIKE 'ssgenc1.' || ? || '.%'`

	countCipherAuditSQL     = `SELECT COUNT(*) FROM audit_log WHERE input LIKE 'ssgenc1.%'`
	countCipherApprovalsSQL = `SELECT COUNT(*) FROM pending_approvals WHERE input LIKE 'ssgenc1.%'`

	countPlainAuditSQL = `SELECT COUNT(*) FROM audit_log
WHERE tool NOT LIKE '\_\_%' ESCAPE '\' AND input NOT LIKE 'ssgenc1.%'`
	countPlainApprovalsSQL = `SELECT COUNT(*) FROM pending_approvals WHERE input NOT LIKE 'ssgenc1.%'`
)

func (d *DB) CountSensitiveRowsByKid(ctx context.Context, kid string) (int64, error) {
	if !validAuditKid(kid) {
		return 0, ErrBadKid
	}
	return d.countBoth(ctx, countKidAuditSQL, countKidApprovalsSQL, kid)
}

func (d *DB) CountCiphertextRows(ctx context.Context) (int64, error) {
	return d.countBoth(ctx, countCipherAuditSQL, countCipherApprovalsSQL)
}

func (d *DB) CountPlaintextSensitiveRows(ctx context.Context) (int64, error) {
	return d.countBoth(ctx, countPlainAuditSQL, countPlainApprovalsSQL)
}

func (d *DB) countBoth(ctx context.Context, auditSQL, approvalsSQL string, args ...any) (int64, error) {
	if d == nil || d.sql == nil {
		return 0, errors.New("db: audit key counts: no database")
	}
	rd := d.ReadSQLCtx(ctx)
	var total int64
	for _, q := range []string{auditSQL, approvalsSQL} {
		var n int64
		if err := rd.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
			return 0, fmt.Errorf("db: audit key counts: %w", err)
		}
		total += n
	}
	return total, nil
}

func validAuditKid(kid string) bool {
	if len(kid) != 8 {
		return false
	}
	for i := 0; i < len(kid); i++ {
		if c := kid[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
