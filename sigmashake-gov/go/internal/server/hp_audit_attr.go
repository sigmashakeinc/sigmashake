package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const (
	hpAttrWindowSec = 7 * 24 * 3600
	hpAttrRowLimit  = 500
	hpAttrMaxSids   = 5
	hpAttrMaxDirs   = 16
	hpAttrCodexDays = 8
)

var (
	hpAttrMaxStats   = 20000
	hpAttrJoinBudget = 100 * time.Millisecond
)

var hpAttrDBTimeout = time.Second

var hpAttrQuery = hpQueryAttrRows

var hpAttrSources = []string{"daemon", "hook-fallback", "hook-final"}

var hpSessionIDRE = lazyRe(`^[A-Za-z0-9][A-Za-z0-9._-]{7,127}$`)

type hpAuditAttr struct {
	Rows           int
	JoinedSessions int
	LastTs         int64
	DecisionMix    map[string]int
	MarkerRows     int
	OriginRows     int
	Distinct       int
	StaleAgeSec    int
	Proof          string
	Reason         string
	A, S           bool
	Stale          bool
	Breach         bool
}

const hpAttrLastGoodTTL = 10 * time.Minute

type hpAttrGood struct {
	res hpAuditAttr
	at  time.Time
}

var hpAttrLastGood = struct {
	sync.Mutex
	m map[string]hpAttrGood
}{m: map[string]hpAttrGood{}}

func init() {
	hpCacheResets = append(hpCacheResets, func() {
		hpAttrLastGood.Lock()
		hpAttrLastGood.m = map[string]hpAttrGood{}
		hpAttrLastGood.Unlock()
	})
}

func hpAttrGoodKey(hid, home string) string { return hid + "\x00" + home }

func hpAttrDropGood(key string) {
	hpAttrLastGood.Lock()
	delete(hpAttrLastGood.m, key)
	hpAttrLastGood.Unlock()
}

func hpAttrKeepGood(key string, res hpAuditAttr, now time.Time) {
	if res.Stale {
		return
	}
	if res.Breach {
		hpAttrDropGood(key)
		return
	}
	hpAttrLastGood.Lock()
	hpAttrLastGood.m[key] = hpAttrGood{res: res, at: now}
	hpAttrLastGood.Unlock()
}

func hpAttrReplayGood(key string, now time.Time) (hpAuditAttr, bool) {
	hpAttrLastGood.Lock()
	g, ok := hpAttrLastGood.m[key]
	hpAttrLastGood.Unlock()
	age := now.Sub(g.at)
	if !ok || age < 0 || age > hpAttrLastGoodTTL {
		return hpAuditAttr{}, false
	}
	res := g.res
	res.DecisionMix = map[string]int{}
	for k, v := range g.res.DecisionMix {
		res.DecisionMix[k] = v
	}
	res.Stale = true
	res.StaleAgeSec = int(age / time.Second)
	if !res.A {
		res.Reason += fmt.Sprintf("; the audit query timed out, so this is the last good read (%d s old)", res.StaleAgeSec)
	}
	return res, true
}

type hpAttrEnv struct {
	Home string
	Now  time.Time
}

type hpAttrRow struct {
	ts       int64
	source   string
	client   string
	session  string
	decision string
	adapter  string
	origin   string
}

func hpPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func hpAdapterOrigins(hid string) []string {
	switch hid {
	case "codex", "cursor", "copilot", "opencode", "grok":
		return []string{wire.AdapterOrigin(hid)}
	case "antigravity", "agy":
		return []string{wire.AdapterAntigravity}
	}
	return nil
}

const hpOriginMinSessions = 2

func hpOriginRows(rows []hpAttrRow, origins []string, onlySource string) (n, distinct int) {
	sids := map[string]bool{}
	for _, r := range rows {
		if r.origin == "" || !hpStrIn(origins, r.origin) {
			continue
		}
		if onlySource != "" && r.source != onlySource {
			continue
		}
		if !hpSessionIDRE().MatchString(r.session) {
			continue
		}
		n++
		sids[r.session] = true
	}
	return n, len(sids)
}

