package auditexport

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
)

const (
	FormatJSONL = "jsonl"
	FormatCSV   = "csv"
)

var BatchSize = 500

var Columns = []string{
	"id", "timestamp", "timestamp_unix", "session_id", "user_id", "tool",
	"input", "decision", "rule_id", "rule_source", "rule_source_file",
	"source", "client", "client_ip", "adapter_version", "duration_ns",
	"rules_evaluated", "lines_added", "lines_removed", "signature",
}

type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

type Options struct {
	Since     *int64
	Until     *int64
	SessionID string
	Decision  string
	Format    string
	Limit     int64
	Redact    func(string) string
}

type row struct {
	ID             string  `json:"id"`
	Timestamp      string  `json:"timestamp"`
	TimestampUnix  int64   `json:"timestamp_unix"`
	SessionID      *string `json:"session_id"`
	UserID         *string `json:"user_id"`
	Tool           string  `json:"tool"`
	Input          string  `json:"input"`
	Decision       string  `json:"decision"`
	RuleID         *string `json:"rule_id"`
	RuleSource     *string `json:"rule_source"`
	RuleSourceFile *string `json:"rule_source_file"`
	Source         *string `json:"source"`
	Client         *string `json:"client"`
	ClientIP       *string `json:"client_ip"`
	AdapterVersion *string `json:"adapter_version"`
	DurationNS     *int64  `json:"duration_ns"`
	RulesEvaluated *int64  `json:"rules_evaluated"`
	LinesAdded     *int64  `json:"lines_added"`
	LinesRemoved   *int64  `json:"lines_removed"`
	Signature      *string `json:"signature"`
}

var validDecisions = map[string]string{
	"allow":  "allow",
	"deny":   "block",
	"block":  "block",
	"ask":    "ask",
	"log":    "log",
	"shadow": "shadow",
	"force":  "force",
}

func NormalizeDecision(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "", nil
	}
	if v, ok := validDecisions[s]; ok {
		return v, nil
	}
	return "", fmt.Errorf("invalid decision %q: use allow, deny, ask, log, shadow, or force", s)
}

func NormalizeFormat(s string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", FormatJSONL, "ndjson":
		return FormatJSONL, nil
	case FormatCSV:
		return FormatCSV, nil
	}
	return "", fmt.Errorf("invalid format %q: use jsonl or csv", s)
}

var durationDaysRe = regexp.MustCompile(`^(\d+)d$`)

func ParseTime(raw string, now time.Time) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, errors.New("empty time value")
	}
	if unix, ok := parseTimeAbsolute(s); ok {
		return unix, nil
	}
	if m := durationDaysRe.FindStringSubmatch(s); m != nil {
		days, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil || days <= 0 || days > 36500 {
			return 0, fmt.Errorf("invalid duration %q", raw)
		}
		return now.Add(-time.Duration(days) * 24 * time.Hour).Unix(), nil
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return now.Add(-d).Unix(), nil
	}
	return 0, fmt.Errorf("invalid time %q: use an RFC 3339 time (2026-06-14T02:00:00Z) or a duration (24h, 7d)", raw)
}

func parseTimeAbsolute(s string) (int64, bool) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Unix(), true
		}
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.Unix(), true
	}
	return 0, false
}

func BuildOptions(since, until, format, session, decision string, now time.Time, redact func(string) string) (Options, error) {
	o := Options{Redact: redact, SessionID: strings.TrimSpace(session)}
	var err error
	if o.Format, err = NormalizeFormat(format); err != nil {
		return o, err
	}
	if o.Decision, err = NormalizeDecision(decision); err != nil {
		return o, err
	}
	if strings.TrimSpace(since) != "" {
		v, perr := ParseTime(since, now)
		if perr != nil {
			return o, fmt.Errorf("since: %w", perr)
		}
		o.Since = &v
	}
	if strings.TrimSpace(until) != "" {
		v, perr := ParseTime(until, now)
		if perr != nil {
			return o, fmt.Errorf("until: %w", perr)
		}
		o.Until = &v
	}
	if o.Since != nil && o.Until != nil && *o.Since > *o.Until {
		return o, errors.New("since is later than until")
	}
	return o, nil
}

