package db

import (
	"context"
	"database/sql"
	"fmt"
	"math"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
)

const (
	chainVerifyBatch     = 1000
	chainVerifyMaxRanges = 100
)

type ChainRange struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

type RowsReport struct {
	Rows     int64  `json:"rows"`
	FirstSeq int64  `json:"first_seq"`
	LastSeq  int64  `json:"last_seq"`
	LastHash string `json:"last_hash"`

	ContentMismatch     int64 `json:"content_mismatch"`
	ContentUnverifiable int64 `json:"content_unverifiable"`
	ChainBreaks         int64 `json:"chain_breaks"`
	GapsRecorded        int64 `json:"gaps_recorded"`
	GapsUnrecorded      int64 `json:"gaps_unrecorded"`

	ContentMismatchRanges     []ChainRange `json:"content_mismatch_ranges,omitempty"`
	ContentUnverifiableRanges []ChainRange `json:"content_unverifiable_ranges,omitempty"`
	ChainBreakRanges          []ChainRange `json:"chain_break_ranges,omitempty"`
	GapRecordedRanges         []ChainRange `json:"gap_recorded_ranges,omitempty"`
	GapUnrecordedRanges       []ChainRange `json:"gap_unrecorded_ranges,omitempty"`
	RangesTruncated           bool         `json:"ranges_truncated,omitempty"`
}

func (r RowsReport) Clean() bool {
	return r.ContentMismatch == 0 && r.ChainBreaks == 0 && r.GapsRecorded == 0 && r.GapsUnrecorded == 0
}

func addRange(rs *[]ChainRange, truncated *bool, from, to int64) {
	if n := len(*rs); n > 0 && (*rs)[n-1].To != math.MaxInt64 && (*rs)[n-1].To+1 == from {
		(*rs)[n-1].To = to
		return
	}
	if len(*rs) >= chainVerifyMaxRanges {
		*truncated = true
		return
	}
	*rs = append(*rs, ChainRange{From: from, To: to})
}

const (
	verifyRowsSQL = `SELECT rowid, chain_seq, COALESCE(prev_hash, ''), COALESCE(row_hash, ''), id, tool, input,
  rule_id, decision, timestamp, duration_ns, rules_evaluated, client, session_id, user_id, rule_source,
  rule_source_file, shadowed_rule_ids, adapter_version, client_ip, lines_added, lines_removed, adapter_origin
FROM audit_log WHERE chain_seq IS NOT NULL AND (chain_seq, rowid) > (?, ?)
ORDER BY chain_seq, rowid LIMIT ?`

	verifyDeletesSQL = `SELECT COUNT(*), COALESCE(MAX(CASE WHEN chain_seq = ? THEN row_hash END), '')
FROM audit_chain_deletes WHERE chain_seq >= ? AND chain_seq < ?`
)

type chainWalk struct {
	rep      RowsReport
	havePrev bool
	prevSeq  int64
	prevHash string
}

func (d *DB) VerifyChainRows(ctx context.Context) (RowsReport, error) {
	if d.sql == nil {
		return RowsReport{}, fmt.Errorf("db.VerifyChainRows: no database handle")
	}
	rd := d.ReadSQLCtx(ctx)
	var w chainWalk
	afterSeq, afterRowid := int64(math.MinInt64), int64(math.MinInt64)
	for {
		if err := ctx.Err(); err != nil {
			return RowsReport{}, err
		}
		n, seq, rowid, err := w.walkBatch(ctx, rd, afterSeq, afterRowid)
		if err != nil {
			return RowsReport{}, err
		}
		if n < chainVerifyBatch {
			break
		}
		afterSeq, afterRowid = seq, rowid
	}
	w.rep.LastSeq, w.rep.LastHash = w.prevSeq, w.prevHash
	if !w.havePrev {
		w.rep.LastSeq, w.rep.LastHash = 0, ""
	}
	return w.rep, nil
}