func hpOriginSessionHarness(hid string) bool {
	switch hid {
	case "cursor", "copilot", "antigravity", "agy", "grok":
		return true
	}
	return false
}

func hpStrIn(set []string, s string) bool {
	for _, v := range set {
		if v == s {
			return true
		}
	}
	return false
}

func hpAttrPrecheck(hid string, database *db.DB) string {
	if len(hpClientSet(hid)) == 0 {
		return "no audit client set for this column"
	}
	if hid != "claude-code" && len(hpAdapterOrigins(hid)) == 0 {
		return "attribution unprovable on this host: " + hpHarnessLabel(hid) +
			" has no local transcript to join and no hook adapter that records its origin in audit_log"
	}
	if database == nil || database.SQLDB() == nil {
		if hid != "claude-code" && hid != "codex" {
			return "attribution unprovable on this host: no audit DB handle in this call (zero-option snapshot)"
		}
		return "no audit DB handle in this call (zero-option snapshot)"
	}
	return ""
}

func hpQueryAttrRows(qctx context.Context, database *db.DB, hid string, now time.Time) ([]hpAttrRow, error) {
	got, err := hpQueryAttrRowsSQL(qctx, database, hid, now, "COALESCE(adapter_origin,'')")
	if err != nil && strings.Contains(err.Error(), "no such column") {
		return hpQueryAttrRowsSQL(qctx, database, hid, now, "''")
	}
	return got, err
}

func hpAttrRowsSQLText(originExpr string, nClients int) string {
	return `SELECT timestamp, COALESCE(source,''), COALESCE(client,''), COALESCE(session_id,''), COALESCE(decision,''), COALESCE(adapter_version,''), ` + originExpr + `
		 FROM audit_log
		 WHERE timestamp >= ? AND source IN (` + hpPlaceholders(len(hpAttrSources)) + `) AND client IN (` + hpPlaceholders(nClients) + `)
		 ORDER BY timestamp DESC LIMIT ` + fmt.Sprint(hpAttrRowLimit)
}

func hpQueryAttrRowsSQL(qctx context.Context, database *db.DB, hid string, now time.Time, originExpr string) ([]hpAttrRow, error) {
	clients := hpClientSet(hid)
	args := []any{now.Unix() - hpAttrWindowSec}
	for _, s := range hpAttrSources {
		args = append(args, s)
	}
	for _, c := range clients {
		args = append(args, c)
	}
	rows, err := database.SQLDB().QueryContext(qctx, hpAttrRowsSQLText(originExpr, len(clients)), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var got []hpAttrRow
	for rows.Next() {
		var r hpAttrRow
		if rows.Scan(&r.ts, &r.source, &r.client, &r.session, &r.decision, &r.adapter, &r.origin) == nil {
			got = append(got, r)
		}
	}
	return got, rows.Err()
}

func hpRecentSessionIDs(rows []hpAttrRow) []string {
	var sids []string
	seen := map[string]bool{}
	for _, r := range rows {
		if r.session == "" || seen[r.session] {
			continue
		}
		seen[r.session] = true
		if hpSessionIDRE().MatchString(r.session) {
			sids = append(sids, r.session)
		}
		if len(sids) == hpAttrMaxSids {
			break
		}
	}
	return sids
}

func hpTallyAttrRows(res *hpAuditAttr, rows []hpAttrRow) {
	res.Rows = len(rows)
	if len(rows) > 0 {
		res.LastTs = rows[0].ts
	}
	for _, r := range rows {
		res.DecisionMix[r.decision]++
		if r.adapter == "codex-hook@1" && r.source == "hook-final" {
			res.MarkerRows++
		}
	}
}

func hpAuditAttributed(ctx context.Context, database *db.DB, hid string, env hpAttrEnv) hpAuditAttr {
	res := hpAuditAttr{DecisionMix: map[string]int{}, Proof: "none"}
	if reason := hpAttrPrecheck(hid, database); reason != "" {
		res.Reason = reason
		return res
	}
	now := env.Now
	if now.IsZero() {
		now = time.Now()
	}
	qctx, cancel := context.WithTimeout(ctx, hpAttrDBTimeout)
	got, err := hpAttrQuery(qctx, database, hid, now)
	timedOut := err != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(qctx.Err(), context.DeadlineExceeded))
	cancel()
	key := hpAttrGoodKey(hid, env.Home)
	if err != nil {
		if timedOut {
			if prev, ok := hpAttrReplayGood(key, now); ok {
				return prev
			}
		}
		hpAttrDropGood(key)
		res.Reason = "audit query failed: " + err.Error()
		return res
	}
	res = hpAttrJoinRows(res, got, hid, env)
	hpAttrKeepGood(key, res, now)
	return res
}

