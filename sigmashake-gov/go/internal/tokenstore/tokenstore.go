package tokenstore

import (
	"database/sql"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

var rateWindows = []int64{60, 300, 900, 3600}

type Totals struct {
	InputTokens        int64   `json:"inputTokens"`
	OutputTokens       int64   `json:"outputTokens"`
	CacheReadTokens    int64   `json:"cacheReadTokens"`
	CacheWrite5mTokens int64   `json:"cacheWrite5mTokens"`
	CacheWrite1hTokens int64   `json:"cacheWrite1hTokens"`
	TotalTokens        int64   `json:"totalTokens"`
	CostUsd            float64 `json:"costUsd"`
}

type RateBucket struct {
	WindowSec       int64   `json:"windowSec"`
	Messages        int64   `json:"messages"`
	Tokens          int64   `json:"tokens"`
	Cost            float64 `json:"cost"`
	TokensPerMinute float64 `json:"tokensPerMinute"`
	CostPerHour     float64 `json:"costPerHour"`
	ActiveSessions  int64   `json:"activeSessions"`
}

type ModelRow struct {
	Model              string  `json:"model"`
	InputTokens        int64   `json:"inputTokens"`
	OutputTokens       int64   `json:"outputTokens"`
	CacheReadTokens    int64   `json:"cacheReadTokens"`
	CacheWrite5mTokens int64   `json:"cacheWrite5mTokens"`
	CacheWrite1hTokens int64   `json:"cacheWrite1hTokens"`
	TotalTokens        int64   `json:"totalTokens"`
	CostUsd            float64 `json:"costUsd"`
}

type Snapshot struct {
	Source  string       `json:"source"`
	Totals  Totals       `json:"totals"`
	Rate    []RateBucket `json:"rate"`
	ByModel []ModelRow   `json:"byModel"`
}

type Store struct {
	NowMs        func() int64
	openFn       func(path string) (*sql.DB, error)
	cachedAt     int64
	mu           sync.Mutex
	cached       Snapshot
	DBPath       string
	cachedP      string
	parentColumn atomic.Bool
	hasCache     bool
}

const cacheTTLMs = 45_000

var Default = &Store{}

func (s *Store) dbPath() string {
	if s.DBPath != "" {
		return s.DBPath
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".sigmashake", "tokens.sqlite")
}

func (s *Store) nowMs() int64 {
	if s.NowMs != nil {
		return s.NowMs()
	}
	return time.Now().UnixMilli()
}

func unavailable() Snapshot {
	return Snapshot{
		Source:  "unavailable",
		Totals:  Totals{},
		Rate:    []RateBucket{},
		ByModel: []ModelRow{},
	}
}

func (s *Store) Get() Snapshot {
	path := s.dbPath()
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowMs()
	if s.hasCache && s.cachedP == path && now >= s.cachedAt && now-s.cachedAt < cacheTTLMs {
		return s.cached
	}
	snap, ok := s.load(path, now)
	if ok {
		s.cached, s.cachedAt, s.cachedP, s.hasCache = snap, now, path, true
	} else {
		s.hasCache = false
	}
	return snap
}

func (s *Store) load(path string, now int64) (Snapshot, bool) {
	if _, err := os.Stat(path); err != nil {
		return unavailable(), false
	}

	open := s.openFn
	if open == nil {
		open = openReadOnly
	}
	db, err := open(path)
	if err != nil {
		return unavailable(), false
	}
	defer func() { _ = db.Close() }()

	var count int
	err = db.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='events'`,
	).Scan(&count)
	if err != nil {
		return unavailable(), false
	}
	if count == 0 {
		return unavailable(), true
	}

	totals, e1 := s.queryTotals(db)
	rate, e2 := s.queryRate(db, now)
	byModel, e3 := s.queryByModel(db)

	return Snapshot{
		Source:  "tokens.sqlite",
		Totals:  totals,
		Rate:    rate,
		ByModel: byModel,
	}, e1 == nil && e2 == nil && e3 == nil
}

func (s *Store) queryTotals(db *sql.DB) (Totals, error) {
	var t Totals
	err := db.QueryRow(`
		SELECT
			COALESCE(SUM(input_tokens), 0),
			COALESCE(SUM(output_tokens), 0),
			COALESCE(SUM(cache_read_tokens), 0),
			COALESCE(SUM(cache_write_5m_tokens), 0),
			COALESCE(SUM(cache_write_1h_tokens), 0),
			COALESCE(SUM(cost), 0.0)
		FROM events
	`).Scan(
		&t.InputTokens, &t.OutputTokens, &t.CacheReadTokens,
		&t.CacheWrite5mTokens, &t.CacheWrite1hTokens, &t.CostUsd,
	)
	if err != nil {
		return Totals{}, err
	}
	t.TotalTokens = t.InputTokens + t.OutputTokens + t.CacheReadTokens +
		t.CacheWrite5mTokens + t.CacheWrite1hTokens
	return t, nil
}

func (s *Store) queryRate(db *sql.DB, nowMs int64) ([]RateBucket, error) {
	buckets := make([]RateBucket, 0, len(rateWindows))
	var firstErr error
	for _, windowSec := range rateWindows {
		fromMs := nowMs - windowSec*1000
		bucket, err := s.queryRateWindow(db, windowSec, fromMs)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		buckets = append(buckets, bucket)
	}
	return buckets, firstErr
}

func (s *Store) queryRateWindow(db *sql.DB, windowSec, fromMs int64) (RateBucket, error) {
	b := RateBucket{WindowSec: windowSec}
	row := db.QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(input_tokens + output_tokens + cache_read_tokens +
			             cache_write_5m_tokens + cache_write_1h_tokens), 0),
			COALESCE(SUM(cost), 0.0),
			COUNT(DISTINCT session_id)
		FROM events
		WHERE ts >= ?
	`, fromMs)
	if err := row.Scan(&b.Messages, &b.Tokens, &b.Cost, &b.ActiveSessions); err != nil {
		return b, err
	}
	secF := float64(windowSec)
	b.TokensPerMinute = float64(b.Tokens) / (secF / 60.0)
	b.CostPerHour = b.Cost * (3600.0 / secF)
	b.TokensPerMinute = math.Round(b.TokensPerMinute*1000) / 1000
	b.CostPerHour = math.Round(b.CostPerHour*1_000_000) / 1_000_000
	return b, nil
}

