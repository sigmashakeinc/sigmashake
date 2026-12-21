package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/secretmask"

	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type DB struct {
	sql           *sql.DB
	path          string
	rp            readPool
	auditMu       sync.RWMutex
	auditStmt     *sql.Stmt
	auditFPStmt   atomic.Pointer[sql.Stmt]
	ro            bool
	closed        bool
	auditPrepares atomic.Int64
	auditExecs    atomic.Int64

	idxMu     sync.Mutex
	idxDone   chan struct{}
	idxCancel context.CancelFunc
	idxClosed bool

	walMu        sync.Mutex
	walDone      chan struct{}
	walCancel    context.CancelFunc
	walClosed    bool
	walTruncates atomic.Int64
}

type AuditEntry struct {
	ID              string
	Tool            string
	Input           string
	RuleID          *string
	Decision        string
	Timestamp       int64
	DurationNS      *int64
	Signature       *string
	RulesEvaluated  *int64
	Source          *string
	Client          *string
	SessionID       *string
	UserID          *string
	RuleSource      *string
	RuleSourceFile  *string
	ShadowedRuleIDs *string
	AdapterVersion  *string
	ClientIP        *string
	LinesAdded      *int64
	LinesRemoved    *int64
	AdapterOrigin   *string
	Reason          *string
	InputPrepared   bool
}

type Rule struct {
	ID             string
	Priority       int
	Severity       string
	Decision       string
	Target         string
	Groups         string
	Message        string
	Prompt         *string
	Substitute     *string
	Context        *string
	Enabled        int
	SourceFile     *string
	ExceptionsJSON *string
	Category       *string
	Tags           *string
}

func Open(path string) (*DB, error) {
	return OpenContext(context.Background(), path)
}

func OpenContext(ctx context.Context, path string) (*DB, error) {
	if dir := filepath.Dir(dsnFilePath(path)); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	seedFreshFromTemplate(path)
	return openMigratedContext(ctx, path)
}

func openMigrated(path string) (*DB, error) {
	return openMigratedContext(context.Background(), path)
}

