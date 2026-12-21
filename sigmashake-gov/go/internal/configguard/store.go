package configguard

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
)

const (
	rowKindBaseline = "baseline"
	rowKindDrift    = "drift"
)

const (
	statePresent = "present"
	stateAbsent  = "absent"
)

const (
	statusOK    = "ok"
	statusDrift = "drift"
)

type Severity string

const (
	SeverityWarning  Severity = "warning"
	SeverityCritical Severity = "critical"
)

type DriftKind string

const (
	DriftModified   DriftKind = "modified"
	DriftCreated    DriftKind = "created"
	DriftDeleted    DriftKind = "deleted"
	DriftPermission DriftKind = "permission"
)

type store struct {
	db     *db.DB
	domain Domain

	hc healthCache
}

func newStore(database *db.DB, domain Domain) *store {
	if domain == "" {
		domain = DomainConfig
	}
	return &store{db: database, domain: domain}
}

func (s *store) dom() string {
	if s == nil || s.domain == "" {
		return string(DomainConfig)
	}
	return string(s.domain)
}

func (s *store) sqlDB() *sql.DB {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.SQLDB()
}

type baseline struct {
	Path           string
	SHA256Baseline string
	SHA256Last     string
	Size           int64
	Mode           int64
	Kind           Kind
	Harness        Harness
	State          string
	Status         string
	TamperCount    int64
	CreatedAt      int64
	LastCheckAt    int64

	MTimeNS   int64  `json:"-"`
	LastState string `json:"-"`
}

func (s *store) baselineID(path string) string {
	if s != nil && s.domain == DomainMemory {
		return "mem:b:" + path
	}
	return "b:" + path
}

func (s *store) UpsertBaseline(ctx context.Context, b baseline) error {
	sdb := s.sqlDB()
	if sdb == nil {
		return nil
	}
	defer s.hc.invalidate()
	_, err := sdb.ExecContext(ctx, `
		INSERT INTO config_integrity (
			id, row_kind, path, sha256_baseline, sha256_last, size, mode,
			kind, harness, state, status, tamper_count,
			timestamp_created, timestamp_last_check, drift_kind, severity, resolved, domain
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', '', 0, ?)
		ON CONFLICT(id) DO UPDATE SET
			sha256_baseline      = excluded.sha256_baseline,
			sha256_last          = excluded.sha256_last,
			size                 = excluded.size,
			mode                 = excluded.mode,
			kind                 = excluded.kind,
			harness              = excluded.harness,
			state                = excluded.state,
			status               = excluded.status,
			tamper_count         = excluded.tamper_count,
			timestamp_last_check = excluded.timestamp_last_check`,
		s.baselineID(b.Path), rowKindBaseline, b.Path, b.SHA256Baseline, b.SHA256Last,
		b.Size, b.Mode, string(b.Kind), string(b.Harness), b.State, b.Status,
		b.TamperCount, b.CreatedAt, b.LastCheckAt, s.dom(),
	)
	if err != nil {
		return fmt.Errorf("configguard: upsert baseline %q: %w", b.Path, err)
	}
	return nil
}

func (s *store) UpdateAfterCheck(ctx context.Context, path, sha256Last, state, status string, lastCheckMs int64) error {
	sdb := s.sqlDB()
	if sdb == nil {
		return nil
	}
	_, err := sdb.ExecContext(ctx, `
		UPDATE config_integrity
		SET sha256_last = ?, state = ?, status = ?, timestamp_last_check = ?
		WHERE id = ? AND row_kind = ? AND domain = ?`,
		sha256Last, state, status, lastCheckMs, s.baselineID(path), rowKindBaseline, s.dom(),
	)
	if err != nil {
		return fmt.Errorf("configguard: update-after-check %q: %w", path, err)
	}
	return nil
}

