package db

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
)

const AuditSealMaxBatch = 128

var (
	ErrNoSigner            = errors.New("db: audit seal: no signer")
	ErrScrubPending        = errors.New("db: audit seal: input scrub pending")
	ErrChainTipMissing     = errors.New("db: audit seal: chain tip row missing")
	ErrAuditKeyUnavailable = errors.New("db: audit seal: audit key unavailable")

	errAuditChainRace = errors.New("db: audit seal: chain moved")
)

func (d *DB) AuditScrubDone(ctx context.Context) (bool, error) {
	return d.auditScrubDone(ctx)
}

const (
	sealStateReadSQL = `SELECT head_seq, head_prev_hash, tip_seq, tip_hash, head_unsigned_recorded,
  head_unsigned_unrecorded, tip_lost, updated_at, COALESCE(seal_kid, '')
FROM audit_chain_state WHERE id = 1`

	sealTipRowidSQL = `SELECT rowid FROM audit_log WHERE chain_seq = ?`

	sealReadRowsSQL = `SELECT rowid, id, tool, input, rule_id, decision, timestamp, duration_ns,
  rules_evaluated, client, session_id, user_id, rule_source, rule_source_file,
  shadowed_rule_ids, adapter_version, client_ip, lines_added, lines_removed, adapter_origin
FROM audit_log WHERE rowid > ? AND chain_seq IS NULL ORDER BY rowid LIMIT ?`

	sealGenesisSQL = `INSERT OR IGNORE INTO audit_chain_state (id, head_seq, head_prev_hash, tip_seq,
  tip_hash, head_unsigned_recorded, head_unsigned_unrecorded, tip_lost, updated_at)
VALUES (1, ?, ?, ?, ?, 0, 0, 0, ?)`

	sealCASSQL = `UPDATE audit_chain_state SET tip_seq = ?, tip_hash = ?, updated_at = ?, seal_kid = ?, sig = ?
WHERE id = 1 AND tip_seq = ? AND head_seq = ?`

	sealRowSQL = `UPDATE audit_log SET chain_seq = ?, prev_hash = ?, row_hash = ?
WHERE rowid = ? AND id = ? AND chain_seq IS NULL`
)

type sealCandidate struct {
	rowid int64
	row   ChainRow
	hash  string
}

const sealWorkKeepBytes = 1 << 16

type sealWork struct {
	cands   []sealCandidate
	scratch []byte
}

var sealWorkSlot atomic.Pointer[sealWork]

func takeSealWork() *sealWork {
	if w := sealWorkSlot.Swap(nil); w != nil {
		return w
	}
	return &sealWork{}
}

func (w *sealWork) release() {
	zeroSlice(w.cands)
	w.cands = w.cands[:0]
	zeroSlice(w.scratch[:cap(w.scratch)])
	w.scratch = w.scratch[:0]
	if cap(w.scratch) > sealWorkKeepBytes {
		w.scratch = nil
	}
	sealWorkSlot.Store(w)
}

func sealReadWork(ctx context.Context, rd *sql.DB, after int64, limit int, w *sealWork) error {
	rs, err := rd.QueryContext(ctx, sealReadRowsSQL, after, limit)
	if err != nil {
		return fmt.Errorf("db.SealPending: read rows: %w", err)
	}
	defer rs.Close()
	for rs.Next() {
		w.cands = append(w.cands, sealCandidate{})
		c := &w.cands[len(w.cands)-1]
		r := &c.row
		if err := rs.Scan(&c.rowid, &r.ID, &r.Tool, &r.Input, &r.RuleID, &r.Decision, &r.Timestamp,
			&r.DurationNS, &r.RulesEvaluated, &r.Client, &r.SessionID, &r.UserID, &r.RuleSource,
			&r.RuleSourceFile, &r.ShadowedRuleIDs, &r.AdapterVersion, &r.ClientIP, &r.LinesAdded,
			&r.LinesRemoved, &r.AdapterOrigin); err != nil {
			return fmt.Errorf("db.SealPending: scan: %w", err)
		}
	}
	if err := rs.Err(); err != nil {
		return fmt.Errorf("db.SealPending: rows: %w", err)
	}
	return nil
}

