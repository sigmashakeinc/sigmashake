package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	auditChainActiveSQL = `SELECT EXISTS(SELECT 1 FROM audit_chain_state WHERE id = 1)`

	pruneOwnerSetSQL = `UPDATE audit_chain_state SET prune_owner = ? WHERE id = 1`

	pruneFirstSealedSQL = `SELECT chain_seq, COALESCE(prev_hash, '') FROM audit_log
WHERE chain_seq IS NOT NULL ORDER BY rowid LIMIT 1`

	pruneRecordedSQL = `SELECT COUNT(*) FROM audit_chain_deletes WHERE chain_seq >= ? AND chain_seq < ?`

	pruneForgetDeletesSQL = `DELETE FROM audit_chain_deletes WHERE chain_seq < ?`

	pruneStateSQL = `UPDATE audit_chain_state SET head_seq = ?, head_prev_hash = ?, head_unsigned_recorded = ?,
  head_unsigned_unrecorded = ?, updated_at = ?, seal_kid = ?, sig = ?, prune_owner = NULL
WHERE id = 1 AND head_seq = ? AND tip_seq = ?`
)

func AuditChainActive(ctx context.Context, h *sql.DB) (bool, error) {
	var on bool
	if err := h.QueryRowContext(ctx, auditChainActiveSQL).Scan(&on); err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return false, nil
		}
		return false, err
	}
	return on, nil
}

func deleteAuditPrefixSigned(ctx context.Context, h *sql.DB, signer AuditSigner, cutoffSec *int64, n int64) (int64, error) {
	tx, err := h.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("db.DeleteAuditPrefix: begin: %w", err)
	}
	fail := func(err error) (int64, error) {
		_ = tx.Rollback()
		return 0, err
	}

	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return fail(fmt.Errorf("db.DeleteAuditPrefix: nonce: %w", err))
	}
	if _, err := tx.ExecContext(ctx, pruneOwnerSetSQL, hex.EncodeToString(nonce[:])); err != nil {
		return fail(fmt.Errorf("db.DeleteAuditPrefix: owner: %w", err))
	}
	var st ChainState
	if err := tx.QueryRowContext(ctx, sealStateReadSQL).Scan(&st.HeadSeq, &st.HeadPrevHash, &st.TipSeq,
		&st.TipHash, &st.HeadUnsignedRecorded, &st.HeadUnsignedUnrecorded, &st.TipLost, &st.UpdatedAt,
		&st.SealKID); err != nil {
		return fail(fmt.Errorf("db.DeleteAuditPrefix: state: %w", err))
	}

	f0, _, err := pruneFirstSealed(ctx, tx, st.TipSeq+1, "")
	if err != nil {
		return fail(err)
	}
	next := st
	if f0 > st.HeadSeq {
		var recorded int64
		if err := tx.QueryRowContext(ctx, pruneRecordedSQL, st.HeadSeq, f0).Scan(&recorded); err != nil {
			return fail(fmt.Errorf("db.DeleteAuditPrefix: count recorded: %w", err))
		}
		next.HeadUnsignedRecorded += recorded
		next.HeadUnsignedUnrecorded += (f0 - st.HeadSeq) - recorded
	}

	var res sql.Result
	if cutoffSec == nil {
		res, err = tx.ExecContext(ctx, deleteAuditPrefixSQL, n)
	} else {
		res, err = tx.ExecContext(ctx, deleteAuditPrefixCutoffSQL, *cutoffSec, n)
	}
	if err != nil {
		return fail(fmt.Errorf("db.DeleteAuditPrefix: delete: %w", err))
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		return fail(fmt.Errorf("db.DeleteAuditPrefix: affected: %w", err))
	}
	if deleted == 0 {
		return fail(nil)
	}

	newSeq, newPrev, err := pruneFirstSealed(ctx, tx, st.TipSeq+1, st.TipHash)
	if err != nil {
		return fail(err)
	}
	if newSeq > st.HeadSeq {
		next.HeadSeq, next.HeadPrevHash = newSeq, newPrev
	}

	if _, err := tx.ExecContext(ctx, pruneForgetDeletesSQL, next.HeadSeq); err != nil {
		return fail(fmt.Errorf("db.DeleteAuditPrefix: forget: %w", err))
	}

	next.UpdatedAt = time.Now().Unix()
	next.SealKID = signer.KeyID()
	sig := hex.EncodeToString(signer.Sign(next.StateBytes()))
	r, err := tx.ExecContext(ctx, pruneStateSQL, next.HeadSeq, next.HeadPrevHash, next.HeadUnsignedRecorded,
		next.HeadUnsignedUnrecorded, next.UpdatedAt, next.SealKID, sig, st.HeadSeq, st.TipSeq)
	if err != nil {
		return fail(fmt.Errorf("db.DeleteAuditPrefix: sign: %w", err))
	}
	if c, _ := r.RowsAffected(); c != 1 {
		return fail(fmt.Errorf("db.DeleteAuditPrefix: %w", errAuditChainRace))
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("db.DeleteAuditPrefix: commit: %w", err)
	}
	return deleted, nil
}

func pruneFirstSealed(ctx context.Context, tx *sql.Tx, noneSeq int64, noneHash string) (int64, string, error) {
	var (
		seq  int64
		prev string
	)
	err := tx.QueryRowContext(ctx, pruneFirstSealedSQL).Scan(&seq, &prev)
	switch {
	case err == nil:
		return seq, prev, nil
	case errors.Is(err, sql.ErrNoRows):
		return noneSeq, noneHash, nil
	default:
		return 0, "", fmt.Errorf("db.DeleteAuditPrefix: first sealed row: %w", err)
	}
}