func openMigratedContext(ctx context.Context, path string) (*DB, error) {
	sqlDB, err := sql.Open(cryptDriverName, pragmaDSN(path))
	if err != nil {
		return nil, fmt.Errorf("db.Open: sql.Open %q: %w", path, err)
	}

	sqlDB.SetMaxOpenConns(1)

	db := &DB{sql: sqlDB, path: path}

	if err := db.applyBaseSchema(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	if err := db.applyMigrations(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	if err := db.prepareAuditStmt(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}

	return db, nil
}

var (
	freshTemplateOnce  sync.Once
	freshTemplateBytes []byte
)

var templateOpen = openMigrated

func seedFreshFromTemplate(path string) {
	if !seedPathEligible(path) {
		return
	}
	freshTemplateOnce.Do(buildFreshTemplate)
	if freshTemplateBytes == nil {
		return
	}
	writeTemplateLink(path)
}

var fullMigrationCount = len(migrations)

func seedPathEligible(path string) bool {
	if !testing.Testing() || len(migrations) != fullMigrationCount ||
		path == "" || path == ":memory:" ||
		strings.HasPrefix(path, "file:") || strings.Contains(path, "?") {
		return false
	}
	for _, p := range []string{path, path + "-wal", path + "-shm", path + "-journal"} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return true
}

func writeTemplateLink(path string) {
	f, err := os.CreateTemp("", "ssg-db-seed-*")
	if err != nil {
		return
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	_, werr := f.Write(freshTemplateBytes)
	if cerr := f.Close(); werr != nil || cerr != nil {
		return
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		return
	}
	_ = os.Link(tmp, path)
}

func buildFreshTemplate() {
	dir, err := os.MkdirTemp("", "ssg-db-template-")
	if err != nil {
		return
	}
	defer func() { _ = os.RemoveAll(dir) }()
	p := filepath.Join(dir, "template.db")
	d, err := templateOpen(p)
	if err != nil {
		return
	}
	if err := d.Close(); err != nil {
		return
	}
	if _, err := os.Lstat(p + "-wal"); !errors.Is(err, os.ErrNotExist) {
		return
	}
	if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
		freshTemplateBytes = b
	}
}

func (d *DB) Close() error {
	d.stopAuditIndexBuild()
	d.stopWALMaintenance()
	d.auditMu.Lock()
	d.closed = true
	if d.auditStmt != nil {
		_ = d.auditStmt.Close()
		d.auditStmt = nil
	}
	d.closeAuditFPStmt()
	d.auditMu.Unlock()
	if d.sql == nil {
		return nil
	}
	_ = d.rp.close()
	return d.sql.Close()
}

func (d *DB) SQLDB() *sql.DB { return d.sql }

const connPragmas = "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)" +
	"&_pragma=synchronous(NORMAL)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)" +
	"&_pragma=journal_size_limit(67108864)&_pragma=secure_delete(1)"

func dsnFilePath(path string) string {
	path = strings.TrimPrefix(path, "file:")
	if i := strings.Index(path, "?"); i >= 0 {
		path = path[:i]
	}
	return path
}

func pragmaDSN(path string) string {
	if path == "" {
		return path
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + connPragmas
}

const baseSchema = `
CREATE TABLE IF NOT EXISTS rules (
  id TEXT PRIMARY KEY,
  priority INTEGER NOT NULL DEFAULT 50,
  severity TEXT NOT NULL DEFAULT 'warning',
  decision TEXT NOT NULL DEFAULT 'log',
  target TEXT NOT NULL DEFAULT 'any',
  groups TEXT NOT NULL,
  message TEXT NOT NULL,
  prompt TEXT,
  substitute TEXT,
  context TEXT,
  enabled INTEGER NOT NULL DEFAULT 1,
  source_file TEXT
);

CREATE TABLE IF NOT EXISTS audit_log (
  id TEXT PRIMARY KEY,
  tool TEXT NOT NULL,
  input TEXT NOT NULL,
  rule_id TEXT,
  decision TEXT NOT NULL,
  timestamp INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_timestamp   ON audit_log(timestamp);
CREATE INDEX IF NOT EXISTS idx_audit_decision    ON audit_log(decision);
CREATE INDEX IF NOT EXISTS idx_audit_tool        ON audit_log(tool);
CREATE INDEX IF NOT EXISTS idx_audit_ts_decision ON audit_log(timestamp, decision);

CREATE TABLE IF NOT EXISTS pending_approvals (
  id TEXT PRIMARY KEY,
  tool TEXT NOT NULL,
  input TEXT NOT NULL,
  rule_id TEXT NOT NULL,
  rule_message TEXT NOT NULL,
  prompt TEXT,
  decision TEXT,
  created_at INTEGER NOT NULL,
  resolved_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_pending_created ON pending_approvals(created_at);

CREATE TABLE IF NOT EXISTS debug_frames (
  frame_id TEXT PRIMARY KEY,
  trace_id TEXT NOT NULL,
  parent_frame_id TEXT,
  stage TEXT NOT NULL,
  tool TEXT NOT NULL,
  rule_id TEXT,
  ts_start_ns TEXT NOT NULL,
  ts_end_ns TEXT NOT NULL,
  timestamp_ms INTEGER NOT NULL,
  result TEXT NOT NULL,
  error_json TEXT,
  input_preview TEXT,
  snapshot_hash TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_debug_frames_ts    ON debug_frames(timestamp_ms);
CREATE INDEX IF NOT EXISTS idx_debug_frames_trace ON debug_frames(trace_id, timestamp_ms);

CREATE TABLE IF NOT EXISTS schema_versions (
  version INTEGER PRIMARY KEY,
  applied_at INTEGER NOT NULL,
  sql_sha256 TEXT NOT NULL,
  description TEXT
);
`

func (d *DB) applyBaseSchema(ctx context.Context) error {
	stmts := splitStatements(baseSchema)
	for _, stmt := range stmts {
		if _, err := d.sql.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("db.applyBaseSchema: %w (stmt: %.80s)", err, stmt)
		}
	}
	return nil
}

type migration struct {
	index int
	label string
	sql   string
}

var migrations = []migration{
	{0, "v0.2.0", `ALTER TABLE rules ADD COLUMN substitute TEXT`},
	{1, "v0.3.0", `ALTER TABLE audit_log ADD COLUMN duration_ms INTEGER`},
	{2, "v0.9.3", `ALTER TABLE audit_log ADD COLUMN duration_ns INTEGER`},
	{3, "v0.13.0", `ALTER TABLE audit_log ADD COLUMN synced INTEGER DEFAULT 0`},
	{4, "v0.13.0", `ALTER TABLE audit_log ADD COLUMN signature TEXT`},
	{5, "v0.14.0", `ALTER TABLE audit_log ADD COLUMN rules_evaluated INTEGER`},
	{6, "v0.14.1", `ALTER TABLE audit_log ADD COLUMN source TEXT`},
	{7, "v0.14.2", `SELECT 1`},
	{8, "v0.15.0", `ALTER TABLE audit_log ADD COLUMN client TEXT`},
	{9, "v0.15.1", `CREATE INDEX IF NOT EXISTS idx_audit_synced ON audit_log(synced) WHERE synced = 0`},
	{10, "v0.22.2", `ALTER TABLE rules ADD COLUMN source_file TEXT`},
	{11, "v0.26.2", `ALTER TABLE audit_log ADD COLUMN session_id TEXT`},
	{12, "v0.26.2", `ALTER TABLE audit_log ADD COLUMN user_id TEXT`},
	{13, "v0.26.2", `CREATE INDEX IF NOT EXISTS idx_audit_session ON audit_log(session_id)`},
	{14, "v0.26.2", `CREATE INDEX IF NOT EXISTS idx_audit_user ON audit_log(user_id)`},
	{15, "v0.29.85", `ALTER TABLE rules ADD COLUMN context TEXT`},
	{16, "(approvals)", `ALTER TABLE pending_approvals ADD COLUMN source TEXT`},
	{17, "v0.30.0", `ALTER TABLE rules ADD COLUMN exceptions_json TEXT`},
	{18, "v0.30.0", `CREATE TABLE IF NOT EXISTS exception_sources (
  id TEXT PRIMARY KEY,
  url TEXT NOT NULL,
  auth TEXT,
  interval_sec INTEGER NOT NULL DEFAULT 3600,
  last_fetched_at INTEGER,
  etag TEXT,
  last_count INTEGER,
  last_error TEXT
)`},
	{19, "v0.30.0", `CREATE TABLE IF NOT EXISTS exception_audit (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  exception_id TEXT NOT NULL,
  rule_id TEXT NOT NULL,
  action TEXT NOT NULL,
  actor TEXT NOT NULL,
  timestamp INTEGER NOT NULL,
  detail TEXT
)`},
	{20, "v0.30.0", `CREATE INDEX IF NOT EXISTS idx_except_audit_rule ON exception_audit(rule_id, timestamp)`},
	{21, "v0.30.0", `CREATE INDEX IF NOT EXISTS idx_except_audit_action ON exception_audit(action, timestamp)`},
	{22, "v0.30.x", `ALTER TABLE rules ADD COLUMN category TEXT`},
	{23, "v0.30.x", `ALTER TABLE rules ADD COLUMN tags TEXT`},
	{24, "(provenance)", `ALTER TABLE audit_log ADD COLUMN rule_source TEXT`},
	{25, "(provenance)", `ALTER TABLE audit_log ADD COLUMN rule_source_file TEXT`},
	{26, "(provenance)", `ALTER TABLE audit_log ADD COLUMN shadowed_rule_ids TEXT`},
	{27, "(provenance)", `ALTER TABLE audit_log ADD COLUMN adapter_version TEXT`},
	{28, "(approvals)", `ALTER TABLE pending_approvals ADD COLUMN decided_by TEXT`},
	{29, "v0.30.x", `CREATE TABLE IF NOT EXISTS config_integrity (
  id TEXT PRIMARY KEY,
  row_kind TEXT NOT NULL DEFAULT 'baseline',
  path TEXT NOT NULL,
  sha256_baseline TEXT,
  sha256_last TEXT,
  size INTEGER DEFAULT 0,
  mode INTEGER DEFAULT 0,
  kind TEXT,
  harness TEXT,
  state TEXT DEFAULT 'absent',
  status TEXT DEFAULT 'ok',
  tamper_count INTEGER DEFAULT 0,
  timestamp_created INTEGER DEFAULT 0,
  timestamp_last_check INTEGER DEFAULT 0,
  drift_kind TEXT DEFAULT '',
  severity TEXT DEFAULT '',
  resolved INTEGER DEFAULT 0
)`},
	{30, "v0.30.x", `ALTER TABLE config_integrity ADD COLUMN domain TEXT NOT NULL DEFAULT 'config'`},
	{31, "v0.31.0", `ALTER TABLE audit_log ADD COLUMN client_ip TEXT`},
	{32, "(line-delta)", `ALTER TABLE audit_log ADD COLUMN lines_added INTEGER`},
	{33, "(line-delta)", `ALTER TABLE audit_log ADD COLUMN lines_removed INTEGER`},
	{34, "(adapter-origin)", `ALTER TABLE audit_log ADD COLUMN adapter_origin TEXT`},
	{35, "(sessions-agg)", `CREATE INDEX IF NOT EXISTS idx_audit_session_agg ON audit_log(client, session_id, tool, decision, rule_id, timestamp)`},
	{36, "(operator-rbac)", `CREATE TABLE IF NOT EXISTS operator_access_audit (
  id INTEGER PRIMARY KEY,
  ts INTEGER NOT NULL,
  principal_id TEXT,
  role TEXT,
  method TEXT,
  pattern TEXT,
  class TEXT,
  decision TEXT NOT NULL CHECK (decision IN ('allow','deny')),
  remote TEXT
)`},
	{37, "(operator-rbac)", `CREATE INDEX IF NOT EXISTS idx_operator_access_ts ON operator_access_audit(ts)`},
	{38, "(operator-rbac)", `CREATE INDEX IF NOT EXISTS idx_operator_access_decision ON operator_access_audit(decision, id)`},
	{39, "(operator-rbac)", `CREATE INDEX IF NOT EXISTS idx_operator_access_key ON operator_access_audit(decision, principal_id, pattern, id)`},
	{40, "(operator-rbac)", `CREATE INDEX IF NOT EXISTS idx_operator_access_principal ON operator_access_audit(decision, principal_id, id)`},
	{41, "(audit-protection)", `ALTER TABLE audit_log ADD COLUMN input_fp TEXT`},
	{42, "(audit-protection)", `ALTER TABLE audit_log ADD COLUMN chain_seq INTEGER`},
	{43, "(audit-protection)", `ALTER TABLE audit_log ADD COLUMN prev_hash TEXT`},
	{44, "(audit-protection)", `ALTER TABLE audit_log ADD COLUMN row_hash TEXT`},
	{45, "(audit-protection)", `CREATE TABLE IF NOT EXISTS audit_chain_state (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  head_seq INTEGER NOT NULL,
  head_prev_hash TEXT NOT NULL,
  tip_seq INTEGER NOT NULL,
  tip_hash TEXT NOT NULL,
  head_unsigned_recorded INTEGER NOT NULL DEFAULT 0,
  head_unsigned_unrecorded INTEGER NOT NULL DEFAULT 0,
  tip_lost INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL,
  seal_kid TEXT,
  sig TEXT,
  prune_owner TEXT
)`},
	{46, "(audit-protection)", `CREATE TABLE IF NOT EXISTS audit_chain_deletes (
  chain_seq INTEGER PRIMARY KEY,
  row_hash TEXT,
  ts INTEGER,
  deleted_at INTEGER NOT NULL
)`},
	{47, "(audit-protection)", `CREATE TRIGGER IF NOT EXISTS audit_log_chain_delete AFTER DELETE ON audit_log
WHEN OLD.chain_seq IS NOT NULL AND (SELECT prune_owner FROM audit_chain_state WHERE id = 1) IS NULL
BEGIN
  INSERT OR REPLACE INTO audit_chain_deletes (chain_seq, row_hash, ts, deleted_at)
  VALUES (OLD.chain_seq, OLD.row_hash, OLD.timestamp, CAST(strftime('%s','now') AS INTEGER));
END`},
	{48, "(audit-protection)", `CREATE TABLE IF NOT EXISTS audit_crypt_state (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  audit_hwm INTEGER NOT NULL DEFAULT 0,
  approvals_hwm INTEGER NOT NULL DEFAULT 0,
  target TEXT
)`},
	{49, "(audit-reason)", `ALTER TABLE audit_log ADD COLUMN reason TEXT`},
}

func (d *DB) applyMigrations(ctx context.Context) error {
	for _, m := range migrations {
		sqlText := m.sql

		_, execErr := d.sql.ExecContext(ctx, sqlText)
		if execErr != nil && !isBenignMigrationError(execErr) {
			return fmt.Errorf("db.applyMigrations[%d]: %w", m.index, execErr)
		}

		digest := sha256Hex(sqlText)
		desc := descriptionFor(sqlText)
		now := time.Now().Unix()
		_, err := d.sql.ExecContext(ctx,
			`INSERT OR IGNORE INTO schema_versions (version, applied_at, sql_sha256, description)
			 VALUES (?, ?, ?, ?)`,
			m.index, now, digest, desc,
		)
		if err != nil {
			return fmt.Errorf("db.applyMigrations[%d] schema_versions insert: %w", m.index, err)
		}
	}
	return nil
}

func isBenignMigrationError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate column name") ||
		strings.Contains(msg, "already exists") ||
		strings.Contains(msg, "table already exists") ||
		strings.Contains(msg, "index already exists")
}

var deferredAuditIndexes = []string{
	`CREATE INDEX IF NOT EXISTS idx_audit_client_ts ON audit_log(client, timestamp)`,
	auditMCPIndexSQL,
	`CREATE INDEX IF NOT EXISTS idx_audit_chain_seq ON audit_log(chain_seq) WHERE chain_seq IS NOT NULL`,
}

const auditMCPIndexSQL = `CREATE INDEX IF NOT EXISTS idx_audit_mcp_ts ON audit_log(timestamp) WHERE source = 'mcp'`

func (d *DB) RunDeferredMigrations(ctx context.Context) error {
	var first error
	if _, err := d.sql.ExecContext(ctx,
		`UPDATE audit_log SET source = 'legacy' WHERE source IS NULL`); err != nil {
		first = fmt.Errorf("db.RunDeferredMigrations: %w", err)
	}
	for _, stmt := range deferredAuditIndexes {
		if _, err := d.sql.ExecContext(ctx, stmt); err != nil && first == nil {
			first = fmt.Errorf("db.RunDeferredMigrations: index: %w", err)
		}
	}
	return first
}

const auditInsertSQL = `
INSERT INTO audit_log (
  id, tool, input, rule_id, decision, timestamp,
  duration_ns, signature, rules_evaluated, source, client,
  session_id, user_id, rule_source, rule_source_file,
  shadowed_rule_ids, adapter_version, client_ip, lines_added, lines_removed,
  adapter_origin, reason
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

const auditPrepareTimeout = 5 * time.Second

func (d *DB) prepareAuditStmt(ctx context.Context) error {
	stmt, err := d.newAuditStmt(ctx)
	if err != nil {
		return err
	}
	d.auditStmt = stmt
	return nil
}

func (d *DB) newAuditStmt(ctx context.Context) (*sql.Stmt, error) {
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditPrepareTimeout)
	defer cancel()
	stmt, err := d.sql.PrepareContext(pctx, auditInsertSQL)
	if err != nil {
		return nil, fmt.Errorf("db.prepareAuditStmt: %w", err)
	}
	d.auditPrepares.Add(1)
	return stmt, nil
}

const auditInputMaxBytes = 8192

func TruncateAuditInput(s string) string {
	if len(s) <= auditInputMaxBytes {
		return s
	}
	return CutAuditInput(s, len(s), sha256.Sum256([]byte(s)))
}

const auditCutMarker = "…[truncated "

const auditCutMarkerMaxBytes = 48

func CutAuditInput(head string, origLen int, sum [32]byte) string {
	hexSuffix := hex.EncodeToString(sum[:4])
	cut := min(len(head), auditInputMaxBytes)
	for cut > 0 && cut < len(head) && !utf8.RuneStart(head[cut]) {
		cut--
	}
	return fmt.Sprintf("%s%s%dB #%s]", head[:cut], auditCutMarker, origLen, hexSuffix)
}

func IsCutAuditInput(s string) bool {
	if len(s) > auditInputMaxBytes+auditCutMarkerMaxBytes {
		return false
	}
	i := strings.LastIndex(s, auditCutMarker)
	if i < 0 || i > auditInputMaxBytes {
		return false
	}
	length, tail, ok := strings.Cut(s[i+len(auditCutMarker):], "B #")
	if !ok || length == "" || len(length) > 12 || len(tail) != 9 || tail[8] != ']' {
		return false
	}
	return auditAllBytes(length, "0123456789") && auditAllBytes(tail[:8], "0123456789abcdef")
}

func auditAllBytes(s, set string) bool {
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(set, s[i]) < 0 {
			return false
		}
	}
	return true
}

func auditPreparedInput(e AuditEntry) string {
	if e.InputPrepared {
		if m := secretmask.Mask(e.Input); IsCutAuditInput(m) {
			return m
		}
	}
	return PrepareAuditInput(e.Input)
}

func PrepareAuditInput(raw string) string {
	return TruncateAuditInput(secretmask.Mask(raw))
}

const AuditWriteTimeout = 5 * time.Second

func auditWriteContext(ctx context.Context) (context.Context, context.CancelFunc) {
	base := context.WithoutCancel(ctx)
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) < AuditWriteTimeout {
		return context.WithDeadline(base, dl)
	}
	return context.WithTimeout(base, AuditWriteTimeout)
}

func (d *DB) LogAudit(ctx context.Context, e AuditEntry) error {
	if d.ro || d.sql == nil {
		return errReadOnlyHandle
	}
	ctx, cancel := auditWriteContext(ctx)
	defer cancel()
	args := auditArgs(e)
	start := time.Now()
	used, err := d.execAudit(ctx, args)
	if err == nil {
		return nil
	}
	if errors.Is(err, errAuditClosed) {
		return fmt.Errorf("db.LogAudit: %w", err)
	}
	if used != nil && !auditStmtNeedsReprepare(err) {
		return d.logAuditStmtOK(ctx, start, args, err)
	}
	return d.logAuditReprepare(ctx, start, args, used)
}

func (d *DB) logAuditStmtOK(ctx context.Context, start time.Time, args []any, err error) error {
	if isConstraintErr(err) || isCtxErr(err) {
		return fmt.Errorf("db.LogAudit retry: %w", err)
	}
	if !isBusyErr(err) {
		if _, err = d.execAudit(ctx, args); err == nil {
			return nil
		}
	}
	if isBusyErr(err) {
		err = d.retryAuditBusy(ctx, start, args, err)
		if err == nil {
			return nil
		}
	}
	return fmt.Errorf("db.LogAudit retry: %w", err)
}

func (d *DB) logAuditReprepare(ctx context.Context, start time.Time, args []any, used *sql.Stmt) error {
	if repErr := d.reprepareAuditStmtIfCurrent(ctx, used); repErr != nil {
		return fmt.Errorf("db.LogAudit: reprepare: %w", repErr)
	}
	_, retryErr := d.execAudit(ctx, args)
	if retryErr == nil {
		return nil
	}
	if isBusyErr(retryErr) {
		retryErr = d.retryAuditBusy(ctx, start, args, retryErr)
		if retryErr == nil {
			return nil
		}
	}
	return fmt.Errorf("db.LogAudit retry: %w", retryErr)
}

func auditArgs(e AuditEntry) []any {
	prepared := auditPreparedInput(e)
	args := append(make([]any, 0, auditArgsLen+1),
		e.ID, e.Tool, prepared, e.RuleID, e.Decision, e.Timestamp,
		e.DurationNS, nil,
		e.RulesEvaluated, e.Source, e.Client,
		e.SessionID, e.UserID, e.RuleSource, e.RuleSourceFile,
		e.ShadowedRuleIDs, e.AdapterVersion, e.ClientIP, e.LinesAdded, e.LinesRemoved,
		e.AdapterOrigin, auditReasonArg(e.Reason),
	)
	if !auditEncryptWrites.Load() {
		return args
	}
	return sealAuditArgs(args, e.Tool, prepared)
}

const AuditReasonMaxRunes = 300

func PrepareAuditReason(raw string) string {
	return CutRunes(secretmask.Mask(raw), AuditReasonMaxRunes)
}

func CutRunes(s string, n int) string {
	if len(s) <= n || utf8.RuneCountInString(s) <= n {
		return s
	}
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos]
		}
		i++
	}
	return s
}

func auditReasonArg(r *string) any {
	if r == nil || *r == "" {
		return nil
	}
	return PrepareAuditReason(*r)
}

var auditInsertOnceSQL = auditInsertSQL + " ON CONFLICT(id) DO NOTHING"

func (d *DB) LogAuditOnce(ctx context.Context, e AuditEntry) error {
	if d.ro || d.sql == nil {
		return errReadOnlyHandle
	}
	d.auditMu.RLock()
	closed := d.closed
	d.auditMu.RUnlock()
	if closed {
		return fmt.Errorf("db.LogAuditOnce: %w", errAuditClosed)
	}
	if e.ID == "" {
		return errors.New("db.LogAuditOnce: empty id")
	}
	ctx, cancel := auditWriteContext(ctx)
	defer cancel()
	args := auditArgs(e)
	start := time.Now()
	exec := func() error {
		q := auditInsertOnceSQL
		if len(args) > auditArgsLen {
			q = auditInsertOnceFPSQL
		}
		_, err := d.sql.ExecContext(ctx, q, args...)
		return err
	}
	err := exec()
	if err != nil && isBusyErr(err) {
		err = d.retryBusy(ctx, start, err, exec)
	}
	if err != nil {
		return fmt.Errorf("db.LogAuditOnce: %w", err)
	}
	return nil
}

func (d *DB) AuditRowExists(ctx context.Context, id string) (bool, error) {
	if d.sql == nil {
		return false, errAuditClosed
	}
	ctx, cancel := auditWriteContext(ctx)
	defer cancel()
	var one int
	err := d.sql.QueryRowContext(ctx, `SELECT 1 FROM audit_log WHERE id = ? LIMIT 1`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("db.AuditRowExists: %w", err)
	}
	return true, nil
}

var auditBusyBackoff = []time.Duration{
	25 * time.Millisecond,
	50 * time.Millisecond,
	100 * time.Millisecond,
	200 * time.Millisecond,
	400 * time.Millisecond,
}

var auditBusyBudget = 800 * time.Millisecond

func (d *DB) retryAuditBusy(ctx context.Context, start time.Time, args []any, last error) error {
	return d.retryBusy(ctx, start, last, func() error {
		_, err := d.execAudit(ctx, args)
		return err
	})
}

func (d *DB) retryBusy(ctx context.Context, start time.Time, last error, exec func() error) error {
	for _, wait := range auditBusyBackoff {
		if time.Since(start)+wait > auditBusyBudget {
			return last
		}
		select {
		case <-ctx.Done():
			return last
		case <-time.After(wait):
		}
		err := exec()
		if err == nil {
			return nil
		}
		last = err
		if !isBusyErr(err) {
			return last
		}
	}
	return last
}

func isBusyErr(err error) bool {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	switch sqliteErr.Code() & 0xff {
	case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
		return true
	}
	return false
}

func isConstraintErr(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_CONSTRAINT
}

func isCtxErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func auditStmtNeedsReprepare(err error) bool {
	if err == nil || isCtxErr(err) {
		return false
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_SCHEMA {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "statement is closed") ||
		strings.Contains(msg, "no such table") ||
		strings.Contains(msg, "no such column")
}

func (d *DB) reprepareAuditStmtLocked(ctx context.Context) error {
	stmt, err := d.newAuditStmt(ctx)
	if err != nil {
		return err
	}
	if d.auditStmt != nil {
		_ = d.auditStmt.Close()
	}
	d.auditStmt = stmt
	return nil
}

func (d *DB) reprepareAuditStmt(ctx context.Context) error {
	d.auditMu.Lock()
	defer d.auditMu.Unlock()
	return d.reprepareAuditStmtLocked(ctx)
}

func (d *DB) reprepareAuditStmtIfCurrent(ctx context.Context, failed *sql.Stmt) error {
	d.auditMu.Lock()
	defer d.auditMu.Unlock()
	if d.closed {
		return errAuditClosed
	}
	if d.auditStmt != nil && d.auditStmt != failed {
		return nil
	}
	return d.reprepareAuditStmtLocked(ctx)
}

var errAuditNoStmt = errors.New("db: no prepared audit statement")

var errAuditClosed = errors.New("db: audit write on a closed handle")

func (d *DB) execAudit(ctx context.Context, args []any) (*sql.Stmt, error) {
	d.auditMu.RLock()
	defer d.auditMu.RUnlock()
	if d.closed {
		return nil, errAuditClosed
	}
	if len(args) > auditArgsLen {
		return d.execAuditFP(ctx, args)
	}
	stmt := d.auditStmt
	if stmt == nil {
		return nil, errAuditNoStmt
	}
	d.auditExecs.Add(1)
	_, err := stmt.ExecContext(ctx, args...)
	return stmt, err
}

func (d *DB) BackfillSignature(ctx context.Context, id, sigHex string) error {
	_, err := d.sql.ExecContext(ctx,
		`UPDATE audit_log SET signature = ? WHERE id = ?`, sigHex, id)
	if err != nil {
		return fmt.Errorf("db.BackfillSignature: %w", err)
	}
	return nil
}

var (
	auditLogMaxRows     int64 = 50_000
	auditLogAbsoluteMax int64 = 500_000
)

const (
	auditMinRetentionSec = 86_400
	auditRotationBatch   = 5_000
)

func (d *DB) RotateAuditLog(ctx context.Context) error {
	if err := d.rotateTier1(ctx); err != nil {
		return err
	}

	if err := d.rotateTier2(ctx); err != nil {
		return err
	}

	_ = d.rotateTier3(ctx)

	return nil
}

func (d *DB) rotateTier1(ctx context.Context) error {
	for {
		var count int64
		if err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log`).Scan(&count); err != nil {
			return fmt.Errorf("db.rotateTier1 count: %w", err)
		}
		if count <= auditLogAbsoluteMax {
			break
		}
		excess := count - auditLogAbsoluteMax
		batchSize := int64(auditRotationBatch)
		if excess < batchSize {
			batchSize = excess
		}
		_, err := DeleteAuditPrefix(ctx, d.sql, nil, batchSize)
		if err != nil {
			return fmt.Errorf("db.rotateTier1 delete: %w", err)
		}
	}
	return nil
}

