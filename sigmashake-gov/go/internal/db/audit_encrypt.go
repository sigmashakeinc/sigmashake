package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
)

var ErrNoKeyring = errors.New("db: audit encrypt: no keyring")

const encryptWindow = 256

const encryptPlainTarget = "plain"

var (
	encryptYield      = 5 * time.Millisecond
	encryptWindowHook func(table string)
)

type PassResult struct {
	Target             string
	AuditRewritten     int64
	ApprovalsRewritten int64
	Undecryptable      int64
	Stopped            bool
}

const (
	encStateReadSQL   = `SELECT audit_hwm, approvals_hwm, COALESCE(target, '') FROM audit_crypt_state WHERE id = 1`
	encStateInsertSQL = `INSERT OR IGNORE INTO audit_crypt_state (id) VALUES (1)`
	encStateWriteSQL  = `UPDATE audit_crypt_state SET audit_hwm = ?, approvals_hwm = ?, target = ? WHERE id = 1`

	encAuditMaxSQL  = `SELECT COALESCE(MAX(rowid), 0) FROM audit_log`
	encAuditReadSQL = `SELECT rowid, id, tool, CAST(input AS BLOB) FROM audit_log
WHERE rowid > ? AND tool NOT LIKE '\_\_%' ESCAPE '\' ORDER BY rowid LIMIT ?`
	encAuditUpdateSQL = `UPDATE audit_log SET input = ?, input_fp = ? WHERE rowid = ? AND id = ?`
	encAuditMarkSQL   = `UPDATE audit_crypt_state SET audit_hwm = ? WHERE id = 1`

	encApprovalsMaxSQL  = `SELECT COALESCE(MAX(rowid), 0) FROM pending_approvals`
	encApprovalsReadSQL = `SELECT rowid, id, tool, CAST(input AS BLOB) FROM pending_approvals
WHERE rowid > ? ORDER BY rowid LIMIT ?`
	encApprovalsUpdateSQL = `UPDATE pending_approvals SET input = ? WHERE rowid = ? AND id = ?`
	encApprovalsMarkSQL   = `UPDATE audit_crypt_state SET approvals_hwm = ? WHERE id = 1`
)

type encTable struct {
	name, maxSQL, readSQL, updateSQL, markSQL string
	audit                                     bool
}

var (
	encAuditTable = encTable{"audit_log", encAuditMaxSQL, encAuditReadSQL, encAuditUpdateSQL, encAuditMarkSQL, true}
	encApprTable  = encTable{"pending_approvals", encApprovalsMaxSQL, encApprovalsReadSQL, encApprovalsUpdateSQL, encApprovalsMarkSQL, false}
)

func zeroSlice[T any](s []T) {
	var z T
	for i := range s {
		s[i] = z
	}
}

type encRow struct {
	rowid    int64
	id, tool string
	input    string
	inEnd    int
}

type encUpdate struct {
	row   encRow
	input string
	fp    any
}

type encWindow struct {
	rows     []encRow
	ups      []encUpdate
	textHint int
}

func (w *encWindow) reset() {
	zeroSlice(w.rows)
	w.rows = w.rows[:0]
	zeroSlice(w.ups)
	w.ups = w.ups[:0]
}

type encPlan struct {
	kr      *auditcrypt.Keyring
	target  string
	encrypt bool
	fpKey   []byte
}

