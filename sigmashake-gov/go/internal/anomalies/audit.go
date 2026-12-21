package anomalies

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

const (
	topN         = 5
	maxDimLen    = 64
	dimHashLen   = 6
	auditTimeout = 5 * time.Second
)

const (
	qAuditRows = `SELECT CAST(timestamp AS INTEGER), decision, rule_id, client
FROM audit_log
WHERE timestamp >= ? AND timestamp < ?`

	TopRulesSQL = `SELECT rule_id, COUNT(*) AS n
FROM audit_log
WHERE timestamp >= ? AND timestamp < ? AND decision IN ('block','ask')
  AND rule_id IS NOT NULL AND rule_id != '' AND ` + wire.SQLNotBuiltinRuleID + `
GROUP BY rule_id
ORDER BY n DESC, rule_id ASC
LIMIT ?`

	qOldest = `SELECT MIN(timestamp) FROM audit_log`
)

var decisionLabels = []struct{ decision, label string }{
	{"allow", "Allow decisions"},
	{"ask", "Ask decisions"},
	{"block", "Block decisions"},
	{"force", "Force decisions"},
}

func AuditLane(ctx context.Context, q Querier, now time.Time, w Window) Lane {
	unreachable := Lane{Source: SourceSSG, Status: StatusUnreachable, Series: []Series{}}
	if q == nil {
		return unreachable
	}
	ctx, cancel := context.WithTimeout(ctx, auditTimeout)
	defer cancel()

	buckets := w.Buckets(now)
	start := buckets[0]
	end := buckets[len(buckets)-1] + w.Bucket

	oldest, hasOldest, err := queryOldest(ctx, q)
	if err != nil {
		return unreachable
	}
	lane := Lane{Source: SourceSSG, Status: StatusOK, Series: []Series{}}
	cut := end
	if hasOldest {
		ms := oldest * 1000
		lane.HistorySince = &ms
		cut = oldest / w.Bucket * w.Bucket
	} else {
		lane.Status = StatusNoData
	}

	counts, err := countAuditRows(ctx, q, w.Bucket, start, end)
	if err != nil {
		return unreachable
	}
	byDecision := pick(counts.decision, decisionNames())
	for _, d := range decisionLabels {
		lane.Series = append(lane.Series, buildSeries("ssg:decision="+d.decision, d.label, buckets, cut, byDecision[d.decision]))
	}

	for _, dim := range []struct {
		cells                  map[cell]int64
		keyPrefix, labelPrefix string
	}{
		{counts.rule, "ssg:rule=", "Rule: "},
		{counts.client, "ssg:client=", "Client: "},
	} {
		vals := topValues(dim.cells, topN)
		lane.Series = appendDim(lane.Series, dim.keyPrefix, dim.labelPrefix, vals, pick(dim.cells, vals), buckets, cut)
	}
	return lane
}

func queryOldest(ctx context.Context, q Querier) (int64, bool, error) {
	rows, err := q.QueryContext(ctx, qOldest)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = rows.Close() }()
	var ts sql.NullInt64
	if rows.Next() {
		if err := rows.Scan(&ts); err != nil {
			return 0, false, err
		}
	}
	if err := rows.Err(); err != nil {
		return 0, false, err
	}
	return ts.Int64, ts.Valid, nil
}

type cell struct {
	val    string
	bucket int64
}

type auditCounts struct {
	decision map[cell]int64
	rule     map[cell]int64
	client   map[cell]int64
}

func countAuditRows(ctx context.Context, q Querier, bucket, start, end int64) (auditCounts, error) {
	counts := auditCounts{decision: map[cell]int64{}, rule: map[cell]int64{}, client: map[cell]int64{}}
	rows, err := q.QueryContext(ctx, qAuditRows, start, end)
	if err != nil {
		return counts, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var ts int64
		var decision, rule, client sql.NullString
		if err := rows.Scan(&ts, &decision, &rule, &client); err != nil {
			return counts, err
		}
		b := ts / bucket * bucket
		switch decision.String {
		case "allow", "ask", "block", "force":
			counts.decision[cell{decision.String, b}]++
		}
		if countsAsRule(rule.String, decision.String) {
			counts.rule[cell{rule.String, b}]++
		}
		if client.String != "" {
			counts.client[cell{client.String, b}]++
		}
	}
	return counts, rows.Err()
}

func countsAsRule(rule, decision string) bool {
	return rule != "" && (decision == "block" || decision == "ask") && !wire.IsBuiltinBlockID(rule)
}

func decisionNames() []string {
	names := make([]string, len(decisionLabels))
	for i, d := range decisionLabels {
		names[i] = d.decision
	}
	return names
}

func topValues(cells map[cell]int64, n int) []string {
	totals := map[string]int64{}
	for c, k := range cells {
		totals[c.val] += k
	}
	vals := make([]string, 0, len(totals))
	for v := range totals {
		vals = append(vals, v)
	}
	sort.Slice(vals, func(i, j int) bool {
		if totals[vals[i]] != totals[vals[j]] {
			return totals[vals[i]] > totals[vals[j]]
		}
		return vals[i] < vals[j]
	})
	if len(vals) > n {
		vals = vals[:n]
	}
	return vals
}

func pick(cells map[cell]int64, vals []string) map[string]map[int64]int64 {
	want := make(map[string]bool, len(vals))
	for _, v := range vals {
		want[v] = true
	}
	out := map[string]map[int64]int64{}
	for c, k := range cells {
		if !want[c.val] {
			continue
		}
		m := out[c.val]
		if m == nil {
			m = map[int64]int64{}
			out[c.val] = m
		}
		m[c.bucket] = k
	}
	return out
}

func buildSeries(key, label string, buckets []int64, cut int64, counts map[int64]int64) Series {
	pts := make([]Point, len(buckets))
	for i, b := range buckets {
		pts[i] = Point{T: b * 1000}
		if b >= cut {
			pts[i].V = val(float64(counts[b]))
		}
	}
	return Series{Key: key, Label: label, Points: pts}
}

func appendDim(dst []Series, keyPrefix, labelPrefix string, vals []string, counts map[string]map[int64]int64, buckets []int64, cut int64) []Series {
	seen := map[string]bool{}
	for _, v := range vals {
		clean := cleanDim(v)
		key := keyPrefix + clean
		if seen[key] {
			continue
		}
		seen[key] = true
		dst = append(dst, buildSeries(key, labelPrefix+clean, buckets, cut, counts[v]))
	}
	return dst
}

func cleanDim(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == maxDimLen {
			sum := sha256.Sum256([]byte(s))
			b.WriteString("~" + hex.EncodeToString(sum[:])[:dimHashLen])
			break
		}
		if unsafeDimRune(r) {
			r = '?'
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

func unsafeDimRune(r rune) bool {
	return r < 0x20 || (r >= 0x7f && r <= 0x9f) || r == utf8.RuneError ||
		unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
}