func (d *DB) rotateTier2(ctx context.Context) error {
	cutoff := time.Now().Unix() - auditMinRetentionSec
	for {
		var count int64
		if err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log`).Scan(&count); err != nil {
			return fmt.Errorf("db.rotateTier2 count: %w", err)
		}
		if count <= auditLogMaxRows {
			break
		}
		excess := count - auditLogMaxRows
		batchSize := int64(auditRotationBatch)
		if excess < batchSize {
			batchSize = excess
		}
		rowsAffected, err := DeleteAuditPrefix(ctx, d.sql, &cutoff, batchSize)
		if err != nil {
			return fmt.Errorf("db.rotateTier2 delete: %w", err)
		}
		if rowsAffected == 0 {
			break
		}
	}
	return nil
}

func (d *DB) rotateTier3(ctx context.Context) error {
	var tableExists int
	err := d.sql.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='dbstat'`,
	).Scan(&tableExists)
	if err != nil || tableExists == 0 {
		return nil
	}

	return nil
}

func (d *DB) EnsureCostLedger(ctx context.Context) error {
	stmts := splitStatements(`
CREATE TABLE IF NOT EXISTS cost_ledger (
  id TEXT PRIMARY KEY,
  ts INTEGER NOT NULL,
  client TEXT,
  tool TEXT NOT NULL,
  capability TEXT NOT NULL,
  decision TEXT NOT NULL,
  usd REAL NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_cost_ts         ON cost_ledger(ts);
CREATE INDEX IF NOT EXISTS idx_cost_client     ON cost_ledger(client);
CREATE INDEX IF NOT EXISTS idx_cost_capability ON cost_ledger(capability);
`)
	return execAll(ctx, d.sql, stmts)
}