func (d *DB) EncryptSensitivePass(ctx context.Context, stop func() bool) (PassResult, error) {
	var res PassResult
	if d == nil || d.ro || d.sql == nil {
		return res, errReadOnlyHandle
	}
	kr := auditKeyring.Load()
	if kr == nil {
		return res, ErrNoKeyring
	}
	done, err := d.auditScrubDone(ctx)
	if err != nil {
		return res, err
	}
	if !done {
		return res, ErrScrubPending
	}
	plan := encPlan{kr: kr, target: encryptPlainTarget, encrypt: auditEncryptWrites.Load()}
	if plan.encrypt {
		plan.target = kr.ActiveID()
		if k := inputFPKey.Load(); k != nil {
			plan.fpKey = *k
		}
	}
	res.Target = plan.target

	rd := d.ReadSQLCtx(ctx)
	auditHWM, apprHWM, err := d.encryptPrepareMarks(ctx, rd, plan.target)
	if err != nil {
		return res, err
	}
	if err := d.encryptTable(ctx, rd, stop, plan, encAuditTable, &auditHWM, &res, &res.AuditRewritten); err != nil {
		return res, err
	}
	if !res.Stopped {
		if err := d.encryptTable(ctx, rd, stop, plan, encApprTable, &apprHWM, &res, &res.ApprovalsRewritten); err != nil {
			return res, err
		}
	}
	if res.AuditRewritten+res.ApprovalsRewritten > 0 {
		_, _ = d.sql.ExecContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`)
	}
	return res, nil
}

func (d *DB) encryptPrepareMarks(ctx context.Context, rd *sql.DB, target string) (auditHWM, apprHWM int64, err error) {
	var stored string
	err = rd.QueryRowContext(ctx, encStateReadSQL).Scan(&auditHWM, &apprHWM, &stored)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err = d.sql.ExecContext(ctx, encStateInsertSQL); err != nil {
			return 0, 0, fmt.Errorf("db.EncryptSensitivePass: state: %w", err)
		}
		auditHWM, apprHWM, stored = 0, 0, ""
	case err != nil:
		return 0, 0, fmt.Errorf("db.EncryptSensitivePass: read state: %w", err)
	}
	changed := stored != target
	if changed {
		auditHWM, apprHWM = 0, 0
	}
	for _, m := range []struct {
		sql string
		hwm *int64
	}{{encAuditMaxSQL, &auditHWM}, {encApprovalsMaxSQL, &apprHWM}} {
		var max int64
		if err := rd.QueryRowContext(ctx, m.sql).Scan(&max); err != nil {
			return 0, 0, fmt.Errorf("db.EncryptSensitivePass: max rowid: %w", err)
		}
		if max < *m.hwm {
			*m.hwm, changed = 0, true
		}
	}
	if changed {
		if _, err := d.sql.ExecContext(ctx, encStateWriteSQL, auditHWM, apprHWM, target); err != nil {
			return 0, 0, fmt.Errorf("db.EncryptSensitivePass: write state: %w", err)
		}
	}
	return auditHWM, apprHWM, nil
}

func (d *DB) encryptTable(ctx context.Context, rd *sql.DB, stop func() bool, plan encPlan, t encTable,
	hwm *int64, res *PassResult, rewritten *int64) error {
	var w encWindow
	defer w.reset()
	for {
		if stop != nil && stop() {
			res.Stopped = true
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if encryptWindowHook != nil {
			encryptWindowHook(t.name)
		}
		if err := w.read(ctx, rd, t, *hwm); err != nil {
			return err
		}
		nrows := len(w.rows)
		if nrows == 0 {
			return nil
		}
		if cap(w.ups) < nrows {
			w.ups = make([]encUpdate, 0, nrows)
		}
		for _, r := range w.rows {
			if u, ok, undecryptable := plan.convert(t, r); undecryptable {
				res.Undecryptable++
			} else if ok {
				w.ups = append(w.ups, u)
			}
		}
		last := w.rows[nrows-1].rowid
		n, err := d.encryptWrite(ctx, t, w.ups, last)
		if err != nil {
			return err
		}
		*rewritten += n
		*hwm = last
		w.reset()
		if nrows < encryptWindow {
			return nil
		}
		if encryptYield > 0 {
			select {
			case <-time.After(encryptYield):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

func (w *encWindow) read(ctx context.Context, rd *sql.DB, t encTable, after int64) error {
	rs, err := rd.QueryContext(ctx, t.readSQL, after, encryptWindow)
	if err != nil {
		return fmt.Errorf("db.EncryptSensitivePass: read %s: %w", t.name, err)
	}
	defer rs.Close()
	var (
		raw  sql.RawBytes
		text strings.Builder
	)
	for rs.Next() {
		if len(w.rows) == 0 && w.textHint > 0 {
			text.Grow(w.textHint)
		}
		w.rows = append(w.rows, encRow{})
		r := &w.rows[len(w.rows)-1]
		if err := rs.Scan(&r.rowid, &r.id, &r.tool, &raw); err != nil {
			return fmt.Errorf("db.EncryptSensitivePass: scan %s: %w", t.name, err)
		}
		text.Write(raw)
		r.inEnd = text.Len()
	}
	if err := rs.Err(); err != nil {
		return fmt.Errorf("db.EncryptSensitivePass: rows %s: %w", t.name, err)
	}
	all := text.String()
	start := 0
	for i := range w.rows {
		r := &w.rows[i]
		r.input = all[start:r.inEnd]
		start = r.inEnd
	}
	w.textHint = 0
	if len(w.rows) == encryptWindow {
		w.textHint = len(all)
	}
	return nil
}

func encryptReadWindow(ctx context.Context, rd *sql.DB, t encTable, after int64) ([]encRow, error) {
	var w encWindow
	if err := w.read(ctx, rd, t, after); err != nil {
		return nil, err
	}
	return w.rows, nil
}

func (p encPlan) convert(t encTable, r encRow) (u encUpdate, ok, undecryptable bool) {
	plain := r.input
	if auditcrypt.IsCiphertext(r.input) {
		kid, _ := auditcrypt.KeyIDOf(r.input)
		if p.encrypt && kid == p.target {
			return u, false, false
		}
		opened, opens := p.kr.Open(r.input)
		if !opens {
			return u, false, true
		}
		plain = opened
	} else if !p.encrypt || strings.HasPrefix(r.input, auditcrypt.Prefix) {
		return u, false, false
	}
	u = encUpdate{row: r, input: plain}
	if !p.encrypt {
		return u, true, false
	}
	sealed, err := p.kr.Seal(plain)
	if err != nil {
		encryptFailures.Add(1)
		return u, false, false
	}
	u.input = sealed
	if t.audit && p.fpKey != nil {
		if cmd := LoopGuardKey(r.tool, plain); cmd != "" {
			u.fp = inputFingerprintCmd(p.fpKey, r.tool, cmd)
		}
	}
	return u, true, false
}

func (d *DB) encryptWrite(ctx context.Context, t encTable, ups []encUpdate, mark int64) (int64, error) {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("db.EncryptSensitivePass: begin: %w", err)
	}
	fail := func(err error) (int64, error) {
		_ = tx.Rollback()
		return 0, err
	}
	var n int64
	if len(ups) > 0 {
		stmt, err := tx.PrepareContext(ctx, t.updateSQL)
		if err != nil {
			return fail(fmt.Errorf("db.EncryptSensitivePass: prepare: %w", err))
		}
		defer stmt.Close()
		var args [4]any
		defer zeroSlice(args[:])
		rowCtx := context.WithoutCancel(ctx)
		for i := range ups {
			if err := ctx.Err(); err != nil {
				return fail(fmt.Errorf("db.EncryptSensitivePass: update: %w", err))
			}
			u := &ups[i]
			var out sql.Result
			if t.audit {
				args[0], args[1], args[2], args[3] = u.input, u.fp, u.row.rowid, u.row.id
				out, err = stmt.ExecContext(rowCtx, args[:4]...)
			} else {
				args[0], args[1], args[2] = u.input, u.row.rowid, u.row.id
				out, err = stmt.ExecContext(rowCtx, args[:3]...)
			}
			if err != nil {
				return fail(fmt.Errorf("db.EncryptSensitivePass: update: %w", err))
			}
			c, _ := out.RowsAffected()
			n += c
		}
	}
	if _, err := tx.ExecContext(ctx, t.markSQL, mark); err != nil {
		return fail(fmt.Errorf("db.EncryptSensitivePass: mark: %w", err))
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("db.EncryptSensitivePass: commit: %w", err)
	}
	return n, nil
}
