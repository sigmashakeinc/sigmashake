package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/ruleinbox"
	"github.com/sigmashakeinc/ssg-go/internal/serialize"
)

var (
	ruleInboxEvidenceMaxRows      = 5000
	ruleInboxEvidenceBudget       = 2 * time.Second
	ruleInboxEvidenceCallBudget   = 2 * time.Second
	ruleInboxEvidenceWindowBudget = 500 * time.Millisecond
	ruleInboxEvidenceWindowLoad   = ruleInboxLoadEvidenceWindow
	ruleInboxEvidenceRuns         atomic.Int64
	ruleInboxEvidenceMatch        = func(eng *goengine.Engine, req goengine.EvalRequest) (goengine.EvalResponse, bool) {
		return eng.MatchOnly(req)
	}
	ruleInboxEvidenceDone atomic.Uint64
	ruleInboxEvidenceSem  = make(chan struct{}, 1)
)

const ruleInboxEvidenceCacheMax = 256

const (
	ruleInboxEvidenceBackoffBase = time.Minute
	ruleInboxEvidenceBackoffMax  = 30 * time.Minute
)

type evidenceBackoffKey struct {
	db        *sql.DB
	sha, plan string
}

type evidenceBackoff struct {
	overruns int
	until    time.Time
}

var ruleInboxEvidenceBackoff = struct {
	sync.Mutex
	m map[evidenceBackoffKey]evidenceBackoff
}{m: map[evidenceBackoffKey]evidenceBackoff{}}

func evidenceBackoffState(k evidenceBackoffKey, now time.Time) (overran, waiting bool) {
	b := &ruleInboxEvidenceBackoff
	b.Lock()
	defer b.Unlock()
	e, ok := b.m[k]
	return ok, ok && now.Before(e.until)
}

func evidenceBackoffNote(k evidenceBackoffKey, now time.Time) {
	b := &ruleInboxEvidenceBackoff
	b.Lock()
	defer b.Unlock()
	if len(b.m) >= ruleInboxEvidenceCacheMax {
		b.m = map[evidenceBackoffKey]evidenceBackoff{}
	}
	e := b.m[k]
	e.overruns++
	doublings := min(e.overruns-1, 5)
	wait := ruleInboxEvidenceBackoffBase << doublings
	if wait > ruleInboxEvidenceBackoffMax {
		wait = ruleInboxEvidenceBackoffMax
	}
	e.until = now.Add(wait)
	b.m[k] = e
}

func evidenceBackoffClear(k evidenceBackoffKey) {
	b := &ruleInboxEvidenceBackoff
	b.Lock()
	defer b.Unlock()
	delete(b.m, k)
}

func evidenceOverran(ctx context.Context, elapsed time.Duration) bool {
	if elapsed >= ruleInboxEvidenceBudget {
		return true
	}
	return errors.Is(ctx.Err(), context.DeadlineExceeded) && elapsed >= ruleInboxEvidenceCallBudget/2
}

func lastIfOverran(jobs []evidenceJob, sqlDB *sql.DB) []evidenceJob {
	var first, last []evidenceJob
	for _, j := range jobs {
		if overran, _ := evidenceBackoffState(evidenceBackoffKey{sqlDB, j.p.SHA, j.p.PlanSHA}, time.Time{}); overran {
			last = append(last, j)
		} else {
			first = append(first, j)
		}
	}
	return append(first, last...)
}

type evidenceKey struct {
	db        *sql.DB
	sha, plan string
	minute    int64
}

var ruleInboxEvidenceCache = struct {
	sync.Mutex
	m map[evidenceKey]ruleinbox.Evidence
}{m: map[evidenceKey]ruleinbox.Evidence{}}

func evidenceCacheGet(k evidenceKey) (ruleinbox.Evidence, bool) {
	c := &ruleInboxEvidenceCache
	c.Lock()
	defer c.Unlock()
	ev, ok := c.m[k]
	return ev, ok
}

func evidenceCachePut(k evidenceKey, ev ruleinbox.Evidence) {
	c := &ruleInboxEvidenceCache
	c.Lock()
	defer c.Unlock()
	if len(c.m) >= ruleInboxEvidenceCacheMax {
		c.m = map[evidenceKey]ruleinbox.Evidence{}
	}
	c.m[k] = ev
}