func (d *DB) EnsureWorkflow(ctx context.Context) error {
	stmts := splitStatements(`
CREATE TABLE IF NOT EXISTS workflow_runs (
  id TEXT PRIMARY KEY,
  workflow_name TEXT NOT NULL,
  started_at INTEGER NOT NULL,
  finished_at INTEGER,
  status TEXT NOT NULL,
  trigger TEXT
);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_started ON workflow_runs(started_at);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_name    ON workflow_runs(workflow_name);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_status  ON workflow_runs(status);

CREATE TABLE IF NOT EXISTS workflow_gate_runs (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL,
  gate_id TEXT NOT NULL,
  started_at INTEGER NOT NULL,
  finished_at INTEGER,
  exit_code INTEGER,
  decision TEXT NOT NULL,
  command TEXT NOT NULL,
  stdout_tail TEXT,
  stderr_tail TEXT,
  duration_ms INTEGER,
  FOREIGN KEY (run_id) REFERENCES workflow_runs(id)
);
CREATE INDEX IF NOT EXISTS idx_gate_runs_run  ON workflow_gate_runs(run_id);
CREATE INDEX IF NOT EXISTS idx_gate_runs_gate ON workflow_gate_runs(gate_id);
`)
	if err := execAll(ctx, d.sql, stmts); err != nil {
		return err
	}
	if _, err := d.sql.ExecContext(ctx, `ALTER TABLE workflow_gate_runs ADD COLUMN duration_ms INTEGER`); err != nil && !isBenignMigrationError(err) {
		return err
	}
	return nil
}