func hpAttrJoinRows(res hpAuditAttr, got []hpAttrRow, hid string, env hpAttrEnv) hpAuditAttr {
	hpTallyAttrRows(&res, got)
	clients := strings.Join(hpClientSet(hid), "/")
	if hid != "claude-code" && hid != "codex" {
		return hpAttrFromOrigin(res, got, hid, clients)
	}
	if len(got) == 0 {
		res.Reason = "no hook-source audit rows labelled " + clients + " in 7 d"
		return res
	}
	sids := hpRecentSessionIDs(got)
	if len(sids) == 0 {
		res.Reason = fmt.Sprintf("%d hook rows labelled %s in 7 d, but none carries a session id that could name a transcript", len(got), clients)
		return res
	}
	joined, breach := hpJoinTranscripts(hid, sids, env.Home)
	switch {
	case breach != "":
		res.Breach = true
		res.Reason = "transcript join budget exceeded (" + breach + "); the fact is absent"
	case joined == 0:
		if n, distinct := hpOriginRows(got, hpAdapterOrigins(hid), "hook-final"); distinct >= hpOriginMinSessions {
			res.OriginRows = n
			res.Distinct = distinct
			res.Proof = "adapter-origin"
			res.A = true
			res.S = true
			return res
		}
		res.Reason = fmt.Sprintf("%d hook rows labelled %s in 7 d; none of their %d most recent session ids names a %s transcript on this host (a pin or SSG_CLIENT can label any row)",
			len(got), clients, len(sids), hpHarnessLabel(hid))
		if n, distinct := hpOriginRows(got, hpAdapterOrigins(hid), "hook-final"); n > 0 {
			res.Reason += fmt.Sprintf(". %d hook-final rows record the %s hook adapter as their origin. They carry %d distinct session id. The credit needs at least %d distinct session ids. Run a second %s session on this host",
				n, hpHarnessLabel(hid), distinct, hpOriginMinSessions, hpHarnessLabel(hid))
		}
	default:
		res.JoinedSessions = joined
		res.Proof = "transcript"
		res.A = true
		res.S = true
	}
	return res
}

func hpAttrFromOrigin(res hpAuditAttr, got []hpAttrRow, hid, clients string) hpAuditAttr {
	n, distinct := hpOriginRows(got, hpAdapterOrigins(hid), "")
	switch {
	case len(got) == 0:
		res.Reason = "attribution unprovable on this host: no hook-source audit rows labelled " + clients + " in 7 d"
	case n == 0:
		res.Reason = fmt.Sprintf("attribution unprovable on this host: %d hook-source rows labelled %s in 7 d, but none records the %s hook adapter as its origin together with a session id from the hook payload (a pin or SSG_CLIENT can label any row; a row from an older binary has no origin; a manual hook check has no session id)",
			len(got), clients, hpHarnessLabel(hid))
	case distinct < hpOriginMinSessions:
		res.Reason = fmt.Sprintf("attribution unprovable on this host: %d hook-source rows labelled %s in 7 d record the %s hook adapter as their origin. They carry %d distinct session id. The credit needs at least %d distinct session ids. One manual hook check writes one. Run a second %s session on this host.",
			n, clients, hpHarnessLabel(hid), distinct, hpOriginMinSessions, hpHarnessLabel(hid))
	default:
		res.OriginRows = n
		res.Distinct = distinct
		res.Proof = "adapter-origin"
		res.A = true
		res.S = hpOriginSessionHarness(hid)
	}
	return res
}

