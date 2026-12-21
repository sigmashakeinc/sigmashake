package db

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

var ErrNoTipLoss = errors.New("db: audit seal: no lost chain tip")

func IsAuditChainRace(err error) bool { return errors.Is(err, errAuditChainRace) }

const (
	tipLossLastSQL = `SELECT chain_seq, COALESCE(row_hash, '') FROM audit_log
WHERE chain_seq IS NOT NULL AND chain_seq >= ? AND chain_seq < ? ORDER BY chain_seq DESC, rowid DESC LIMIT 1`

	tipLossCASSQL = `UPDATE audit_chain_state SET tip_seq = ?, tip_hash = ?, tip_lost = ?, updated_at = ?, seal_kid = ?, sig = ?
WHERE id = 1 AND tip_seq = ? AND head_seq = ? AND tip_lost = ?`
)

func (d *DB) AcknowledgeTipLoss(ctx context.Context) error {
	if d.ro || d.sql == nil {
		return errReadOnlyHandle
	}
	signer := CurrentAuditSigner()
	if signer == nil {
		return ErrNoSigner
	}
	rd := d.ReadSQLCtx(ctx)
	st, present, err := sealReadState(ctx, rd)
	if err != nil {
		return err
	}
	if !present {
		return ErrNoTipLoss
	}
	if _, err := sealStartRowid(ctx, rd, st); err == nil {
		return ErrNoTipLoss
	} else if !errors.Is(err, ErrChainTipMissing) {
		return err
	}
	next := st
	next.TipSeq, next.TipHash = st.HeadSeq-1, st.HeadPrevHash
	var seq int64
	var hash string
	switch err := rd.QueryRowContext(ctx, tipLossLastSQL, st.HeadSeq, st.TipSeq).Scan(&seq, &hash); {
	case err == nil:
		next.TipSeq, next.TipHash = seq, hash
	case !errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("db.AcknowledgeTipLoss: last present row: %w", err)
	}
	next.TipLost = st.TipLost + 1
	next.UpdatedAt = time.Now().Unix()
	next.SealKID = signer.KeyID()
	sig := hex.EncodeToString(signer.Sign(next.StateBytes()))
	res, err := d.sql.ExecContext(ctx, tipLossCASSQL, next.TipSeq, next.TipHash, next.TipLost, next.UpdatedAt,
		next.SealKID, sig, st.TipSeq, st.HeadSeq, st.TipLost)
	if err != nil {
		return fmt.Errorf("db.AcknowledgeTipLoss: state: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("db.AcknowledgeTipLoss: %w", errAuditChainRace)
	}
	return nil
}