func (d *DB) EnsureProductivity(ctx context.Context) error {
	stmts := splitStatements(`
CREATE TABLE IF NOT EXISTS productivity_daily (
  date TEXT NOT NULL,
  project TEXT NOT NULL,
  agent TEXT NOT NULL,
  score REAL NOT NULL,
  total_decisions INTEGER NOT NULL,
  decisions_per_min REAL NOT NULL,
  retry_rate REAL NOT NULL,
  force_rate REAL NOT NULL,
  blocked_ratio REAL NOT NULL,
  approval_latency_p50_ms REAL NOT NULL,
  window_start_ts INTEGER NOT NULL,
  window_end_ts INTEGER NOT NULL,
  computed_at INTEGER NOT NULL,
  PRIMARY KEY (date, project, agent)
);
CREATE INDEX IF NOT EXISTS idx_prod_daily_date ON productivity_daily(date);
`)
	return execAll(ctx, d.sql, stmts)
}

func (d *DB) EnsureConfigIntegrityIndexes(ctx context.Context) error {
	stmts := splitStatements(`
CREATE INDEX IF NOT EXISTS idx_cfgintegrity_kind     ON config_integrity(row_kind);
CREATE INDEX IF NOT EXISTS idx_cfgintegrity_path     ON config_integrity(path);
CREATE INDEX IF NOT EXISTS idx_cfgintegrity_resolved ON config_integrity(row_kind, resolved);
CREATE INDEX IF NOT EXISTS idx_cfgintegrity_created  ON config_integrity(row_kind, timestamp_created);
CREATE INDEX IF NOT EXISTS idx_cfgintegrity_dom_kind ON config_integrity(domain, row_kind);
CREATE INDEX IF NOT EXISTS idx_cfgintegrity_dom_res  ON config_integrity(domain, row_kind, resolved);
`)
	return execAll(ctx, d.sql, stmts)
}

