package tokenstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const (
	ContextWindowDefault = 200_000
	ContextWindow1M      = 1_000_000

	contextWindow1MMarker = "[1m]"
)

func ContextPct(model string, tokens int64) float64 {
	window := float64(ContextWindowDefault)
	if strings.Contains(strings.ToLower(model), contextWindow1MMarker) {
		window = ContextWindow1M
	}
	pct := float64(tokens) / window * 100
	switch {
	case pct < 0:
		return 0
	case pct > 100:
		return 100
	}
	return pct
}

func (s *Store) SessionContextPct(ctx context.Context, ids []string) (map[string]float64, error) {
	out := map[string]float64{}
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

	stmt, err := db.PrepareContext(ctx, `
		SELECT model, input_tokens + cache_read_tokens + cache_write_5m_tokens + cache_write_1h_tokens
		FROM events
		WHERE session_id = ? AND source = 'claude'
		ORDER BY ts DESC, id DESC
		LIMIT 1`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stmt.Close() }()
	for _, id := range ids {
		var model string
		var tokens int64
		switch err := stmt.QueryRowContext(ctx, id).Scan(&model, &tokens); {
		case errors.Is(err, sql.ErrNoRows):
			continue
		case err != nil:
			return nil, err
		}
		out[id] = ContextPct(model, tokens)
	}
	return out, nil
}