func (s *store) LoadBaselines(ctx context.Context) (map[string]baseline, error) {
	out := make(map[string]baseline)
	sdb := s.sqlDB()
	if sdb == nil {
		return out, nil
	}
	rows, err := sdb.QueryContext(ctx, `
		SELECT path, sha256_baseline, sha256_last, size, mode, kind, harness,
		       state, status, tamper_count, timestamp_created, timestamp_last_check
		FROM config_integrity
		WHERE row_kind = ? AND domain = ?`, rowKindBaseline, s.dom())
	if err != nil {
		return out, fmt.Errorf("configguard: load baselines: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var b baseline
		var kind, harness string
		if err := rows.Scan(&b.Path, &b.SHA256Baseline, &b.SHA256Last, &b.Size,
			&b.Mode, &kind, &harness, &b.State, &b.Status, &b.TamperCount,
			&b.CreatedAt, &b.LastCheckAt); err != nil {
			return out, fmt.Errorf("configguard: scan baseline: %w", err)
		}
		b.Kind = Kind(kind)
		b.Harness = Harness(harness)
		out[b.Path] = b
	}
	return out, rows.Err()
}

func (s *store) MarkDrift(ctx context.Context, eventID, path string, dk DriftKind, sev Severity,
	oldHash, newHash, state string, nowMs int64) error {
	sdb := s.sqlDB()
	if sdb == nil {
		return nil
	}
	defer s.hc.invalidate()
	tx, err := sdb.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("configguard: mark-drift begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if sev == SeverityCritical {
		if _, err := tx.ExecContext(ctx, `
			UPDATE config_integrity SET resolved = 1, timestamp_last_check = ?
			WHERE row_kind = ? AND path = ? AND resolved = 0 AND domain = ?`,
			nowMs, rowKindDrift, path, s.dom(),
		); err != nil {
			return fmt.Errorf("configguard: supersede prior drift: %w", err)
		}
	} else {
		if _, err := tx.ExecContext(ctx, `
			UPDATE config_integrity SET resolved = 1, timestamp_last_check = ?
			WHERE row_kind = ? AND path = ? AND resolved = 0 AND severity != ? AND domain = ?`,
			nowMs, rowKindDrift, path, SeverityCritical, s.dom(),
		); err != nil {
			return fmt.Errorf("configguard: supersede prior drift: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO config_integrity (
			id, row_kind, path, sha256_baseline, sha256_last, size, mode,
			kind, harness, state, status, tamper_count,
			timestamp_created, timestamp_last_check, drift_kind, severity, resolved, domain
		) VALUES (?, ?, ?, ?, ?, 0, 0, '', '', ?, 'drift', 0, ?, ?, ?, ?, 0, ?)`,
		eventID, rowKindDrift, path, oldHash, newHash, state, nowMs, nowMs,
		string(dk), string(sev), s.dom(),
	); err != nil {
		return fmt.Errorf("configguard: insert drift event: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE config_integrity
		SET status = 'drift', sha256_last = ?, state = ?,
		    tamper_count = tamper_count + 1, timestamp_last_check = ?
		WHERE id = ? AND row_kind = ? AND domain = ?`,
		newHash, state, nowMs, s.baselineID(path), rowKindBaseline, s.dom(),
	); err != nil {
		return fmt.Errorf("configguard: bump baseline on drift: %w", err)
	}

	return tx.Commit()
}

func (s *store) ResolveDrift(ctx context.Context, path string, nowMs int64) error {
	sdb := s.sqlDB()
	if sdb == nil {
		return nil
	}
	defer s.hc.invalidate()
	if _, err := sdb.ExecContext(ctx, `
		UPDATE config_integrity SET resolved = 1
		WHERE row_kind = ? AND path = ? AND resolved = 0 AND domain = ?`,
		rowKindDrift, path, s.dom()); err != nil {
		return fmt.Errorf("configguard: resolve drift events %q: %w", path, err)
	}
	if _, err := sdb.ExecContext(ctx, `
		UPDATE config_integrity SET status = 'ok', timestamp_last_check = ?
		WHERE id = ? AND row_kind = ? AND domain = ?`,
		nowMs, s.baselineID(path), rowKindBaseline, s.dom()); err != nil {
		return fmt.Errorf("configguard: clear baseline status %q: %w", path, err)
	}
	return nil
}

type driftSummary struct {
	kind     DriftKind
	severity Severity
	atMs     int64
}

func (s *store) LatestOpenDriftByPath(ctx context.Context) map[string]driftSummary {
	out := make(map[string]driftSummary)
	sdb := s.sqlDB()
	if sdb == nil {
		return out
	}
	rows, err := sdb.QueryContext(ctx, `
		SELECT path, drift_kind, severity, MAX(timestamp_created) AS at
		FROM config_integrity
		WHERE row_kind = ? AND resolved = 0 AND domain = ?
		GROUP BY path`, rowKindDrift, s.dom())
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var path, kind, sev string
		var at int64
		if err := rows.Scan(&path, &kind, &sev, &at); err != nil {
			return out
		}
		out[path] = driftSummary{kind: DriftKind(kind), severity: Severity(sev), atMs: at}
	}
	return out
}

func (s *store) DriftCountsByPath(ctx context.Context) map[string]int {
	out := make(map[string]int)
	sdb := s.sqlDB()
	if sdb == nil {
		return out
	}
	rows, err := sdb.QueryContext(ctx, `
		SELECT path, COUNT(*) FROM config_integrity
		WHERE row_kind = ? AND domain = ? GROUP BY path`, rowKindDrift, s.dom())
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		var n int
		if err := rows.Scan(&path, &n); err != nil {
			return out
		}
		out[path] = n
	}
	return out
}

