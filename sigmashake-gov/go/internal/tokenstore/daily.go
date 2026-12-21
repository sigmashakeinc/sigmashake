package tokenstore

import (
	"context"
	"time"
)

const dailyBucketMs = 15 * 60 * 1000

const dailyTokensQuery = `SELECT ts / 900000, COALESCE(SUM(` + activityTokensExpr + `), 0) FROM events WHERE ts >= ? GROUP BY ts / 900000`

func (s *Store) DBFilePath() string { return s.dbPath() }

func (s *Store) DailyTokens(ctx context.Context, fromMs int64, loc *time.Location) (map[string]int64, error) {
	if loc == nil {
		loc = time.Local
	}
	db, err := s.openActivityDB(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	rows, err := db.QueryContext(ctx, dailyTokensQuery, fromMs)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int64{}
	for rows.Next() {
		var bucket, tokens int64
		if err := rows.Scan(&bucket, &tokens); err != nil {
			return nil, err
		}
		day := time.UnixMilli(bucket * dailyBucketMs).In(loc).Format("2006-01-02")
		out[day] += tokens
	}
	return out, rows.Err()
}