func (s *Store) queryByModel(db *sql.DB) ([]ModelRow, error) {
	rows, err := db.Query(`
		SELECT
			model,
			COALESCE(SUM(input_tokens), 0),
			COALESCE(SUM(output_tokens), 0),
			COALESCE(SUM(cache_read_tokens), 0),
			COALESCE(SUM(cache_write_5m_tokens), 0),
			COALESCE(SUM(cache_write_1h_tokens), 0),
			COALESCE(SUM(cost), 0.0)
		FROM events
		GROUP BY model
		ORDER BY SUM(cost) DESC
	`)
	if err != nil {
		return []ModelRow{}, err
	}
	defer func() { _ = rows.Close() }()

	var result []ModelRow
	for rows.Next() {
		var m ModelRow
		if err := rows.Scan(
			&m.Model, &m.InputTokens, &m.OutputTokens, &m.CacheReadTokens,
			&m.CacheWrite5mTokens, &m.CacheWrite1hTokens, &m.CostUsd,
		); err != nil {
			continue
		}
		m.TotalTokens = m.InputTokens + m.OutputTokens + m.CacheReadTokens +
			m.CacheWrite5mTokens + m.CacheWrite1hTokens
		result = append(result, m)
	}
	if result == nil {
		return []ModelRow{}, rows.Err()
	}
	return result, rows.Err()
}