type evidenceJob struct {
	p    ruleinbox.Proposal
	rows []db.Rule
}

func orderEvidenceJobs(jobs []evidenceJob, start uint64) []evidenceJob {
	var install, rest []evidenceJob
	for _, j := range jobs {
		if j.p.Bucket == ruleinbox.BucketInstall {
			install = append(install, j)
		} else {
			rest = append(rest, j)
		}
	}
	return append(rotateEvidenceJobs(install, start), rotateEvidenceJobs(rest, start)...)
}

func rotateEvidenceJobs(js []evidenceJob, start uint64) []evidenceJob {
	if len(js) < 2 {
		return js
	}
	k := int(start % uint64(len(js)))
	return append(append([]evidenceJob(nil), js[k:]...), js[:k]...)
}

func (r *Router) ruleInboxEvidence(ctx context.Context, props []ruleinbox.Proposal, compute bool) map[string]ruleinbox.Evidence {
	ctx, cancel := context.WithTimeout(ctx, ruleInboxEvidenceCallBudget)
	defer cancel()
	out := make(map[string]ruleinbox.Evidence, len(props))
	jobs := evidenceJobsOf(props, out)
	if len(jobs) == 0 {
		return out
	}
	sqlDB, ok := r.rulesReadDB(ctx)
	if !ok {
		return out
	}
	now := ruleInboxNow()
	jobs = lastIfOverran(orderEvidenceJobs(jobs, ruleInboxEvidenceDone.Load()), sqlDB)
	call := &evidenceCall{ctx: ctx, sqlDB: sqlDB, now: now, minute: now.Unix() / 60, compute: compute, out: out}
	defer call.release()
	defer func() { ruleInboxEvidenceDone.Add(call.finished) }()
	for _, j := range jobs {
		call.visit(j)
	}
	return out
}

func evidenceJobsOf(props []ruleinbox.Proposal, out map[string]ruleinbox.Evidence) []evidenceJob {
	var jobs []evidenceJob
	for _, p := range props {
		out[p.ID] = ruleinbox.NewEvidence(nil)
		if rows, _ := ruleinbox.ProposedRules(p); len(rows) > 0 {
			jobs = append(jobs, evidenceJob{p, rows})
		}
	}
	return jobs
}

type evidenceCall struct {
	ctx      context.Context
	sqlDB    *sql.DB
	now      time.Time
	minute   int64
	out      map[string]ruleinbox.Evidence
	window   *evidenceWindow
	finished uint64
	compute  bool
	held     bool
}

func (c *evidenceCall) release() {
	if c.held {
		<-ruleInboxEvidenceSem
	}
}

func (c *evidenceCall) visit(j evidenceJob) {
	key := evidenceKey{db: c.sqlDB, sha: j.p.SHA, plan: j.p.PlanSHA, minute: c.minute}
	if ev, hit := evidenceCacheGet(key); hit {
		c.out[j.p.ID] = ev
		return
	}
	if !c.compute || c.ctx.Err() != nil {
		return
	}
	bk := evidenceBackoffKey{c.sqlDB, j.p.SHA, j.p.PlanSHA}
	if _, waiting := evidenceBackoffState(bk, c.now); waiting {
		return
	}
	if !c.acquire(j, key) || !c.loadWindow() {
		return
	}
	c.evaluate(j, key, bk)
}

func (c *evidenceCall) acquire(j evidenceJob, key evidenceKey) bool {
	if c.held {
		return true
	}
	select {
	case ruleInboxEvidenceSem <- struct{}{}:
		c.held = true
	case <-c.ctx.Done():
		return false
	}
	if ev, hit := evidenceCacheGet(key); hit {
		c.out[j.p.ID] = ev
		return false
	}
	return true
}

func (c *evidenceCall) loadWindow() bool {
	if c.window == nil {
		w := ruleInboxEvidenceWindowLoad(c.ctx, c.sqlDB, c.now.AddDate(0, 0, -ruleinbox.EvidenceWindowDays).Unix())
		c.window = &w
		if w.err != nil {
			c.finished++
		}
	}
	return c.window.err == nil
}