type driftHistoryRow struct {
	oldHash  string
	newHash  string
	kind     string
	severity string
	state    string
	atMs     int64
}

func (s *store) DriftHistory(ctx context.Context, path string) []driftHistoryRow {
	var out []driftHistoryRow
	sdb := s.sqlDB()
	if sdb == nil {
		return out
	}
	rows, err := sdb.QueryContext(ctx, `
		SELECT sha256_baseline, sha256_last, drift_kind, severity, state, timestamp_created
		FROM config_integrity
		WHERE row_kind = ? AND path = ? AND domain = ?
		ORDER BY timestamp_created ASC`, rowKindDrift, path, s.dom())
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var r driftHistoryRow
		if err := rows.Scan(&r.oldHash, &r.newHash, &r.kind, &r.severity, &r.state, &r.atMs); err != nil {
			return out
		}
		out = append(out, r)
	}
	return out
}

func (s *store) AutoAdvanceBaseline(ctx context.Context, eventID, path string, dk DriftKind, sev Severity,
	oldHash, newHash, state string, nowMs int64, silent bool) error {
	sdb := s.sqlDB()
	if sdb == nil {
		return nil
	}
	defer s.hc.invalidate()
	_ = silent

	tx, err := sdb.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("configguard: auto-advance begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO config_integrity (
			id, row_kind, path, sha256_baseline, sha256_last, size, mode,
			kind, harness, state, status, tamper_count,
			timestamp_created, timestamp_last_check, drift_kind, severity, resolved, domain
		) VALUES (?, ?, ?, ?, ?, 0, 0, '', '', ?, 'drift', 0, ?, ?, ?, ?, 1, ?)`,
		eventID, rowKindDrift, path, oldHash, newHash, state, nowMs, nowMs,
		string(dk), string(sev), s.dom(),
	); err != nil {
		return fmt.Errorf("configguard: auto-advance insert drift: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE config_integrity
		SET sha256_baseline      = ?,
		    sha256_last          = ?,
		    state                = ?,
		    status               = 'ok',
		    tamper_count         = tamper_count + 1,
		    timestamp_last_check = ?
		WHERE id = ? AND row_kind = ? AND domain = ?`,
		newHash, newHash, state, nowMs, s.baselineID(path), rowKindBaseline, s.dom(),
	); err != nil {
		return fmt.Errorf("configguard: auto-advance baseline: %w", err)
	}

	return tx.Commit()
}

func (s *store) PruneResolvedWarnings(ctx context.Context, olderThanMs int64) (int64, error) {
	sdb := s.sqlDB()
	if sdb == nil {
		return 0, nil
	}
	defer s.hc.invalidate()
	res, err := sdb.ExecContext(ctx, `
		DELETE FROM config_integrity
		WHERE row_kind  = ?
		  AND resolved  = 1
		  AND severity  = ?
		  AND timestamp_created < ?
		  AND domain    = ?`,
		rowKindDrift, string(SeverityWarning), olderThanMs, s.dom(),
	)
	if err != nil {
		return 0, fmt.Errorf("configguard: prune resolved warnings: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

type healthCounts struct {
	baselineCount     int
	driftOpen         int
	driftCriticalOpen int
	driftLast24h      int
	lastEventMs       int64
}

func (s *store) HealthCounts(ctx context.Context) healthCounts {
	var hc healthCounts
	sdb := s.sqlDB()
	if sdb == nil {
		return hc
	}
	_ = sdb.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM config_integrity WHERE row_kind = ? AND domain = ?`, rowKindBaseline, s.dom()).
		Scan(&hc.baselineCount)
	_ = sdb.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM config_integrity WHERE row_kind = ? AND resolved = 0 AND domain = ?`, rowKindDrift, s.dom()).
		Scan(&hc.driftOpen)
	_ = sdb.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM config_integrity WHERE row_kind = ? AND resolved = 0 AND severity = ? AND domain = ?`,
		rowKindDrift, SeverityCritical, s.dom()).
		Scan(&hc.driftCriticalOpen)
	since := time.Now().Add(-24 * time.Hour).UnixMilli()
	_ = sdb.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM config_integrity WHERE row_kind = ? AND timestamp_created >= ? AND domain = ?`,
		rowKindDrift, since, s.dom()).Scan(&hc.driftLast24h)
	var last sql.NullInt64
	_ = sdb.QueryRowContext(ctx,
		`SELECT MAX(timestamp_created) FROM config_integrity WHERE row_kind = ? AND domain = ?`, rowKindDrift, s.dom()).
		Scan(&last)
	if last.Valid {
		hc.lastEventMs = last.Int64
	}
	return hc
}
