package db

import (
	"context"
	"database/sql"
)

const (
	deleteAuditPrefixSQL = `DELETE FROM audit_log WHERE rowid IN (` +
		`SELECT rowid FROM audit_log ORDER BY rowid LIMIT ?)`

	deleteAuditPrefixCutoffSQL = `DELETE FROM audit_log WHERE rowid IN (` +
		`SELECT rowid FROM audit_log WHERE rowid < COALESCE(` +
		`(SELECT MIN(rowid) FROM audit_log WHERE timestamp >= ?), ` +
		`(SELECT MAX(rowid) + 1 FROM audit_log)) ORDER BY rowid LIMIT ?)`
)

func DeleteAuditPrefix(ctx context.Context, h *sql.DB, cutoffSec *int64, n int64) (int64, error) {
	if n <= 0 {
		return 0, nil
	}
	active, err := AuditChainActive(ctx, h)
	if err != nil {
		return 0, err
	}
	if active {
		if signer := CurrentAuditSigner(); signer != nil {
			return deleteAuditPrefixSigned(ctx, h, signer, cutoffSec, n)
		}
		if cutoffSec != nil {
			return 0, nil
		}
	}
	return deleteAuditPrefixPlain(ctx, h, cutoffSec, n)
}

func deleteAuditPrefixPlain(ctx context.Context, h *sql.DB, cutoffSec *int64, n int64) (int64, error) {
	var (
		res sql.Result
		err error
	)
	if cutoffSec == nil {
		res, err = h.ExecContext(ctx, deleteAuditPrefixSQL, n)
	} else {
		res, err = h.ExecContext(ctx, deleteAuditPrefixCutoffSQL, *cutoffSec, n)
	}
	if err != nil {
		return 0, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return affected, nil
}
