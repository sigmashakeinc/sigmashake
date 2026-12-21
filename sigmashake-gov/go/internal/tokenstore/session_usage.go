package tokenstore

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
)

const SessionUsageMaxIDs = 200

type SessionUsageRow struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	TotalTokens      int64
	CostUsd          float64
	Model            string
}

func (s *Store) SessionUsage(ctx context.Context, ids []string) (map[string]SessionUsageRow, error) {
	out := map[string]SessionUsageRow{}
	if len(ids) == 0 {
		return out, nil
	}
	if len(ids) > SessionUsageMaxIDs {
		return nil, fmt.Errorf("tokenstore: %d session ids, the most is %d", len(ids), SessionUsageMaxIDs)
	}
	db, err := s.openActivityDB(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	err = queryUsageGroups(ctx, db, "session_id", args, func(id string, u SessionUsageRow) {
		out[id] = u
	})
	if err != nil {
		return nil, err
	}
	hasParent, err := s.hasParentColumn(ctx, db)
	if err != nil || !hasParent {
		return out, err
	}
	rolled, err := subagentUsage(ctx, db, args)
	if err != nil {
		logRollupFailure(err)
		return out, nil
	}
	rollupFailLogged.Store(false)
	for id, u := range rolled {
		out[id] = addUsageRows(out, id, u)
	}
	return out, nil
}

var rollupFailLogged atomic.Bool

func logRollupFailure(err error) {
	if rollupFailLogged.CompareAndSwap(false, true) {
		log.Printf("tokenstore: subagent roll-up failed, usage has no subagent rows: %v", err)
	}
}

func subagentUsage(ctx context.Context, db *sql.DB, args []any) (map[string]SessionUsageRow, error) {
	rolled := map[string]SessionUsageRow{}
	err := queryUsageGroups(ctx, db, "parent_session_id", args, func(id string, u SessionUsageRow) {
		rolled[id] = u
	})
	if err != nil {
		return nil, err
	}
	return rolled, nil
}

func addUsageRows(out map[string]SessionUsageRow, id string, sub SessionUsageRow) SessionUsageRow {
	own, ok := out[id]
	if !ok {
		return sub
	}
	own.InputTokens += sub.InputTokens
	own.OutputTokens += sub.OutputTokens
	own.CacheReadTokens += sub.CacheReadTokens
	own.CacheWriteTokens += sub.CacheWriteTokens
	own.TotalTokens += sub.TotalTokens
	own.CostUsd += sub.CostUsd
	return own
}

func queryUsageGroups(ctx context.Context, db *sql.DB, keyCol string, args []any,
	add func(id string, u SessionUsageRow)) error {
	rows, err := db.QueryContext(ctx, `
		SELECT `+keyCol+`,
		       COALESCE(SUM(input_tokens), 0),
		       COALESCE(SUM(output_tokens), 0),
		       COALESCE(SUM(cache_read_tokens), 0),
		       COALESCE(SUM(cache_write_5m_tokens + cache_write_1h_tokens), 0),
		       COALESCE(SUM(cost), 0.0),
		       model,
		       MAX(ts)
		FROM events
		WHERE `+keyCol+` IN (`+strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")+`)
		GROUP BY `+keyCol, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var u SessionUsageRow
		var newest int64
		if err := rows.Scan(&id, &u.InputTokens, &u.OutputTokens, &u.CacheReadTokens,
			&u.CacheWriteTokens, &u.CostUsd, &u.Model, &newest); err != nil {
			return err
		}
		u.TotalTokens = u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens
		add(id, u)
	}
	return rows.Err()
}

func (s *Store) hasParentColumn(ctx context.Context, db *sql.DB) (bool, error) {
	if s.parentColumn.Load() {
		return true, nil
	}
	var n int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('events') WHERE name = 'parent_session_id'`).Scan(&n); err != nil {
		return false, err
	}
	if n > 0 {
		s.parentColumn.Store(true)
	}
	return n > 0, nil
}