func (c *evidenceCall) evaluate(j evidenceJob, key evidenceKey, bk evidenceBackoffKey) {
	began := time.Now()
	ev := ruleinbox.NewEvidence(ruleInboxCountWouldFire(c.ctx, j.rows, *c.window))
	if evidenceOverran(c.ctx, time.Since(began)) {
		evidenceBackoffNote(bk, c.now)
	} else {
		evidenceBackoffClear(bk)
	}
	c.finished++
	if c.ctx.Err() != nil {
		return
	}
	evidenceCachePut(key, ev)
	c.out[j.p.ID] = ev
}

type evidenceRow struct {
	tool, input string
	ts          int64
}

type evidenceWindow struct {
	rows      []evidenceRow
	truncated bool
	err       error
}

func ruleInboxLoadEvidenceWindow(ctx context.Context, sqlDB *sql.DB, since int64) evidenceWindow {
	ctx, cancel := context.WithTimeout(ctx, ruleInboxEvidenceWindowBudget)
	defer cancel()
	rows, err := sqlDB.QueryContext(ctx,
		`SELECT tool, COALESCE(input, ''), timestamp FROM audit_log
		 WHERE timestamp >= ? AND tool != ? AND tool NOT LIKE '\_\_%' ESCAPE '\'
		 ORDER BY timestamp DESC, rowid DESC LIMIT ?`, since, ruleInboxAuditTool, ruleInboxEvidenceMaxRows+1)
	if err != nil {
		return evidenceWindow{err: err}
	}
	defer func() { _ = rows.Close() }()
	var w evidenceWindow
	for rows.Next() {
		var row evidenceRow
		if err := rows.Scan(&row.tool, &row.input, &row.ts); err != nil {
			return evidenceWindow{err: err}
		}
		w.rows = append(w.rows, row)
	}
	if err := rows.Err(); err != nil {
		return evidenceWindow{err: err}
	}
	if len(w.rows) > ruleInboxEvidenceMaxRows {
		w.rows, w.truncated = w.rows[:ruleInboxEvidenceMaxRows], true
	}
	return w
}

func ruleInboxCountWouldFire(ctx context.Context, rows []db.Rule, w evidenceWindow) *int {
	ruleInboxEvidenceRuns.Add(1)
	ctx, cancel := context.WithTimeout(ctx, ruleInboxEvidenceBudget)
	defer cancel()
	eng := evidenceEngine(rows)
	if eng == nil {
		return nil
	}
	ids := make(map[string]bool, len(rows))
	for _, r := range rows {
		ids[r.ID] = true
	}
	matched, skipped, ok := evidenceReplay(ctx, eng, ids, w)
	if !ok || ctx.Err() != nil {
		return nil
	}
	if matched == 0 && (skipped > 0 || w.truncated) {
		return nil
	}
	return &matched
}

func evidenceEngine(rows []db.Rule) *goengine.Engine {
	_, _, meta, _, err := serialize.BuildWire(rows)
	if err != nil {
		return nil
	}
	eng := goengine.NewConfiguredGoEvalAdapter().Engine()
	eng.SetPathRealMode(goengine.PathRealOff)
	rep, err := eng.LoadRulesWithReport(rows, meta, true)
	if err != nil || !rep.Complete {
		return nil
	}
	return eng
}

type evidenceHit int

const (
	hitNone evidenceHit = iota
	hitMatched
	hitSkipped
	hitAbort
)

func evidenceReplay(ctx context.Context, eng *goengine.Engine, ids map[string]bool, w evidenceWindow) (matched, skipped int, ok bool) {
	for i := range w.rows {
		if ctx.Err() != nil {
			return 0, 0, false
		}
		switch evidenceMatchRow(eng, ids, w.rows[i]) {
		case hitMatched:
			matched++
		case hitSkipped:
			skipped++
		case hitAbort:
			return 0, 0, false
		}
	}
	return matched, skipped, true
}

func evidenceMatchRow(eng *goengine.Engine, ids map[string]bool, row evidenceRow) evidenceHit {
	if db.IsCutAuditInput(row.input) || !json.Valid([]byte(row.input)) {
		return hitSkipped
	}
	resp, ok := ruleInboxEvidenceMatch(eng, goengine.EvalRequest{Tool: row.tool, Input: json.RawMessage(row.input)})
	if !ok {
		return hitSkipped
	}
	if resp.FailSecureCount > 0 {
		return hitAbort
	}
	if !resp.Matched || resp.Result == nil {
		return hitNone
	}
	if ids[resp.Result.RuleID] {
		return hitMatched
	}
	return hitSkipped
}
