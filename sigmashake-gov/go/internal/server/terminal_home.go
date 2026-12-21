package server

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/tokenstore"
)

const (
	terminalHomeDayCount     = 365
	terminalHomeMaxSessions  = 8
	terminalHomeDaysTTL      = 60 * time.Second
	terminalHomeBudget       = 3 * time.Second
	terminalHomeLandBuf      = 64 << 10
	terminalHomeLandMaxLine  = 8 << 20
	terminalHomeLandCtxEvery = 4096
	terminalHomeOK           = "ok"
	terminalHomeDown         = "unavailable"
	terminalHomePending      = "pending"
	terminalHomeLandsFile    = "land-events.jsonl"
	terminalHomeOpenLike     = `%"event":"open"%`
	terminalHomeTitleSep     = " · "
)

type terminalHomeSession struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Project   string    `json:"project"`
	Agent     string    `json:"agent"`
	Branch    string    `json:"branch,omitempty"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	ToolCalls int64     `json:"toolCalls"`
	Tokens    int64     `json:"tokens"`
}

type terminalHomeDay struct {
	Date     string `json:"date"`
	Sessions int    `json:"sessions"`
	Tokens   int64  `json:"tokens"`
	Lands    int    `json:"lands"`
}

type terminalHomeTotals struct {
	Sessions      int   `json:"sessions"`
	Tokens        int64 `json:"tokens"`
	TokensAllTime int64 `json:"tokensAllTime"`
	Lands         int   `json:"lands"`
}

type terminalHomeSources struct {
	Sessions      string `json:"sessions"`
	Tokens        string `json:"tokens"`
	TokensAllTime string `json:"tokensAllTime"`
	Lands         string `json:"lands"`
}

type terminalHomeResponse struct {
	Sessions      []terminalHomeSession `json:"sessions"`
	Days          []terminalHomeDay     `json:"days"`
	Totals        terminalHomeTotals    `json:"totals"`
	Sources       terminalHomeSources   `json:"sources"`
	SessionsSince string                `json:"sessionsSince"`
	AllTimeSince  string                `json:"allTimeSince,omitempty"`
	GeneratedAt   string                `json:"generatedAt"`
	Stale         bool                  `json:"stale"`
}

var terminalHomeNow = time.Now

var terminalHomeFillBudget = 45 * time.Second

type terminalHomeDaysBlock struct {
	days          []terminalHomeDay
	sources       terminalHomeSources
	sessionsSince string
	tokensAllTime int64
	allTimeSince  string
	stale         bool
}

const (
	terminalHomeSrcSessions = iota
	terminalHomeSrcTokens
	terminalHomeSrcLands
	terminalHomeSrcCount
)

type terminalHomeSourceVal struct {
	state string
	byDay map[string]int64
	since string
	mark  *terminalHomeTokenMark
}

type terminalHomeSourceCache struct {
	set      bool
	at       time.Time
	triedAt  time.Time
	triedDay string
	day      string
	val      terminalHomeSourceVal
}

type terminalHomeCacheKey struct {
	db         *db.DB
	tokensPath string
	scionDir   string
	today      string
}

type terminalHomeFlight struct {
	key     terminalHomeCacheKey
	now     time.Time
	done    chan struct{}
	block   terminalHomeDaysBlock
	persist string
	stored  bool
}

var terminalHomeCache struct {
	mu       sync.Mutex
	key      terminalHomeCacheKey
	src      [terminalHomeSrcCount]terminalHomeSourceCache
	tried    [terminalHomeSrcCount]bool
	inflight *terminalHomeFlight
}

type terminalHomeFillFn func(r *Router, ctx context.Context, now time.Time) (terminalHomeSourceVal, error)

var terminalHomeFillers = [terminalHomeSrcCount]terminalHomeFillFn{
	terminalHomeSrcSessions: (*Router).terminalHomeFillSessions,
	terminalHomeSrcTokens:   (*Router).terminalHomeFillTokens,
	terminalHomeSrcLands:    (*Router).terminalHomeFillLands,
}

func terminalHomeCacheReset() {
	terminalHomeCache.mu.Lock()
	terminalHomeCache.src = [terminalHomeSrcCount]terminalHomeSourceCache{}
	terminalHomeCache.tried = [terminalHomeSrcCount]bool{}
	terminalHomeCache.inflight = nil
	terminalHomeCache.mu.Unlock()
	terminalHomeTokensReset()
}

func (r *Router) startTerminalHomeWarmOutsideTests() {
	if testing.Testing() {
		return
	}
	r.startTerminalHomeWarm()
}

func (r *Router) startTerminalHomeWarm() bool {
	r.terminalHomeLoadPersisted(terminalHomeNow())
	return r.tokenomicsGo(func(context.Context) { r.terminalHomeAcquire(terminalHomeNow()) })
}

func (r *Router) handleTerminalHome(w http.ResponseWriter, req *http.Request) {
	if !r.factoryScopeGateAllows(w, req) {
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), terminalHomeBudget)
	defer cancel()
	now := terminalHomeNow()
	resp := terminalHomeResponse{GeneratedAt: now.Format(time.RFC3339)}
	var sessSrc, tokSrc string
	resp.Sessions, sessSrc, tokSrc = r.terminalHomeSessions(ctx)

	block := r.terminalHomeDays(ctx, now)
	resp.Days = block.days
	resp.Sources = block.sources
	resp.SessionsSince = block.sessionsSince
	resp.AllTimeSince = block.allTimeSince
	resp.Stale = block.stale
	resp.Totals.TokensAllTime = block.tokensAllTime
	for _, d := range block.days {
		resp.Totals.Sessions += d.Sessions
		resp.Totals.Tokens += d.Tokens
		resp.Totals.Lands += d.Lands
	}
	if sessSrc == terminalHomeDown && resp.Sources.Sessions != terminalHomePending {
		resp.Sources.Sessions = terminalHomeDown
	}
	if tokSrc == terminalHomeDown && resp.Sources.Tokens != terminalHomePending {
		resp.Sources.Tokens = terminalHomeDown
	}
	resp.Sources.TokensAllTime = resp.Sources.Tokens
	writeJSON(w, http.StatusOK, resp)
}

func (r *Router) terminalHomeSessions(ctx context.Context) (out []terminalHomeSession, sessSrc, tokSrc string) {
	sessSrc, tokSrc = terminalHomeOK, terminalHomeOK
	active := terminalHomeActiveRows(r.listTerminalSessionsJSON())
	ids := terminalHomeAgentIDs(active)
	calls, err := r.terminalHomeToolCalls(ctx, ids)
	if err != nil {
		sessSrc = terminalHomeDown
	}
	var usage map[string]tokenstore.SessionUsageRow
	if len(ids) > 0 {
		if usage, err = tokenstore.Default.SessionUsage(ctx, ids); err != nil {
			tokSrc, usage = terminalHomeDown, nil
		}
	}

	out = make([]terminalHomeSession, 0, len(active))
	for _, row := range active {
		out = append(out, terminalHomeSessionOf(row, calls[row.AgentSessionID], usage[row.AgentSessionID].TotalTokens))
	}
	return out, sessSrc, tokSrc
}

func terminalHomeSessionOf(row terminalSessionJSON, toolCalls, tokens int64) terminalHomeSession {
	agent := row.Agent
	if agent == "" {
		agent = row.LiveAgent
	}
	branch := ""
	if row.Branch != nil {
		branch = strings.TrimSpace(*row.Branch)
	}
	return terminalHomeSession{
		ID: row.ID, Title: terminalHomeTitle(row, agent, branch), Project: row.Project, Agent: agent, Branch: branch,
		Created: row.Created, Updated: row.Updated, ToolCalls: toolCalls, Tokens: tokens,
	}
}

func terminalHomeNamed(title string) string {
	title = strings.TrimSpace(title)
	if title == terminalDefaultTitle {
		return ""
	}
	return title
}

func terminalHomeTitle(row terminalSessionJSON, agent, branch string) string {
	if t := terminalHomeNamed(row.DisplayTitle); t != "" {
		return t
	}
	if t := terminalHomeNamed(row.Title); t != "" {
		return t
	}
	base := strings.TrimSpace(row.Project)
	if base == "" && row.Cwd != "" {
		if b := filepath.Base(row.Cwd); b != "." && b != string(filepath.Separator) {
			base = b
		}
	}
	switch {
	case base != "" && branch != "":
		return base + terminalHomeTitleSep + branch
	case base != "":
		return base
	}
	return terminalHomeAgentLabel(agent) + " session"
}

func terminalHomeAgentLabel(agent string) string {
	agent = strings.TrimSpace(agent)
	if agent == "" {
		return "Terminal"
	}
	return strings.ToUpper(agent[:1]) + agent[1:]
}

func terminalHomeActiveRows(rows []terminalSessionJSON) []terminalSessionJSON {
	active := rows[:0:0]
	for _, row := range rows {
		if !row.Dormant {
			active = append(active, row)
		}
	}
	sort.SliceStable(active, func(i, j int) bool { return active[i].Updated.After(active[j].Updated) })
	if len(active) > terminalHomeMaxSessions {
		active = active[:terminalHomeMaxSessions]
	}
	return active
}

func terminalHomeAgentIDs(active []terminalSessionJSON) []string {
	ids := make([]string, 0, len(active))
	seen := map[string]bool{}
	for _, row := range active {
		if row.AgentSessionID != "" && !seen[row.AgentSessionID] {
			seen[row.AgentSessionID] = true
			ids = append(ids, row.AgentSessionID)
		}
	}
	return ids
}

func (r *Router) terminalHomeAuditDB(ctx context.Context) (*sql.DB, error) {
	if r.db == nil || r.db.SQLDB() == nil {
		return nil, errors.New("audit database unavailable")
	}
	return r.db.ReadSQLCtx(ctx), nil
}

const terminalHomeToolCallsQuery = `SELECT session_id, COUNT(*) FROM audit_log
	 WHERE session_id IN (?,?,?,?,?,?,?,?) AND tool != '__session'
	 GROUP BY session_id`

func (r *Router) terminalHomeToolCalls(ctx context.Context, ids []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(ids) == 0 {
		return out, nil
	}
	sqlDB, err := r.terminalHomeAuditDB(ctx)
	if err != nil {
		return out, err
	}
	for start := 0; start < len(ids); start += terminalHomeMaxSessions {
		end := min(start+terminalHomeMaxSessions, len(ids))
		args := make([]any, terminalHomeMaxSessions)
		for i := range args {
			args[i] = ids[min(start+i, end-1)]
		}
		if err := terminalHomeScanToolCalls(ctx, sqlDB, args, out); err != nil {
			return map[string]int64{}, err
		}
	}
	return out, nil
}

func terminalHomeScanToolCalls(ctx context.Context, sqlDB *sql.DB, args []any, out map[string]int64) error {
	rows, err := sqlDB.QueryContext(ctx, terminalHomeToolCallsQuery, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var n int64
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		out[id] = n
	}
	return rows.Err()
}

func terminalHomeScionDir() string {
	if d := os.Getenv("SCION_DIR"); d != "" {
		return d
	}
	home := os.Getenv("HOME")
	if home == "" {
		home = os.Getenv("USERPROFILE")
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".sigmashake", "scion")
}

func terminalHomeDayKey(t time.Time) string { return t.Format("2006-01-02") }

func terminalHomeDayList(now time.Time) []terminalHomeDay {
	y, m, d := now.Date()
	days := make([]terminalHomeDay, terminalHomeDayCount)
	for i := range days {
		days[i].Date = terminalHomeDayKey(time.Date(y, m, d-(terminalHomeDayCount-1-i), 12, 0, 0, 0, now.Location()))
	}
	return days
}

func terminalHomeWindowStart(now time.Time) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d-(terminalHomeDayCount-1), 0, 0, 0, 0, now.Location())
}

func terminalHomeBlockOf(now time.Time, vals [terminalHomeSrcCount]terminalHomeSourceVal) terminalHomeDaysBlock {
	days := terminalHomeDayList(now)
	for i := range days {
		days[i].Sessions = int(vals[terminalHomeSrcSessions].byDay[days[i].Date])
		days[i].Tokens = vals[terminalHomeSrcTokens].byDay[days[i].Date]
		days[i].Lands = int(vals[terminalHomeSrcLands].byDay[days[i].Date])
	}
	allTime, allTimeSince := terminalHomeAllTime(vals[terminalHomeSrcTokens])
	return terminalHomeDaysBlock{
		days: days,
		sources: terminalHomeSources{
			Sessions:      vals[terminalHomeSrcSessions].state,
			Tokens:        vals[terminalHomeSrcTokens].state,
			TokensAllTime: vals[terminalHomeSrcTokens].state,
			Lands:         vals[terminalHomeSrcLands].state,
		},
		sessionsSince: vals[terminalHomeSrcSessions].since,
		tokensAllTime: allTime,
		allTimeSince:  allTimeSince,
	}
}

func terminalHomeAllTime(v terminalHomeSourceVal) (int64, string) {
	if v.state != terminalHomeOK {
		return 0, ""
	}
	var total int64
	since := ""
	for day, n := range v.byDay {
		total += n
		if since == "" || day < since {
			since = day
		}
	}
	return total, since
}

func terminalHomeDownVal() terminalHomeSourceVal {
	return terminalHomeSourceVal{state: terminalHomeDown}
}

func terminalHomePendingVal() terminalHomeSourceVal {
	return terminalHomeSourceVal{state: terminalHomePending}
}

func (c terminalHomeSourceCache) fresh(day string, now time.Time) bool {
	age := now.Sub(c.at)
	return c.set && c.day == day && age >= 0 && age < terminalHomeDaysTTL
}

func (c terminalHomeSourceCache) settled(day string, now time.Time) bool {
	if !c.set {
		return false
	}
	if age := now.Sub(c.at); c.day == day && age >= 0 && age < terminalHomeDaysTTL {
		return true
	}
	age := now.Sub(c.triedAt)
	return c.triedDay == day && age >= 0 && age < terminalHomeDaysTTL
}

func (k terminalHomeCacheKey) sameSources(o terminalHomeCacheKey) bool {
	return k.db == o.db && k.tokensPath == o.tokensPath && k.scionDir == o.scionDir
}

func (r *Router) terminalHomeKey(now time.Time) terminalHomeCacheKey {
	return terminalHomeCacheKey{
		db: r.db, tokensPath: tokenstore.Default.DBFilePath(),
		scionDir: terminalHomeScionDir(), today: terminalHomeDayKey(now),
	}
}

func (r *Router) terminalHomeAcquire(now time.Time) (*terminalHomeFlight, terminalHomeDaysBlock, bool) {
	key := r.terminalHomeKey(now)
	c := &terminalHomeCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.key.sameSources(key) {
		c.src = [terminalHomeSrcCount]terminalHomeSourceCache{}
		c.tried = [terminalHomeSrcCount]bool{}
	}
	c.key = key
	allFresh, stale := true, false
	var vals [terminalHomeSrcCount]terminalHomeSourceVal
	for i := range c.src {
		vals[i] = c.src[i].val
		allFresh = allFresh && c.src[i].settled(key.today, now)
		stale = stale || !c.src[i].fresh(key.today, now)
	}
	if allFresh {
		block := terminalHomeBlockOf(now, vals)
		block.stale = stale
		return nil, block, true
	}
	flight := c.inflight
	if flight == nil || flight.key != key {
		flight = &terminalHomeFlight{key: key, now: now, done: make(chan struct{}), persist: terminalHomePersistPath()}
		c.inflight = flight
		go r.terminalHomeRunFlight(flight)
	}
	return flight, terminalHomeDaysBlock{}, false
}

func (r *Router) terminalHomeDays(ctx context.Context, now time.Time) terminalHomeDaysBlock {
	flight, block, ready := r.terminalHomeAcquire(now)
	if ready {
		return block
	}
	if snap, cached := r.terminalHomeSnapshot(now, flight.key); cached {
		return snap
	}
	select {
	case <-flight.done:
		return flight.block
	case <-ctx.Done():
	}
	snap, _ := r.terminalHomeSnapshot(now, flight.key)
	return snap
}

func (r *Router) terminalHomeSnapshot(now time.Time, key terminalHomeCacheKey) (terminalHomeDaysBlock, bool) {
	c := &terminalHomeCache
	c.mu.Lock()
	defer c.mu.Unlock()
	var vals [terminalHomeSrcCount]terminalHomeSourceVal
	cached, stale := false, false
	for i := range vals {
		vals[i] = terminalHomePendingVal()
		switch {
		case !c.key.sameSources(key):
		case c.src[i].set:
			vals[i], cached = c.src[i].val, true
			stale = stale || !c.src[i].fresh(key.today, now)
		case c.tried[i]:
			vals[i] = terminalHomeDownVal()
		}
	}
	block := terminalHomeBlockOf(now, vals)
	block.stale = stale
	return block, cached
}

func (r *Router) terminalHomeRunFlight(flight *terminalHomeFlight) {
	ctx, cancel := context.WithTimeout(r.tokenomicsCtx(), terminalHomeFillBudget)
	defer cancel()
	var vals [terminalHomeSrcCount]terminalHomeSourceVal
	var wg sync.WaitGroup
	for i := range vals {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			vals[i] = r.terminalHomeFillOne(ctx, flight, i)
		}(i)
	}
	wg.Wait()
	block := terminalHomeBlockOf(flight.now, vals)
	c := &terminalHomeCache
	c.mu.Lock()
	flight.block = block
	var snap terminalHomePersisted
	persist := false
	if c.inflight == flight {
		if flight.stored && flight.persist != "" {
			snap, persist = terminalHomePersistSnapshot(flight.key, terminalHomeLocSig(flight.now.Location(), flight.now), flight.now)
			if persist {
				terminalHomePersistBusy.Add(1)
			}
		}
		c.inflight = nil
	}
	c.mu.Unlock()
	close(flight.done)
	if persist {
		defer terminalHomePersistBusy.Add(-1)
		if err := terminalHomeWritePersistedOrdered(flight.persist, snap); err != nil {
			log.Printf("terminal home: persist cache: %v", err)
		}
	}
}

func (r *Router) terminalHomeFillOne(ctx context.Context, flight *terminalHomeFlight, i int) (val terminalHomeSourceVal) {
	val = terminalHomeDownVal()
	cacheable := false
	defer func() {
		if p := recover(); p != nil {
			val, cacheable = terminalHomeDownVal(), false
			log.Printf("terminal home: source %d panicked: %v", i, p)
		}
		if cacheable {
			terminalHomeStore(flight, i, val)
		}
		terminalHomeMarkTried(flight, i)
	}()
	v, err := terminalHomeFillers[i](r, ctx, flight.now)
	switch {
	case ctx.Err() != nil:
		val = terminalHomeStaleVal(flight, i)
	case err != nil:
		if prior := terminalHomeStaleVal(flight, i); prior.state == terminalHomeOK {
			val = prior
			terminalHomeMarkFailed(flight, i)
		} else {
			cacheable = true
		}
	default:
		val, cacheable = v, true
	}
	return val
}

func terminalHomeStaleVal(flight *terminalHomeFlight, i int) terminalHomeSourceVal {
	c := &terminalHomeCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key.sameSources(flight.key) && c.src[i].set {
		return c.src[i].val
	}
	return terminalHomeDownVal()
}

func terminalHomeMarkTried(flight *terminalHomeFlight, i int) {
	c := &terminalHomeCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inflight == flight {
		c.tried[i] = true
	}
}

func terminalHomeMarkFailed(flight *terminalHomeFlight, i int) {
	c := &terminalHomeCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inflight == flight && c.key.sameSources(flight.key) && c.src[i].set {
		c.src[i].triedAt = flight.now
		c.src[i].triedDay = flight.key.today
	}
}

func terminalHomeStore(flight *terminalHomeFlight, i int, val terminalHomeSourceVal) {
	c := &terminalHomeCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inflight == flight {
		c.src[i] = terminalHomeSourceCache{set: true, at: flight.now, day: flight.key.today, val: val}
		flight.stored = true
	}
}

func (r *Router) terminalHomeFillSessions(ctx context.Context, now time.Time) (terminalHomeSourceVal, error) {
	start := terminalHomeWindowStart(now)
	starts, err := r.terminalHomeSessionStarts(ctx, start.Unix())
	if err != nil {
		return terminalHomeSourceVal{}, err
	}
	since, err := r.terminalHomeSessionsSince(ctx, start, now)
	if err != nil {
		return terminalHomeSourceVal{}, err
	}
	loc := now.Location()
	byDay := make(map[string]int64, terminalHomeDayCount)
	for _, ts := range starts {
		byDay[terminalHomeDayKey(time.Unix(ts, 0).In(loc))]++
	}
	return terminalHomeSourceVal{state: terminalHomeOK, byDay: byDay, since: since}, nil
}

func (r *Router) terminalHomeFillTokens(ctx context.Context, now time.Time) (terminalHomeSourceVal, error) {
	byDay, mark, err := terminalHomeTokenDays(ctx, tokenstore.Default, now, now.Location())
	if err != nil {
		return terminalHomeSourceVal{}, err
	}
	return terminalHomeSourceVal{state: terminalHomeOK, byDay: byDay, mark: &mark}, nil
}

func (r *Router) terminalHomeFillLands(ctx context.Context, now time.Time) (terminalHomeSourceVal, error) {
	counts, err := terminalHomeLandDays(ctx, filepath.Join(terminalHomeScionDir(), terminalHomeLandsFile), terminalHomeWindowStart(now), now.Location())
	if err != nil {
		return terminalHomeSourceVal{}, err
	}
	byDay := make(map[string]int64, len(counts))
	for day, n := range counts {
		byDay[day] = int64(n)
	}
	return terminalHomeSourceVal{state: terminalHomeOK, byDay: byDay}, nil
}

func (r *Router) terminalHomeSessionsSince(ctx context.Context, start, now time.Time) (string, error) {
	sqlDB, err := r.terminalHomeAuditDB(ctx)
	if err != nil {
		return "", err
	}
	var oldest sql.NullInt64
	if err := sqlDB.QueryRowContext(ctx, `SELECT MIN(timestamp) FROM audit_log`).Scan(&oldest); err != nil {
		return "", err
	}
	if !oldest.Valid {
		return terminalHomeDayKey(now), nil
	}
	if oldest.Int64 <= start.Unix() {
		return "", nil
	}
	return terminalHomeDayKey(time.Unix(oldest.Int64, 0).In(now.Location())), nil
}

func (r *Router) terminalHomeSessionStarts(ctx context.Context, fromSec int64) ([]int64, error) {
	sqlDB, err := r.terminalHomeAuditDB(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := sqlDB.QueryContext(ctx,
		`SELECT MIN(a.timestamp) FROM audit_log a
		 WHERE a.tool = '__session' AND a.timestamp >= ? AND a.input LIKE ?
		   AND a.session_id IS NOT NULL AND a.session_id != ''
		   AND NOT EXISTS (SELECT 1 FROM audit_log p
		                   WHERE p.session_id = a.session_id AND p.tool = '__session'
		                     AND p.timestamp < ? AND p.input LIKE ?)
		 GROUP BY a.session_id`,
		fromSec, terminalHomeOpenLike, fromSec, terminalHomeOpenLike)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var ts int64
		if err := rows.Scan(&ts); err != nil {
			return nil, err
		}
		out = append(out, ts)
	}
	return out, rows.Err()
}

var (
	terminalHomeLandMark    = []byte(`"kind":"land"`)
	terminalHomeAttemptMark = []byte(`"kind":"attempt"`)
)

type terminalHomeLandLine struct {
	Kind   string `json:"kind"`
	Change string `json:"change"`
	Result string `json:"result"`
	Exit   *int   `json:"exit"`
	End    string `json:"end"`
}

type terminalHomeLandTally struct {
	from     time.Time
	loc      *time.Location
	out      map[string]int
	endless  map[string]int
	attempts map[string][]time.Time
}

func (t *terminalHomeLandTally) add(end time.Time) {
	if !end.Before(t.from) {
		t.out[terminalHomeDayKey(end.In(t.loc))]++
	}
}

func (t *terminalHomeLandTally) resolve() {
	for change, want := range t.endless {
		ends := t.attempts[change]
		sort.Slice(ends, func(i, j int) bool { return ends[i].Before(ends[j]) })
		for i := 0; i < want && i < len(ends); i++ {
			t.add(ends[i])
		}
	}
}

func terminalHomeLandDays(ctx context.Context, path string, from time.Time, loc *time.Location) (map[string]int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	tally := &terminalHomeLandTally{
		from: from, loc: loc, out: map[string]int{},
		endless: map[string]int{}, attempts: map[string][]time.Time{},
	}
	br := bufio.NewReaderSize(f, terminalHomeLandBuf)
	var line []byte
	for reads := 1; ; reads++ {
		if reads%terminalHomeLandCtxEvery == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var done bool
		line, done, err = terminalHomeLandRead(br, line, tally)
		if done {
			tally.resolve()
			return tally.out, err
		}
	}
}

func terminalHomeLandRead(br *bufio.Reader, line []byte, tally *terminalHomeLandTally) ([]byte, bool, error) {
	chunk, err := br.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return terminalHomeLandOverflow(br, line, chunk)
	}
	if len(chunk) > 0 || len(line) > 0 {
		line = append(line, chunk...)
		terminalHomeCountLand(line, tally)
		line = line[:0]
	}
	if err == nil {
		return line, false, nil
	}
	if errors.Is(err, io.EOF) {
		return line, true, nil
	}
	return line, true, err
}

func terminalHomeLandOverflow(br *bufio.Reader, line, chunk []byte) ([]byte, bool, error) {
	if len(line)+len(chunk) <= terminalHomeLandMaxLine {
		return append(line, chunk...), false, nil
	}
	return line[:0], !terminalHomeSkipLine(br), nil
}

func terminalHomeSkipLine(br *bufio.Reader) bool {
	for {
		_, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return err == nil
	}
}

func terminalHomeCountLand(line []byte, tally *terminalHomeLandTally) {
	ev, ok := terminalHomeLandParse(line)
	if !ok {
		return
	}
	switch ev.Kind {
	case "land":
		terminalHomeCountLandLine(ev, tally)
	case "attempt":
		terminalHomeCountAttemptLine(ev, tally)
	}
}

func terminalHomeLandParse(line []byte) (terminalHomeLandLine, bool) {
	var ev terminalHomeLandLine
	if !bytes.Contains(line, terminalHomeLandMark) && !bytes.Contains(line, terminalHomeAttemptMark) {
		return ev, false
	}
	if json.Unmarshal(bytes.TrimSpace(line), &ev) != nil {
		return ev, false
	}
	return ev, ev.Result == "landed" && ev.Exit != nil && *ev.Exit == 0
}

func terminalHomeCountAttemptLine(ev terminalHomeLandLine, tally *terminalHomeLandTally) {
	end, err := time.Parse(time.RFC3339Nano, ev.End)
	if err == nil && ev.Change != "" {
		tally.attempts[ev.Change] = append(tally.attempts[ev.Change], end)
	}
}

func terminalHomeCountLandLine(ev terminalHomeLandLine, tally *terminalHomeLandTally) {
	if ev.End == "" {
		if ev.Change != "" {
			tally.endless[ev.Change]++
		}
		return
	}
	if end, err := time.Parse(time.RFC3339Nano, ev.End); err == nil {
		tally.add(end)
	}
}
