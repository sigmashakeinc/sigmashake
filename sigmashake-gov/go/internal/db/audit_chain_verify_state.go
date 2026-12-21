package db

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

const (
	StateSigValid      = "valid"
	StateSigInvalid    = "invalid"
	StateSigUnknownKey = "unknown_key"
	StateSigMissing    = "missing"
)

const (
	HeadOK            = "ok"
	HeadMismatch      = "head_mismatch"
	HeadMovedUnsigned = "head_moved_unsigned"
	HeadResurrected   = "head_resurrected"
)

const (
	TipOK         = "ok"
	TipMismatch   = "tip_mismatch"
	TipRowsBeyond = "rows_beyond_tip"
	TipMissing    = "tip_missing"
)

type StateReport struct {
	Active bool `json:"active"`

	Sig     string `json:"sig,omitempty"`
	SealKID string `json:"seal_kid,omitempty"`

	HeadSeq      int64  `json:"head_seq"`
	HeadPrevHash string `json:"head_prev_hash,omitempty"`
	TipSeq       int64  `json:"tip_seq"`
	TipHash      string `json:"tip_hash,omitempty"`

	Head                   string `json:"head,omitempty"`
	HeadMovedRecorded      int64  `json:"head_moved_recorded"`
	HeadMovedUnrecorded    int64  `json:"head_moved_unrecorded"`
	HeadUnsignedRecorded   int64  `json:"head_unsigned_recorded"`
	HeadUnsignedUnrecorded int64  `json:"head_unsigned_unrecorded"`

	Tip     string `json:"tip,omitempty"`
	TipLost int64  `json:"tip_lost"`

	Unsealed             int64 `json:"unsealed"`
	OldestUnsealedAgeSec int64 `json:"oldest_unsealed_age_sec"`
}

func (r StateReport) Clean() bool {
	if !r.Active {
		return true
	}
	return r.Sig == StateSigValid && r.Head == HeadOK && r.Tip == TipOK && r.TipLost == 0 &&
		r.HeadUnsignedRecorded == 0 && r.HeadUnsignedUnrecorded == 0
}

const (
	verifyStateSQL = `SELECT head_seq, head_prev_hash, tip_seq, tip_hash, head_unsigned_recorded,
  head_unsigned_unrecorded, tip_lost, updated_at, COALESCE(seal_kid, ''), COALESCE(sig, '')
FROM audit_chain_state WHERE id = 1`

	verifyFirstPrevSQL = `SELECT COALESCE(prev_hash, '') FROM audit_log WHERE chain_seq = ? ORDER BY rowid LIMIT 1`

	verifyUnsealedSQL = `SELECT COUNT(*), COALESCE(MIN(timestamp), 0) FROM audit_log WHERE chain_seq IS NULL`
)

func (d *DB) VerifyChainState(ctx context.Context, rows RowsReport, pubs map[string]ed25519.PublicKey) (StateReport, error) {
	return d.verifyChainStateAt(ctx, rows, pubs, time.Now())
}

