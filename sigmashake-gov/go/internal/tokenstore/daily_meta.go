package tokenstore

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
)

const usageRollupEpochQuery = `SELECT value FROM store_meta WHERE key = 'usage_rollup_epoch'`

const eventsAfterQuery = `SELECT COALESCE(MAX(id), 0), COALESCE(MIN(ts), 0), COUNT(*) FROM events WHERE id > ?`

const maxEventIDQuery = `SELECT COALESCE(MAX(id), 0) FROM events`

type EventsTail struct {
	MaxID int64
	MinTs int64
	Count int64
}

func (s *Store) UsageRollupEpoch(ctx context.Context) (int64, error) {
	db, err := s.openActivityDB(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()
	var raw string
	if err := db.QueryRowContext(ctx, usageRollupEpochQuery).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "no such table") {
			return 0, nil
		}
		return 0, err
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, nil
	}
	return n, nil
}

func (s *Store) EventsAfter(ctx context.Context, afterID int64) (EventsTail, error) {
	db, err := s.openActivityDB(ctx)
	if err != nil {
		return EventsTail{}, err
	}
	defer func() { _ = db.Close() }()
	var t EventsTail
	if err := db.QueryRowContext(ctx, eventsAfterQuery, afterID).Scan(&t.MaxID, &t.MinTs, &t.Count); err != nil {
		return EventsTail{}, err
	}
	return t, nil
}

func (s *Store) MaxEventID(ctx context.Context) (int64, error) {
	db, err := s.openActivityDB(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()
	var id int64
	if err := db.QueryRowContext(ctx, maxEventIDQuery).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}