func (d *DB) SealPending(ctx context.Context, limit int) (int, error) {
	if d.ro || d.sql == nil {
		return 0, errReadOnlyHandle
	}
	signer := CurrentAuditSigner()
	if signer == nil {
		return 0, ErrNoSigner
	}
	if limit <= 0 || limit > AuditSealMaxBatch {
		limit = AuditSealMaxBatch
	}
	done, err := d.auditScrubDone(ctx)
	if err != nil {
		return 0, err
	}
	if !done {
		return 0, ErrScrubPending
	}
	rd := d.ReadSQLCtx(ctx)
	st, present, err := sealReadState(ctx, rd)
	if err != nil {
		return 0, err
	}
	after, err := sealStartRowid(ctx, rd, st)
	if err != nil {
		return 0, err
	}
	w := takeSealWork()
	defer w.release()
	if err := sealReadWork(ctx, rd, after, limit, w); err != nil {
		return 0, err
	}
	cands := w.cands
	var keyErr error
	for i, c := range cands {
		if auditcrypt.IsCiphertext(c.row.Input) {
			cands, keyErr = cands[:i], ErrAuditKeyUnavailable
			break
		}
	}
	if len(cands) == 0 {
		return 0, keyErr
	}

	next := st
	prev := st.TipHash
	for i := range cands {
		r := &cands[i].row
		r.ChainSeq, r.PrevHash = next.TipSeq+1, prev
		cands[i].hash = r.hashReuse(&w.scratch)
		next.TipSeq, next.TipHash, prev = r.ChainSeq, cands[i].hash, cands[i].hash
	}
	zeroSlice(w.scratch[:cap(w.scratch)])
	next.UpdatedAt = time.Now().Unix()
	next.SealKID = signer.KeyID()
	sig := hex.EncodeToString(signer.Sign(next.StateBytes()))

	if err := d.sealCommit(ctx, st, present, next, sig, cands); err != nil {
		return 0, err
	}
	return len(cands), keyErr
}

func sealReadState(ctx context.Context, rd *sql.DB) (st ChainState, present bool, err error) {
	err = rd.QueryRowContext(ctx, sealStateReadSQL).Scan(&st.HeadSeq, &st.HeadPrevHash, &st.TipSeq,
		&st.TipHash, &st.HeadUnsignedRecorded, &st.HeadUnsignedUnrecorded, &st.TipLost, &st.UpdatedAt, &st.SealKID)
	switch {
	case err == nil:
		return st, true, nil
	case errors.Is(err, sql.ErrNoRows):
		return GenesisChainState(), false, nil
	default:
		return st, false, fmt.Errorf("db.SealPending: read state: %w", err)
	}
}

func sealStartRowid(ctx context.Context, rd *sql.DB, st ChainState) (int64, error) {
	if st.TipSeq == 0 {
		return 0, nil
	}
	var rowid int64
	err := rd.QueryRowContext(ctx, sealTipRowidSQL, st.TipSeq).Scan(&rowid)
	switch {
	case err == nil:
		return rowid, nil
	case errors.Is(err, sql.ErrNoRows):
		if st.HeadSeq > st.TipSeq {
			return 0, nil
		}
		return 0, ErrChainTipMissing
	default:
		return 0, fmt.Errorf("db.SealPending: find tip: %w", err)
	}
}

func (d *DB) sealCommit(ctx context.Context, old ChainState, present bool, next ChainState, sig string, cands []sealCandidate) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db.SealPending: begin: %w", err)
	}
	fail := func(err error) error {
		_ = tx.Rollback()
		return err
	}
	if !present {
		g := GenesisChainState()
		if _, err := tx.ExecContext(ctx, sealGenesisSQL, g.HeadSeq, g.HeadPrevHash, g.TipSeq, g.TipHash,
			next.UpdatedAt); err != nil {
			return fail(fmt.Errorf("db.SealPending: genesis: %w", err))
		}
	}
	res, err := tx.ExecContext(ctx, sealCASSQL, next.TipSeq, next.TipHash, next.UpdatedAt, next.SealKID, sig,
		old.TipSeq, old.HeadSeq)
	if err != nil {
		return fail(fmt.Errorf("db.SealPending: state: %w", err))
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fail(fmt.Errorf("db.SealPending: %w", errAuditChainRace))
	}
	stmt, err := tx.PrepareContext(ctx, sealRowSQL)
	if err != nil {
		return fail(fmt.Errorf("db.SealPending: prepare: %w", err))
	}
	defer stmt.Close()
	rowCtx := context.WithoutCancel(ctx)
	for i := range cands {
		if err := ctx.Err(); err != nil {
			return fail(fmt.Errorf("db.SealPending: row: %w", err))
		}
		c := &cands[i]
		res, err := stmt.ExecContext(rowCtx, c.row.ChainSeq, c.row.PrevHash, c.hash, c.rowid, c.row.ID)
		if err != nil {
			return fail(fmt.Errorf("db.SealPending: row: %w", err))
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return fail(fmt.Errorf("db.SealPending: %w", errAuditChainRace))
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db.SealPending: commit: %w", err)
	}
	return nil
}