func hpClaudeConfigDirs(home string) []string {
	var dirs []string
	seen := map[string]bool{}
	add := func(d string) {
		if d == "" || seen[d] || len(dirs) >= hpAttrMaxDirs {
			return
		}
		seen[d] = true
		dirs = append(dirs, d)
	}
	add(strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")))
	if home != "" {
		add(filepath.Join(home, ".claude"))
		if matches, err := filepath.Glob(filepath.Join(home, ".sigmashake", "claude-accounts", "*")); err == nil {
			sort.Strings(matches)
			for _, m := range matches {
				add(m)
			}
		}
	}
	return dirs
}

type hpJoinBudget struct {
	deadline time.Time
	stats    int
}

func (b *hpJoinBudget) over() string {
	if b.stats > hpAttrMaxStats {
		return fmt.Sprintf("more than %d stats", hpAttrMaxStats)
	}
	if time.Now().After(b.deadline) {
		return "more than " + hpAttrJoinBudget.String()
	}
	return ""
}

func hpJoinTranscripts(hid string, sids []string, home string) (joined int, breach string) {
	b := &hpJoinBudget{deadline: time.Now().Add(hpAttrJoinBudget)}
	switch hid {
	case "claude-code":
		return hpJoinClaude(sids, home, b)
	case "codex":
		return hpJoinCodex(sids, home, b)
	}
	return 0, ""
}

type hpProjDir struct {
	path string
	mt   time.Time
}

func hpClaudeProjectDirs(home string, b *hpJoinBudget) ([]hpProjDir, string) {
	var pds []hpProjDir
	seenRoot := map[string]bool{}
	for _, d := range hpClaudeConfigDirs(home) {
		proj, err := filepath.EvalSymlinks(filepath.Join(d, "projects"))
		b.stats++
		if err != nil || seenRoot[proj] {
			continue
		}
		seenRoot[proj] = true
		dirs, breach := hpProjectSubdirs(proj, b)
		if breach != "" {
			return nil, breach
		}
		pds = append(pds, dirs...)
	}
	sort.Slice(pds, func(i, j int) bool { return pds[i].mt.After(pds[j].mt) })
	return pds, ""
}

func hpProjectSubdirs(proj string, b *hpJoinBudget) ([]hpProjDir, string) {
	entries, err := os.ReadDir(proj)
	b.stats++
	if err != nil {
		return nil, ""
	}
	var out []hpProjDir
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if breach := b.over(); breach != "" {
			return nil, breach
		}
		b.stats++
		if info, err := e.Info(); err == nil {
			out = append(out, hpProjDir{path: filepath.Join(proj, e.Name()), mt: info.ModTime()})
		}
	}
	return out, ""
}

func hpJoinClaude(sids []string, home string, b *hpJoinBudget) (int, string) {
	pds, breach := hpClaudeProjectDirs(home, b)
	if breach != "" {
		return 0, breach
	}
	for _, sid := range sids {
		for _, pd := range pds {
			if breach := b.over(); breach != "" {
				return 0, breach
			}
			b.stats++
			if fi, err := os.Stat(filepath.Join(pd.path, sid+".jsonl")); err == nil && fi.Mode().IsRegular() {
				return 1, ""
			}
		}
	}
	return 0, b.over()
}

func hpDayHasRollout(day, sid string, b *hpJoinBudget) bool {
	entries, err := os.ReadDir(day)
	b.stats++
	if err != nil {
		return false
	}
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, "rollout-") && strings.HasSuffix(n, "-"+sid+".jsonl") {
			return true
		}
	}
	return false
}