func (r *row) mask(f func(string) string) {
	if f == nil {
		return
	}
	r.ID = f(r.ID)
	r.Tool = f(r.Tool)
	r.Input = f(r.Input)
	r.Decision = f(r.Decision)
	for _, p := range []*string{
		r.SessionID, r.UserID, r.RuleID, r.RuleSource, r.RuleSourceFile,
		r.Source, r.Client, r.ClientIP, r.AdapterVersion, r.Signature,
	} {
		if p != nil {
			*p = f(*p)
		}
	}
}

const selectSQL = `SELECT rowid, id, tool, input, decision, timestamp, rule_id,
  rule_source, rule_source_file, source, client, client_ip, adapter_version,
  COALESCE(duration_ns, duration_ms * 1000000), rules_evaluated,
  lines_added, lines_removed, signature, session_id, user_id
FROM audit_log WHERE 1=1`

type Result struct {
	Written       int64
	Undecryptable int64
}

func Export(ctx context.Context, q Querier, w io.Writer, o Options) (int64, error) {
	res, err := ExportResult(ctx, q, w, o)
	return res.Written, err
}

func ExportResult(ctx context.Context, q Querier, w io.Writer, o Options) (Result, error) {
	format, err := NormalizeFormat(o.Format)
	if err != nil {
		return Result{}, err
	}
	sink := newSink(w, format)
	if err := sink.begin(); err != nil {
		return Result{}, err
	}

	batch := exportBatchSize()
	if q == nil {
		if err := sink.end(); err != nil {
			return Result{}, fmt.Errorf("audit export: write: %w", err)
		}
		return Result{}, nil
	}
	res, err := exportBatches(ctx, q, sink, o, batch)
	if err != nil {
		return res, err
	}
	if err := sink.end(); err != nil {
		return res, fmt.Errorf("audit export: write: %w", err)
	}
	return res, nil
}

func exportBatches(ctx context.Context, q Querier, sk sink, o Options, batch int) (Result, error) {
	var (
		res    Result
		cursor exportCursor
	)
	for {
		want := exportBatchWant(batch, o.Limit, res.Written)
		if want <= 0 {
			break
		}
		query, args := exportBatchQuery(o, want, cursor)

		rows, lastTS, lastRow, err := readBatch(ctx, q, query, args, want)
		if err != nil {
			return res, err
		}
		if err = writeExportRows(sk, rows, o.Redact, &res); err != nil {
			return res, err
		}
		if len(rows) < want {
			break
		}
		cursor = exportCursor{have: true, ts: lastTS, row: lastRow}
	}
	return res, nil
}

func exportBatchSize() int {
	if BatchSize < 1 {
		return 1
	}
	return BatchSize
}

func exportBatchWant(batch int, limit, written int64) int {
	want := batch
	if limit > 0 && limit-written < int64(want) {
		want = int(limit - written)
	}
	return want
}

func writeExportRows(s sink, rows []row, redact func(string) string, res *Result) error {
	for i := range rows {
		if auditcrypt.IsCiphertext(rows[i].Input) {
			res.Undecryptable++
			continue
		}
		rows[i].mask(redact)
		if err := s.write(&rows[i]); err != nil {
			return fmt.Errorf("audit export: write: %w", err)
		}
		res.Written++
	}
	return nil
}

type exportCursor struct {
	have    bool
	ts, row int64
}

func exportBatchQuery(o Options, want int, c exportCursor) (string, []any) {
	query := selectSQL
	var args []any
	if o.Since != nil {
		query += " AND timestamp >= ?"
		args = append(args, *o.Since)
	}
	if o.Until != nil {
		query += " AND timestamp <= ?"
		args = append(args, *o.Until)
	}
	if o.SessionID != "" {
		query += " AND session_id = ?"
		args = append(args, o.SessionID)
	}
	if o.Decision != "" {
		query += " AND decision = ?"
		args = append(args, o.Decision)
	}
	if c.have {
		query += " AND (timestamp, rowid) > (?, ?)"
		args = append(args, c.ts, c.row)
	}
	query += " ORDER BY timestamp ASC, rowid ASC LIMIT ?"
	args = append(args, want)
	return query, args
}

