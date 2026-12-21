package tokenstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "time/tzdata"
)

const (
	DefaultHUDTimeZone = "America/Los_Angeles"

	activityWindow5h    = 5 * time.Hour
	activityWindowRate  = 60 * time.Second
	activityMaxSegments = 2000
)

var sqlDriverName = "sqlite"

var ErrUnavailable = errors.New("tokens database unavailable")

var activityColumns = []string{
	"ts", "source", "session_id", "file_path", "input_tokens", "output_tokens",
	"cache_read_tokens", "cache_write_5m_tokens", "cache_write_1h_tokens",
}

type ActivitySegment struct {
	SessionID  string
	Slot       string
	FromMs     int64
	ToMs       int64
	Window5hMs int64
}

type ActivityQuery struct {
	NowMs    int64
	Segments []ActivitySegment
	RateOnly bool
}

type ActivityFigures struct {
	Rate60Tokens int64
	Total5h      int64
	TotalToday   int64
	CacheRead5h  int64
}

type ActivityResult struct {
	All    ActivityFigures
	BySlot map[string]ActivityFigures
}

func hudLocation() *time.Location {
	return firstLocation(os.Getenv("HUD_TIME_ZONE"), DefaultHUDTimeZone)
}

func firstLocation(names ...string) *time.Location {
	for _, name := range names {
		if name == "" {
			continue
		}
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return time.Local
}

func TodayStartMs(nowMs int64) int64 {
	loc := hudLocation()
	y, m, d := time.UnixMilli(nowMs).In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc).UnixMilli()
}