func hpJoinCodex(sids []string, home string, b *hpJoinBudget) (int, string) {
	days := hpCodexRecentDayDirs(home, &b.stats)
	joined := 0
	for _, sid := range sids {
		for _, day := range days {
			if breach := b.over(); breach != "" {
				return joined, breach
			}
			if hpDayHasRollout(day, sid, b) {
				joined++
				break
			}
		}
	}
	return joined, b.over()
}

func hpSubdirNames(dir string, stats *int) []string {
	entries, err := os.ReadDir(dir)
	*stats++
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	return names
}

func hpCodexRecentDayDirs(home string, stats *int) []string {
	root := filepath.Join(home, ".codex", "sessions")
	var days []string
	for _, y := range hpSubdirNames(root, stats) {
		for _, m := range hpSubdirNames(filepath.Join(root, y), stats) {
			for _, d := range hpSubdirNames(filepath.Join(root, y, m), stats) {
				days = append(days, filepath.Join(root, y, m, d))
				if len(days) == hpAttrCodexDays {
					return days
				}
			}
		}
	}
	return days
}

func hpAuditLabelSignal(ctx context.Context, database *db.DB, hid string, now time.Time) bool {
	found, _ := hpAuditLabelSignalRead(ctx, database, hid, now)
	return found
}

func hpAuditLabelSignalRead(ctx context.Context, database *db.DB, hid string, now time.Time) (found, ok bool) {
	clients := hpClientSet(hid)
	if len(clients) == 0 || database == nil || database.SQLDB() == nil {
		return false, true
	}
	if now.IsZero() {
		now = time.Now()
	}
	qctx, cancel := context.WithTimeout(ctx, hpAttrDBTimeout)
	defer cancel()
	args := []any{now.Unix() - hpAttrWindowSec}
	for _, c := range clients {
		args = append(args, c)
	}
	var one int
	err := database.SQLDB().QueryRowContext(qctx, hpLabelSignalSQLText(len(clients)), args...).Scan(&one)
	switch {
	case err == nil:
		return one == 1, true
	case errors.Is(err, sql.ErrNoRows):
		return false, true
	}
	return false, false
}

func hpLabelSignalSQLText(nClients int) string {
	return `SELECT 1 FROM audit_log WHERE timestamp >= ? AND client IN (` + hpPlaceholders(nClients) + `) LIMIT 1`
}

const hpMCPRowsSQL = `SELECT COUNT(*), MAX(timestamp) FROM (SELECT timestamp FROM audit_log WHERE timestamp >= ? AND source = 'mcp' ORDER BY timestamp DESC LIMIT 500)`

func hpAuditMCPRows(ctx context.Context, database *db.DB, now time.Time) (rows int, lastTs int64) {
	rows, lastTs, _ = hpAuditMCPRowsRead(ctx, database, now)
	return rows, lastTs
}

type hpMCPRows struct {
	rows int
	last int64
}

func hpAuditMCPRowsRead(ctx context.Context, database *db.DB, now time.Time) (rows int, lastTs int64, ok bool) {
	if database == nil || database.SQLDB() == nil {
		return 0, 0, true
	}
	if now.IsZero() {
		now = time.Now()
	}
	qctx, cancel := context.WithTimeout(ctx, hpAttrDBTimeout)
	defer cancel()
	var last *int64
	err := database.SQLDB().QueryRowContext(qctx, hpMCPRowsSQL,
		now.Unix()-hpAttrWindowSec).Scan(&rows, &last)
	if err != nil {
		return 0, 0, false
	}
	if last != nil {
		lastTs = *last
	}
	return rows, lastTs, true
}

func hpAttrKeepable(res hpAuditAttr) bool {
	return !res.Stale && !res.Breach && !strings.HasPrefix(res.Reason, "audit query failed")
}

func hpAttrCopy(res hpAuditAttr) hpAuditAttr {
	mix := make(map[string]int, len(res.DecisionMix))
	for k, v := range res.DecisionMix {
		mix[k] = v
	}
	res.DecisionMix = mix
	return res
}