func readBatch(ctx context.Context, q Querier, query string, args []any, max int) ([]row, int64, int64, error) {
	rs, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("audit export: query: %w", err)
	}
	defer rs.Close()
	out := make([]row, 0, max)
	var lastTS, lastRowid int64
	for rs.Next() {
		var (
			rowid                                                                int64
			r                                                                    row
			ruleID, ruleSrc, ruleSrcFile, source, client, clientIP, adapter, sig sql.NullString
			sessionID, userID                                                    sql.NullString
			dur, evaluated, added, removed                                       sql.NullInt64
		)
		if err := rs.Scan(&rowid, &r.ID, &r.Tool, &r.Input, &r.Decision, &r.TimestampUnix,
			&ruleID, &ruleSrc, &ruleSrcFile, &source, &client, &clientIP, &adapter,
			&dur, &evaluated, &added, &removed, &sig, &sessionID, &userID); err != nil {
			return nil, 0, 0, fmt.Errorf("audit export: scan: %w", err)
		}
		r.Timestamp = time.Unix(r.TimestampUnix, 0).UTC().Format(time.RFC3339)
		r.RuleID, r.RuleSource, r.RuleSourceFile = nstr(ruleID), nstr(ruleSrc), nstr(ruleSrcFile)
		r.Source, r.Client, r.ClientIP, r.AdapterVersion = nstr(source), nstr(client), nstr(clientIP), nstr(adapter)
		r.Signature, r.SessionID, r.UserID = nstr(sig), nstr(sessionID), nstr(userID)
		r.DurationNS, r.RulesEvaluated, r.LinesAdded, r.LinesRemoved = nint(dur), nint(evaluated), nint(added), nint(removed)
		lastTS, lastRowid = r.TimestampUnix, rowid
		out = append(out, r)
	}
	if err := rs.Err(); err != nil {
		return nil, 0, 0, fmt.Errorf("audit export: read: %w", err)
	}
	return out, lastTS, lastRowid, nil
}

func nstr(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	v := n.String
	return &v
}

func nint(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}

type sink interface {
	begin() error
	write(r *row) error
	end() error
}

func newSink(w io.Writer, format string) sink {
	if format == FormatCSV {
		cw := csv.NewWriter(w)
		cw.UseCRLF = true
		return &csvSink{w: cw}
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return &jsonlSink{enc: enc}
}

type jsonlSink struct{ enc *json.Encoder }

func (s *jsonlSink) begin() error { return nil }
func (s *jsonlSink) end() error   { return nil }
func (s *jsonlSink) write(r *row) error {
	return s.enc.Encode(r)
}

type csvSink struct{ w *csv.Writer }

func (s *csvSink) begin() error {
	if err := s.w.Write(Columns); err != nil {
		return err
	}
	return nil
}

func (s *csvSink) end() error {
	s.w.Flush()
	return s.w.Error()
}

func (s *csvSink) write(r *row) error {
	rec := []string{
		CSVSafe(r.ID), r.Timestamp, strconv.FormatInt(r.TimestampUnix, 10),
		CSVSafe(deref(r.SessionID)), CSVSafe(deref(r.UserID)), CSVSafe(r.Tool),
		CSVSafe(r.Input), CSVSafe(r.Decision), CSVSafe(deref(r.RuleID)),
		CSVSafe(deref(r.RuleSource)), CSVSafe(deref(r.RuleSourceFile)),
		CSVSafe(deref(r.Source)), CSVSafe(deref(r.Client)), CSVSafe(deref(r.ClientIP)),
		CSVSafe(deref(r.AdapterVersion)), numStr(r.DurationNS), numStr(r.RulesEvaluated),
		numStr(r.LinesAdded), numStr(r.LinesRemoved), CSVSafe(deref(r.Signature)),
	}
	return s.w.Write(rec)
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func numStr(p *int64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatInt(*p, 10)
}

func CSVSafe(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	return s
}
