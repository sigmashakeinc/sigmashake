package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
)

const auditScrubVersion = 9001

const auditScrubBatch = 5_000

var auditScrubTriggers = []string{"sk-", "ghp_", "github_pat_", "AKIA", "Bearer", "://"}

type AuditScrubResult struct {
	Scanned       int64
	Rewritten     int64
	SkippedSigned int64
	AlreadyDone   bool

	stopped bool
}

func (d *DB) ScrubAuditInputSecrets(ctx context.Context, stop func() bool) (AuditScrubResult, error) {
	var res AuditScrubResult
	done, err := d.auditScrubDone(ctx)
	if err != nil {
		return res, err
	}
	if done {
		res.AlreadyDone = true
		return res, nil
	}
	if err := d.auditScrubBatches(ctx, stop, &res); err != nil {
		return res, err
	}
	if res.stopped {
		return res, nil
	}
	if res.Rewritten > 0 {
		_, _ = d.sql.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	}
	if err := d.auditScrubRecord(ctx, res); err != nil {
		return res, err
	}
	return res, nil
}

func (d *DB) auditScrubBatches(ctx context.Context, stop func() bool, res *AuditScrubResult) error {
	lo, hi, err := d.auditScrubBounds(ctx)
	if err != nil {
		return err
	}
	for after := lo - 1; after < hi; after += auditScrubBatch {
		if stop != nil && stop() {
			res.stopped = true
			return nil
		}
		rows, err := d.auditScrubRead(ctx, after, after+auditScrubBatch, res)
		if err != nil {
			return err
		}
		if err := d.auditScrubWrite(ctx, rows, res); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) auditScrubBounds(ctx context.Context) (lo, hi int64, err error) {
	var minID, maxID sql.NullInt64
	err = d.sql.QueryRowContext(ctx, `SELECT MIN(rowid), MAX(rowid) FROM audit_log`).Scan(&minID, &maxID)
	switch {
	case isNoSuchTable(err) || (err == nil && !minID.Valid):
		return 1, 0, nil
	case err != nil:
		return 0, 0, fmt.Errorf("db.ScrubAuditInputSecrets: bounds: %w", err)
	}
	return minID.Int64, maxID.Int64, nil
}

func (d *DB) auditScrubDone(ctx context.Context) (bool, error) {
	var one int
	err := d.sql.QueryRowContext(ctx,
		`SELECT 1 FROM schema_versions WHERE version = ?`, auditScrubVersion).Scan(&one)
	switch {
	case err == nil:
		return true, nil
	case err == sql.ErrNoRows:
		return false, nil
	case isNoSuchTable(err):
		return true, nil
	default:
		return false, fmt.Errorf("db.ScrubAuditInputSecrets: read marker: %w", err)
	}
}

func isNoSuchTable(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such table")
}

type scrubRow struct {
	rowid int64
	id    string
	input string
}

func (d *DB) auditScrubRead(ctx context.Context, after, upTo int64, res *AuditScrubResult) ([]scrubRow, error) {
	conds := make([]string, len(auditScrubTriggers))
	args := []any{after, upTo, auditcrypt.Prefix + "%"}
	for i, t := range auditScrubTriggers {
		conds[i] = "instr(input, ?) > 0"
		args = append(args, t)
	}
	q := `SELECT rowid, id, input, COALESCE(signature, '') FROM audit_log
	      WHERE rowid > ? AND rowid <= ? AND row_hash IS NULL AND input NOT LIKE ?
	      AND (` + strings.Join(conds, " OR ") + `)
	      ORDER BY rowid`
	rs, err := d.sql.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("db.ScrubAuditInputSecrets: read: %w", err)
	}
	defer rs.Close()
	var changed []scrubRow
	for rs.Next() {
		var r scrubRow
		var sig string
		if err := rs.Scan(&r.rowid, &r.id, &r.input, &sig); err != nil {
			return nil, fmt.Errorf("db.ScrubAuditInputSecrets: scan: %w", err)
		}
		res.Scanned++
		if sig != "" {
			res.SkippedSigned++
			continue
		}
		if masked := secretmask.Mask(r.input); masked != r.input {
			r.input = masked
			changed = append(changed, r)
		}
	}
	if err := rs.Err(); err != nil {
		return nil, fmt.Errorf("db.ScrubAuditInputSecrets: rows: %w", err)
	}
	return changed, nil
}

func (d *DB) auditScrubWrite(ctx context.Context, rows []scrubRow, res *AuditScrubResult) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db.ScrubAuditInputSecrets: begin: %w", err)
	}
	var rewritten int64
	for _, r := range rows {
		out, err := tx.ExecContext(ctx,
			`UPDATE audit_log SET input = ? WHERE rowid = ? AND id = ?`, r.input, r.rowid, r.id)
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("db.ScrubAuditInputSecrets: update: %w", err)
		}
		n, _ := out.RowsAffected()
		rewritten += n
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db.ScrubAuditInputSecrets: commit: %w", err)
	}
	res.Rewritten += rewritten
	return nil
}

func (d *DB) auditScrubRecord(ctx context.Context, res AuditScrubResult) error {
	desc := fmt.Sprintf("audit input secret scrub: scanned=%d rewritten=%d skipped_signed=%d",
		res.Scanned, res.Rewritten, res.SkippedSigned)
	_, err := d.sql.ExecContext(ctx,
		`INSERT OR IGNORE INTO schema_versions (version, applied_at, sql_sha256, description)
		 VALUES (?, ?, ?, ?)`,
		auditScrubVersion, time.Now().Unix(), sha256Hex("audit-input-secret-scrub"), desc)
	if err != nil {
		return fmt.Errorf("db.ScrubAuditInputSecrets: record: %w", err)
	}
	return nil
}