var auditRuleIndexes = []string{
	`CREATE INDEX IF NOT EXISTS idx_audit_rule_cover
	   ON audit_log(rule_id, decision, timestamp, duration_ns, duration_ms, client, session_id, tool)
	   WHERE rule_id IS NOT NULL AND rule_id != ''`,
	`CREATE INDEX IF NOT EXISTS idx_audit_dec_rule
	   ON audit_log(decision, rule_id, timestamp)
	   WHERE rule_id IS NOT NULL AND rule_id != ''`,
	auditMCPIndexSQL,
	AuditRulesPerfIndexSQL,
}

var auditIndexMaxBuildRows int64 = 200_000

var auditIndexRecheckEvery = 5 * time.Minute

func (d *DB) EnsureAuditRuleIndexes(ctx context.Context) error {
	_, err := ensureAuditRuleIndexes(ctx, d.sql)
	return err
}

func ensureAuditRuleIndexes(ctx context.Context, h *sql.DB) (built bool, err error) {
	var rows int64
	if err := h.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log`).Scan(&rows); err != nil {
		return false, fmt.Errorf("db.EnsureAuditRuleIndexes count: %w", err)
	}
	if rows > auditIndexMaxBuildRows {
		return false, nil
	}
	for _, stmt := range auditRuleIndexes {
		if _, err := h.ExecContext(ctx, stmt); err != nil {
			return false, fmt.Errorf("db.EnsureAuditRuleIndexes: %w", err)
		}
	}
	return true, nil
}

func (d *DB) EnsureAuditRuleIndexesAsync() <-chan struct{} {
	d.idxMu.Lock()
	defer d.idxMu.Unlock()
	if d.idxDone != nil {
		return d.idxDone
	}
	if d.idxClosed {
		closed := make(chan struct{})
		close(closed)
		return closed
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	d.idxDone, d.idxCancel = done, cancel
	go d.runAuditIndexBuild(ctx, done)
	return done
}

var (
	auditIndexRetryFirst = time.Second
	auditIndexRetryMax   = time.Minute
)

var auditIndexBuildBusyMS = 0

var auditIndexLogf = func(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format, args...)
}

func (d *DB) runAuditIndexBuild(ctx context.Context, done chan struct{}) {
	defer close(done)
	h, closeH := d.buildHandle()
	defer closeH()
	retryWait := auditIndexRetryFirst
	for {
		built, err := ensureAuditRuleIndexes(ctx, h)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if !isBusyErr(err) {
				auditIndexLogf("ssg: audit index build failed: %v\n", err)
				return
			}
			auditIndexLogf("ssg: audit index build busy, retry in %s: %v\n", retryWait, err)
			t := time.NewTimer(retryWait)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
			if retryWait *= 2; retryWait > auditIndexRetryMax {
				retryWait = auditIndexRetryMax
			}
			continue
		}
		if built {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(auditIndexRecheckEvery):
		}
	}
}

func (d *DB) buildHandle() (*sql.DB, func()) {
	f := dsnFilePath(d.path)
	if f == "" || strings.Contains(d.path, ":memory:") || strings.Contains(d.path, "mode=memory") {
		return d.sql, func() {}
	}
	dsn := pragmaDSN(d.path)
	if auditIndexBuildBusyMS > 0 {
		dsn = strings.ReplaceAll(dsn, "busy_timeout(5000)", fmt.Sprintf("busy_timeout(%d)", auditIndexBuildBusyMS))
	}
	h, err := sql.Open(cryptDriverName, dsn)
	if err != nil {
		return d.sql, func() {}
	}
	h.SetMaxOpenConns(1)
	return h, func() { _ = h.Close() }
}

func (d *DB) stopAuditIndexBuild() {
	d.idxMu.Lock()
	d.idxClosed = true
	done, cancel := d.idxDone, d.idxCancel
	d.idxMu.Unlock()
	if done == nil {
		return
	}
	cancel()
	<-done
}

func (d *DB) EnsureSinkCursor(ctx context.Context) error {
	stmts := splitStatements(`
CREATE TABLE IF NOT EXISTS audit_sink_cursor (
  sink_id TEXT PRIMARY KEY,
  last_rowid INTEGER NOT NULL DEFAULT 0,
  last_sent_at INTEGER NOT NULL DEFAULT 0,
  last_status TEXT,
  last_error TEXT,
  dropped_count INTEGER NOT NULL DEFAULT 0
);
`)
	return execAll(ctx, d.sql, stmts)
}

func (d *DB) ListRules(ctx context.Context) ([]Rule, error) {
	return listRules(ctx, d.sql)
}

func ListRulesTx(ctx context.Context, tx *sql.Tx) ([]Rule, error) {
	return listRules(ctx, tx)
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func listRules(ctx context.Context, q queryer) ([]Rule, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, priority, severity, decision, target, groups, message,
		       prompt, substitute, context, enabled, source_file,
		       exceptions_json, category, tags
		FROM rules
		ORDER BY priority DESC`)
	if err != nil {
		return nil, fmt.Errorf("db.ListRules: %w", err)
	}
	defer rows.Close()

	var rules []Rule
	for rows.Next() {
		var r Rule
		if err := rows.Scan(
			&r.ID, &r.Priority, &r.Severity, &r.Decision, &r.Target,
			&r.Groups, &r.Message,
			&r.Prompt, &r.Substitute, &r.Context,
			&r.Enabled, &r.SourceFile,
			&r.ExceptionsJSON, &r.Category, &r.Tags,
		); err != nil {
			return nil, fmt.Errorf("db.ListRules scan: %w", err)
		}
		rules = append(rules, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db.ListRules rows: %w", err)
	}
	return rules, nil
}