func (w *chainWalk) walkBatch(ctx context.Context, rd *sql.DB, afterSeq, afterRowid int64) (n int, lastSeq, lastRowid int64, err error) {
	rs, err := rd.QueryContext(ctx, verifyRowsSQL, afterSeq, afterRowid, chainVerifyBatch)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("db.VerifyChainRows: read rows: %w", err)
	}
	type rowCheck struct {
		row    ChainRow
		stored string
		rowid  int64
	}
	var page []rowCheck
	for rs.Next() {
		var c rowCheck
		r := &c.row
		if err := rs.Scan(&c.rowid, &r.ChainSeq, &r.PrevHash, &c.stored, &r.ID, &r.Tool, &r.Input, &r.RuleID,
			&r.Decision, &r.Timestamp, &r.DurationNS, &r.RulesEvaluated, &r.Client, &r.SessionID, &r.UserID,
			&r.RuleSource, &r.RuleSourceFile, &r.ShadowedRuleIDs, &r.AdapterVersion, &r.ClientIP,
			&r.LinesAdded, &r.LinesRemoved, &r.AdapterOrigin); err != nil {
			_ = rs.Close()
			return 0, 0, 0, fmt.Errorf("db.VerifyChainRows: scan: %w", err)
		}
		page = append(page, c)
	}
	if err := rs.Err(); err != nil {
		_ = rs.Close()
		return 0, 0, 0, fmt.Errorf("db.VerifyChainRows: rows: %w", err)
	}
	_ = rs.Close()

	for _, c := range page {
		if err := w.check(ctx, rd, c.row, c.stored); err != nil {
			return 0, 0, 0, err
		}
		lastSeq, lastRowid = c.row.ChainSeq, c.rowid
	}
	return len(page), lastSeq, lastRowid, nil
}

func (w *chainWalk) check(ctx context.Context, rd *sql.DB, r ChainRow, stored string) error {
	rep := &w.rep
	seq := r.ChainSeq
	rep.Rows++
	if rep.Rows == 1 {
		rep.FirstSeq = seq
	}

	if auditcrypt.IsCiphertext(r.Input) {
		rep.ContentUnverifiable++
		addRange(&rep.ContentUnverifiableRanges, &rep.RangesTruncated, seq, seq)
	} else if r.Hash() != stored {
		rep.ContentMismatch++
		addRange(&rep.ContentMismatchRanges, &rep.RangesTruncated, seq, seq)
	}

	if w.havePrev {
		switch {
		case seq == w.prevSeq+1:
			if r.PrevHash != w.prevHash {
				w.chainBreak(seq)
			}
		case seq <= w.prevSeq:
			w.chainBreak(seq)
		default:
			if err := w.gap(ctx, rd, seq, r.PrevHash); err != nil {
				return err
			}
		}
	}
	w.havePrev, w.prevSeq, w.prevHash = true, seq, stored
	return nil
}

func (w *chainWalk) chainBreak(seq int64) {
	w.rep.ChainBreaks++
	addRange(&w.rep.ChainBreakRanges, &w.rep.RangesTruncated, seq, seq)
}

func (w *chainWalk) gap(ctx context.Context, rd *sql.DB, seq int64, prevHash string) error {
	from, to := w.prevSeq+1, seq-1
	var recorded int64
	var lastHash string
	if err := rd.QueryRowContext(ctx, verifyDeletesSQL, to, from, seq).Scan(&recorded, &lastHash); err != nil {
		return fmt.Errorf("db.VerifyChainRows: recorded deletes: %w", err)
	}
	missing := uint64(seq) - uint64(w.prevSeq) - 1
	if uint64(recorded) == missing && lastHash != "" && lastHash == prevHash {
		w.rep.GapsRecorded++
		addRange(&w.rep.GapRecordedRanges, &w.rep.RangesTruncated, from, to)
		return nil
	}
	w.rep.GapsUnrecorded++
	addRange(&w.rep.GapUnrecordedRanges, &w.rep.RangesTruncated, from, to)
	return nil
}