func openReadOnly(path string) (*sql.DB, error) {
	db, err := sql.Open(sqlDriverName, readOnlyURI(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func readOnlyURI(path string) string {
	p := filepath.ToSlash(path)
	if len(p) > 1 && p[1] == ':' {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro&_pragma=busy_timeout(2000)"}
	return u.String()
}

func checkActivitySchema(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT name FROM pragma_table_info('events')`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	have := map[string]bool{}
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			have[n] = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range activityColumns {
		if !have[c] {
			return fmt.Errorf("%w: events.%s is missing", ErrUnavailable, c)
		}
	}
	return nil
}

const activityParentExpr = `CASE
	WHEN session_id LIKE 'agent-%' AND instr(file_path, '/subagents/') > 0
		THEN substr(file_path, instr(file_path, '/subagents/') - 36, 36)
	WHEN session_id LIKE 'agent-%' AND instr(file_path, '\subagents\') > 0
		THEN substr(file_path, instr(file_path, '\subagents\') - 36, 36)
	ELSE session_id END`

const activityTokensExpr = `(input_tokens + output_tokens + cache_read_tokens + cache_write_5m_tokens + cache_write_1h_tokens)`

func (s *Store) ClaudeActivity(ctx context.Context, q ActivityQuery) (ActivityResult, error) {
	db, err := s.openActivityDB(ctx)
	if err != nil {
		return ActivityResult{}, err
	}
	defer func() { _ = db.Close() }()

	w := activityWindowsOf(q)
	if err := loadSegments(ctx, db, w.segmentsToLoad(q.Segments)); err != nil {
		return ActivityResult{}, err
	}
	out, err := queryActivity(ctx, db, activityQuerySQL(w, q.NowMs))
	if err != nil {
		return ActivityResult{}, err
	}
	if q.RateOnly {
		out = rateOnly(out)
	}
	return out, nil
}

func (s *Store) openActivityDB(ctx context.Context) (*sql.DB, error) {
	path := s.dbPath()
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	db, err := openReadOnly(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if err := checkActivitySchema(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

type activityWindows struct {
	rateFrom, from5h, today int64
	minFrom                 int64
}

func activityWindowsOf(q ActivityQuery) activityWindows {
	w := activityWindows{
		rateFrom: q.NowMs - activityWindowRate.Milliseconds(),
		from5h:   q.NowMs - activityWindow5h.Milliseconds(),
		today:    TodayStartMs(q.NowMs),
	}
	if q.RateOnly {
		w.minFrom = w.rateFrom
		return w
	}
	w.minFrom = min(w.today, w.from5h)
	for _, sg := range q.Segments {
		w.minFrom = min(w.minFrom, sg.Window5hMs)
	}
	return w
}

func (w activityWindows) segmentsToLoad(all []ActivitySegment) []ActivitySegment {
	var segs []ActivitySegment
	for _, sg := range all {
		if sg.ToMs > w.minFrom && len(segs) < activityMaxSegments {
			segs = append(segs, sg)
		}
	}
	return segs
}

func loadSegments(ctx context.Context, db *sql.DB, segs []ActivitySegment) error {
	if _, err := db.ExecContext(ctx, `CREATE TEMP TABLE seg (sid TEXT NOT NULL, slot TEXT NOT NULL, lo INTEGER NOT NULL, hi INTEGER NOT NULL, w5 INTEGER NOT NULL)`); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX temp.seg_sid ON seg (sid)`); err != nil {
		return err
	}
	if len(segs) == 0 {
		return nil
	}
	var ins strings.Builder
	args := make([]any, 0, 5*len(segs))
	ins.WriteString(`INSERT INTO seg VALUES `)
	for i, sg := range segs {
		if i > 0 {
			ins.WriteByte(',')
		}
		ins.WriteString("(?,?,?,?,?)")
		args = append(args, sg.SessionID, sg.Slot, sg.FromMs, sg.ToMs, sg.Window5hMs)
	}
	_, err := db.ExecContext(ctx, ins.String(), args...)
	return err
}

func activityQuerySQL(w activityWindows, nowMs int64) string {
	return fmt.Sprintf(`SELECT seg.slot,
	COALESCE(SUM(CASE WHEN e.ts >= %[1]d THEN e.tot ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN e.ts >= %[2]d THEN e.tot ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN e.ts >= %[2]d THEN e.cr ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN e.ts >= %[3]d THEN e.tot ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN e.ts >= seg.w5 THEN e.tot ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN e.ts >= seg.w5 THEN e.cr ELSE 0 END), 0)
FROM (SELECT ts, %[4]s AS tot, cache_read_tokens AS cr, %[5]s AS psid
	FROM events WHERE source = 'claude' AND ts >= %[6]d AND ts <= %[7]d) e
LEFT JOIN seg ON e.psid = seg.sid AND e.ts >= seg.lo AND e.ts < seg.hi
GROUP BY seg.slot`, w.rateFrom, w.from5h, w.today, activityTokensExpr, activityParentExpr, w.minFrom, nowMs)
}

func queryActivity(ctx context.Context, db *sql.DB, query string) (ActivityResult, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return ActivityResult{}, err
	}
	defer func() { _ = rows.Close() }()
	return scanActivity(rows)
}

func scanActivity(rows *sql.Rows) (ActivityResult, error) {
	out := ActivityResult{BySlot: map[string]ActivityFigures{}}
	for rows.Next() {
		var slot sql.NullString
		var rate, all5h, allCR, todayTok, slot5h, slotCR int64
		if err := rows.Scan(&slot, &rate, &all5h, &allCR, &todayTok, &slot5h, &slotCR); err != nil {
			return ActivityResult{}, err
		}
		out.All.Rate60Tokens += rate
		out.All.Total5h += all5h
		out.All.CacheRead5h += allCR
		out.All.TotalToday += todayTok
		if slot.Valid {
			out.BySlot[slot.String] = ActivityFigures{Rate60Tokens: rate, Total5h: slot5h, TotalToday: todayTok, CacheRead5h: slotCR}
		}
	}
	if err := rows.Err(); err != nil {
		return ActivityResult{}, err
	}
	return out, nil
}

func rateOnly(in ActivityResult) ActivityResult {
	out := ActivityResult{All: ActivityFigures{Rate60Tokens: in.All.Rate60Tokens}, BySlot: make(map[string]ActivityFigures, len(in.BySlot))}
	for k, f := range in.BySlot {
		out.BySlot[k] = ActivityFigures{Rate60Tokens: f.Rate60Tokens}
	}
	return out
}