func (d *DB) verifyChainStateAt(ctx context.Context, rows RowsReport, pubs map[string]ed25519.PublicKey, now time.Time) (StateReport, error) {
	if d.sql == nil {
		return StateReport{}, fmt.Errorf("db.VerifyChainState: no database handle")
	}
	rd := d.ReadSQLCtx(ctx)
	var (
		st  ChainState
		sig string
	)
	err := rd.QueryRowContext(ctx, verifyStateSQL).Scan(&st.HeadSeq, &st.HeadPrevHash, &st.TipSeq, &st.TipHash,
		&st.HeadUnsignedRecorded, &st.HeadUnsignedUnrecorded, &st.TipLost, &st.UpdatedAt, &st.SealKID, &sig)
	var rep StateReport
	switch {
	case stateReadAbsent(err):
		if rows.Rows == 0 {
			return StateReport{}, nil
		}
		rep = StateReport{Active: true, Sig: StateSigMissing, Tip: TipMissing}
	case err != nil:
		return StateReport{}, fmt.Errorf("db.VerifyChainState: read state: %w", err)
	default:
		rep = StateReport{
			Active: true, SealKID: st.SealKID,
			HeadSeq: st.HeadSeq, HeadPrevHash: st.HeadPrevHash, TipSeq: st.TipSeq, TipHash: st.TipHash,
			HeadUnsignedRecorded: st.HeadUnsignedRecorded, HeadUnsignedUnrecorded: st.HeadUnsignedUnrecorded,
			TipLost: st.TipLost,
		}

		raw, derr := hex.DecodeString(sig)
		if derr != nil {
			raw = nil
		}
		switch valid, known := VerifyStateSig(st, raw, pubs); {
		case valid:
			rep.Sig = StateSigValid
		case !known:
			rep.Sig = StateSigUnknownKey
		default:
			rep.Sig = StateSigInvalid
		}

		if err := d.verifyHead(ctx, rd, st, rows, &rep); err != nil {
			return StateReport{}, err
		}
		rep.Tip = verifyTip(st, rows)
	}

	var oldest int64
	if err := rd.QueryRowContext(ctx, verifyUnsealedSQL).Scan(&rep.Unsealed, &oldest); err != nil {
		return StateReport{}, fmt.Errorf("db.VerifyChainState: unsealed: %w", err)
	}
	if rep.Unsealed > 0 {
		if age := now.Unix() - oldest; age > 0 {
			rep.OldestUnsealedAgeSec = age
		}
	}
	return rep, nil
}

func stateReadAbsent(err error) bool {
	return errors.Is(err, sql.ErrNoRows) || isNoSuchTable(err)
}

func (d *DB) verifyHead(ctx context.Context, rd *sql.DB, st ChainState, rows RowsReport, rep *StateReport) error {
	rep.Head = HeadOK
	first := rows.FirstSeq
	if rows.Rows == 0 {
		first = st.TipSeq + 1
		if first <= st.HeadSeq {
			return nil
		}
		return d.verifyHeadMoved(ctx, rd, st, first, rep)
	}
	switch {
	case first == st.HeadSeq:
		var prev string
		if err := rd.QueryRowContext(ctx, verifyFirstPrevSQL, first).Scan(&prev); err != nil {
			return fmt.Errorf("db.VerifyChainState: first row: %w", err)
		}
		if prev != st.HeadPrevHash {
			rep.Head = HeadMismatch
		}
	case first > st.HeadSeq:
		return d.verifyHeadMoved(ctx, rd, st, first, rep)
	default:
		rep.Head = HeadResurrected
	}
	return nil
}

func (d *DB) verifyHeadMoved(ctx context.Context, rd *sql.DB, st ChainState, first int64, rep *StateReport) error {
	var recorded int64
	if err := rd.QueryRowContext(ctx, verifyDeletesCountSQL, st.HeadSeq, first).Scan(&recorded); err != nil {
		return fmt.Errorf("db.VerifyChainState: recorded deletes: %w", err)
	}
	rep.Head = HeadMovedUnsigned
	rep.HeadMovedRecorded = recorded
	rep.HeadMovedUnrecorded = (first - st.HeadSeq) - recorded
	return nil
}

const verifyDeletesCountSQL = `SELECT COUNT(*) FROM audit_chain_deletes WHERE chain_seq >= ? AND chain_seq < ?`

func verifyTip(st ChainState, rows RowsReport) string {
	if rows.Rows == 0 {
		if st.TipSeq == 0 || st.HeadSeq > st.TipSeq {
			return TipOK
		}
		return TipMissing
	}
	switch {
	case rows.LastSeq == st.TipSeq:
		if rows.LastHash != st.TipHash {
			return TipMismatch
		}
		return TipOK
	case rows.LastSeq > st.TipSeq:
		return TipRowsBeyond
	default:
		return TipMissing
	}
}