func (d *DB) DataVersion(ctx context.Context) (int64, error) {
	var v int64
	if err := d.sql.QueryRowContext(ctx, "PRAGMA data_version").Scan(&v); err != nil {
		return 0, fmt.Errorf("db.DataVersion: %w", err)
	}
	return v, nil
}

func (d *DB) RulesFingerprint(ctx context.Context) (string, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, priority, severity, decision, target, groups, message,
		       prompt, substitute, context, enabled, source_file,
		       exceptions_json, category, tags
		FROM rules
		ORDER BY id`)
	if err != nil {
		return "", fmt.Errorf("db.RulesFingerprint: %w", err)
	}
	defer rows.Close()

	h := sha256.New()
	for rows.Next() {
		var r Rule
		if err := rows.Scan(
			&r.ID, &r.Priority, &r.Severity, &r.Decision, &r.Target,
			&r.Groups, &r.Message,
			&r.Prompt, &r.Substitute, &r.Context,
			&r.Enabled, &r.SourceFile,
			&r.ExceptionsJSON, &r.Category, &r.Tags,
		); err != nil {
			return "", fmt.Errorf("db.RulesFingerprint scan: %w", err)
		}
		fmt.Fprintf(h, "%s\x00%d\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%d\x00%s\x00%s\x00%s\x00%s\x00",
			r.ID, r.Priority, r.Severity, r.Decision, r.Target, r.Groups, r.Message,
			strOrEmpty(r.Prompt), strOrEmpty(r.Substitute), strOrEmpty(r.Context),
			r.Enabled, strOrEmpty(r.SourceFile),
			strOrEmpty(r.ExceptionsJSON), strOrEmpty(r.Category), strOrEmpty(r.Tags))
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("db.RulesFingerprint rows: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func strOrEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

var ErrAllowWithoutConditions = errors.New("db: ALLOW rule has no conditions")

func (d *DB) UpsertRule(ctx context.Context, r Rule) error {
	return upsertRule(ctx, d.sql, r, false)
}

func UpsertRuleTx(ctx context.Context, tx *sql.Tx, r Rule) error {
	return upsertRule(ctx, tx, r, false)
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func upsertRule(ctx context.Context, x execer, r Rule, allowOwned bool) error {
	if err := refuseBuiltinID(r.ID); err != nil {
		return fmt.Errorf("db.UpsertRule %q: %w", r.ID, err)
	}
	if !allowOwned {
		if err := refuseOwnedWrite(ctx, x, r); err != nil {
			return fmt.Errorf("db.UpsertRule %q: %w", r.ID, err)
		}
	}
	if strings.EqualFold(strings.TrimSpace(r.Decision), "allow") {
		switch strings.TrimSpace(r.Groups) {
		case "", "[]", "null":
			return fmt.Errorf("db.UpsertRule %q: %w", r.ID, ErrAllowWithoutConditions)
		}
	}
	_, err := x.ExecContext(ctx, `
		INSERT OR REPLACE INTO rules (
			id, priority, severity, decision, target, groups, message,
			prompt, substitute, context, enabled, source_file,
			exceptions_json, category, tags
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.Priority, r.Severity, r.Decision, r.Target,
		r.Groups, r.Message,
		r.Prompt, r.Substitute, r.Context,
		r.Enabled, r.SourceFile,
		r.ExceptionsJSON, r.Category, r.Tags,
	)
	if err != nil {
		return fmt.Errorf("db.UpsertRule %q: %w", r.ID, err)
	}
	return nil
}

var whitespaceSqueeze = regexp.MustCompile(`\s+`)

func descriptionFor(sqlText string) string {
	normalised := strings.TrimSpace(whitespaceSqueeze.ReplaceAllString(sqlText, " "))
	if len(normalised) <= 80 {
		return normalised
	}
	return normalised[:80] + "…"
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func splitStatements(sql string) []string {
	parts := strings.Split(sql, ";")
	var stmts []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			stmts = append(stmts, p)
		}
	}
	return stmts
}

func execAll(ctx context.Context, db *sql.DB, stmts []string) error {
	for _, stmt := range stmts {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("execAll: %w (stmt: %.80s)", err, stmt)
		}
	}
	return nil
}

var ErrNotFound = errors.New("db: not found")
