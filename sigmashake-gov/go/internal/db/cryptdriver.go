package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
)

const cryptDriverName = "ssg-sqlite"

var auditKeyLoadTimeout = 5 * time.Second

func innerDriver() driver.Driver {
	h, err := sql.Open("sqlite", "")
	if err != nil {
		panic("db: the modernc sqlite driver is not registered: " + err.Error())
	}
	d := h.Driver()
	if err := h.Close(); err != nil {
		panic("db: closing the probe handle: " + err.Error())
	}
	return d
}

func newCryptDriver(in driver.Driver) driver.Driver {
	base := cryptDriver{in: in}
	if dc, ok := in.(driver.DriverContext); ok {
		return &cryptDriverCtx{cryptDriver: base, inCtx: dc}
	}
	return &base
}

func init() {
	sql.Register(cryptDriverName, newCryptDriver(innerDriver()))
}

var (
	auditKeyring atomic.Pointer[auditcrypt.Keyring]

	auditKeyLoader   atomic.Pointer[keyLoader]
	auditKeyLoadErrs atomic.Int64

	keyringCbMu sync.Mutex
	keyringCbs  []func()
)

func SetAuditKeyring(kr *auditcrypt.Keyring) {
	auditKeyring.Store(kr)
	if kr == nil {
		return
	}
	runKeyringCallbacks()
}

func runKeyringCallbacks() {
	keyringCbMu.Lock()
	cbs := append([]func(){}, keyringCbs...)
	keyringCbMu.Unlock()
	for _, cb := range cbs {
		func() {
			defer func() { _ = recover() }()
			cb()
		}()
	}
}

func AuditKeyring() *auditcrypt.Keyring { return auditKeyring.Load() }

func OnAuditKeyringLoaded(fn func()) {
	if fn == nil {
		return
	}
	keyringCbMu.Lock()
	keyringCbs = append(keyringCbs, fn)
	keyringCbMu.Unlock()
}

func SetAuditKeyringForTest(t interface {
	Helper()
	Cleanup(func())
}, kr *auditcrypt.Keyring) {
	t.Helper()
	prev := auditKeyring.Swap(kr)
	t.Cleanup(func() { auditKeyring.Store(prev) })
}

type keyLoader struct {
	fn      func(context.Context) (*auditcrypt.Keyring, error)
	started atomic.Bool
	done    chan struct{}
}

func SetAuditKeyLoader(fn func(context.Context) (*auditcrypt.Keyring, error)) {
	if fn == nil {
		auditKeyLoader.Store(nil)
		return
	}
	auditKeyLoader.Store(&keyLoader{fn: fn, done: make(chan struct{})})
}

func AuditKeyLoadErrors() int64 { return auditKeyLoadErrs.Load() }

func (l *keyLoader) run() {
	var once sync.Once
	release := func() { once.Do(func() { close(l.done) }) }
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), auditKeyLoadTimeout)
	defer cancel()
	type result struct {
		kr  *auditcrypt.Keyring
		err error
	}
	ch := make(chan result, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				ch <- result{err: errors.New("audit key loader panicked")}
			}
		}()
		kr, err := l.fn(ctx)
		ch <- result{kr: kr, err: err}
	}()
	select {
	case r := <-ch:
		if r.err != nil || r.kr == nil {
			auditKeyLoadErrs.Add(1)
			return
		}
		auditKeyring.Store(r.kr)
		release()
		runKeyringCallbacks()
	case <-ctx.Done():
		auditKeyLoadErrs.Add(1)
	}
}

func lazyLoadKeyring() *auditcrypt.Keyring {
	l := auditKeyLoader.Load()
	if l == nil {
		return nil
	}
	if l.started.CompareAndSwap(false, true) {
		go l.run()
	}
	<-l.done
	return auditKeyring.Load()
}

func openCiphertext(s string) (string, bool) {
	kr := auditKeyring.Load()
	if kr == nil {
		if !auditcrypt.IsCiphertext(s) {
			return "", false
		}
		if kr = lazyLoadKeyring(); kr == nil {
			return "", false
		}
	}
	return kr.Open(s)
}

func decryptValues(dest []driver.Value) {
	for i := range dest {
		s, ok := dest[i].(string)
		if !ok || len(s) < len(auditcrypt.Prefix) || s[0] != auditcrypt.Prefix[0] ||
			!strings.HasPrefix(s, auditcrypt.Prefix) {
			continue
		}
		if plain, ok := openCiphertext(s); ok {
			dest[i] = plain
		}
	}
}

type cryptDriver struct{ in driver.Driver }

func (d *cryptDriver) Open(name string) (driver.Conn, error) {
	c, err := d.in.Open(name)
	if err != nil {
		return nil, err
	}
	return wrapConn(c), nil
}

type cryptDriverCtx struct {
	cryptDriver
	inCtx driver.DriverContext
}

func (d *cryptDriverCtx) OpenConnector(name string) (driver.Connector, error) {
	c, err := d.inCtx.OpenConnector(name)
	if err != nil {
		return nil, err
	}
	return &cryptConnector{in: c, drv: d}, nil
}

type cryptConnector struct {
	in  driver.Connector
	drv driver.Driver
}

func (c *cryptConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.in.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return wrapConn(conn), nil
}

func (c *cryptConnector) Driver() driver.Driver { return c.drv }

func (c *cryptConnector) Close() error {
	if cl, ok := c.in.(io.Closer); ok {
		return cl.Close()
	}
	return nil
}

type cryptConn struct {
	in    driver.Conn
	prep  driver.ConnPrepareContext
	begin driver.ConnBeginTx
	exec  driver.ExecerContext
	query driver.QueryerContext
	ping  driver.Pinger
	reset driver.SessionResetter
	valid driver.Validator
}

func newCryptConn(in driver.Conn) cryptConn {
	c := cryptConn{in: in}
	c.prep, _ = in.(driver.ConnPrepareContext)
	c.begin, _ = in.(driver.ConnBeginTx)
	c.exec, _ = in.(driver.ExecerContext)
	c.query, _ = in.(driver.QueryerContext)
	c.ping, _ = in.(driver.Pinger)
	c.reset, _ = in.(driver.SessionResetter)
	c.valid, _ = in.(driver.Validator)
	return c
}

type cryptConnNVC struct {
	cryptConn
	nvc driver.NamedValueChecker
}

func (c *cryptConnNVC) CheckNamedValue(nv *driver.NamedValue) error {
	return c.nvc.CheckNamedValue(nv)
}

func wrapConn(in driver.Conn) driver.Conn {
	if n, ok := in.(driver.NamedValueChecker); ok {
		return &cryptConnNVC{cryptConn: newCryptConn(in), nvc: n}
	}
	c := newCryptConn(in)
	return &c
}

func (c *cryptConn) Prepare(query string) (driver.Stmt, error) {
	s, err := c.in.Prepare(query)
	if err != nil {
		return nil, err
	}
	return wrapStmt(s), nil
}

func (c *cryptConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if c.prep != nil {
		s, err := c.prep.PrepareContext(ctx, query)
		if err != nil {
			return nil, err
		}
		return wrapStmt(s), nil
	}
	s, err := c.in.Prepare(query)
	if err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		_ = s.Close()
		return nil, ctx.Err()
	default:
	}
	return wrapStmt(s), nil
}

func (c *cryptConn) Close() error { return c.in.Close() }

//nolint:staticcheck // driver.Conn requires Begin.
func (c *cryptConn) Begin() (driver.Tx, error) { return c.in.Begin() }

func (c *cryptConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if c.begin != nil {
		return c.begin.BeginTx(ctx, opts)
	}
	if opts.Isolation != driver.IsolationLevel(sql.LevelDefault) {
		return nil, errors.New("sql: driver does not support non-default isolation level")
	}
	if opts.ReadOnly {
		return nil, errors.New("sql: driver does not support read-only transactions")
	}
	tx, err := c.in.Begin() //nolint:staticcheck // fallback for a driver without BeginTx.
	if err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		_ = tx.Rollback()
		return nil, ctx.Err()
	default:
	}
	return tx, nil
}

func (c *cryptConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if c.exec != nil {
		return c.exec.ExecContext(ctx, query, args)
	}
	return nil, driver.ErrSkip
}

func (c *cryptConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if c.query != nil {
		rows, err := c.query.QueryContext(ctx, query, args)
		if err != nil {
			return nil, err
		}
		return wrapRows(rows), nil
	}
	return nil, driver.ErrSkip
}

//nolint:staticcheck // the deprecated Execer is forwarded for fidelity.
func (c *cryptConn) Exec(query string, args []driver.Value) (driver.Result, error) {
	if e, ok := c.in.(driver.Execer); ok {
		return e.Exec(query, args)
	}
	return nil, driver.ErrSkip
}

//nolint:staticcheck // the deprecated Queryer is forwarded for fidelity.
func (c *cryptConn) Query(query string, args []driver.Value) (driver.Rows, error) {
	if q, ok := c.in.(driver.Queryer); ok {
		rows, err := q.Query(query, args)
		if err != nil {
			return nil, err
		}
		return wrapRows(rows), nil
	}
	return nil, driver.ErrSkip
}

func (c *cryptConn) Ping(ctx context.Context) error {
	if c.ping != nil {
		return c.ping.Ping(ctx)
	}
	return nil
}

func (c *cryptConn) ResetSession(ctx context.Context) error {
	if c.reset != nil {
		return c.reset.ResetSession(ctx)
	}
	return nil
}

func (c *cryptConn) IsValid() bool {
	if c.valid != nil {
		return c.valid.IsValid()
	}
	return true
}

type cryptStmt struct {
	in    driver.Stmt
	exec  driver.StmtExecContext
	query driver.StmtQueryContext
}

type cryptStmtNVC struct {
	cryptStmt
	nvc driver.NamedValueChecker
}

func (s *cryptStmtNVC) CheckNamedValue(nv *driver.NamedValue) error {
	return s.nvc.CheckNamedValue(nv)
}

func wrapStmt(in driver.Stmt) driver.Stmt {
	s := cryptStmt{in: in}
	s.exec, _ = in.(driver.StmtExecContext)
	s.query, _ = in.(driver.StmtQueryContext)
	if n, ok := in.(driver.NamedValueChecker); ok {
		return &cryptStmtNVC{cryptStmt: s, nvc: n}
	}
	return &s
}

func (s *cryptStmt) Close() error  { return s.in.Close() }
func (s *cryptStmt) NumInput() int { return s.in.NumInput() }

//nolint:staticcheck // driver.Stmt requires Exec.
func (s *cryptStmt) Exec(args []driver.Value) (driver.Result, error) { return s.in.Exec(args) }

//nolint:staticcheck // driver.Stmt requires Query.
func (s *cryptStmt) Query(args []driver.Value) (driver.Rows, error) {
	rows, err := s.in.Query(args)
	if err != nil {
		return nil, err
	}
	return wrapRows(rows), nil
}

func (s *cryptStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	if s.exec != nil {
		return s.exec.ExecContext(ctx, args)
	}
	dargs, err := namedValuesToValues(args)
	if err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	return s.in.Exec(dargs) //nolint:staticcheck // fallback for a stmt without ExecContext.
}

func (s *cryptStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	if s.query != nil {
		rows, err := s.query.QueryContext(ctx, args)
		if err != nil {
			return nil, err
		}
		return wrapRows(rows), nil
	}
	dargs, err := namedValuesToValues(args)
	if err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	rows, err := s.in.Query(dargs) //nolint:staticcheck // fallback for a stmt without QueryContext.
	if err != nil {
		return nil, err
	}
	return wrapRows(rows), nil
}

func namedValuesToValues(args []driver.NamedValue) ([]driver.Value, error) {
	out := make([]driver.Value, len(args))
	for i, nv := range args {
		if nv.Name != "" {
			return nil, errors.New("sql: driver does not support the use of Named Parameters")
		}
		out[i] = nv.Value
	}
	return out, nil
}

type cryptRows struct{ in driver.Rows }

type cryptRowsSets struct {
	cryptRows
	sets driver.RowsNextResultSet
}

func (r *cryptRowsSets) HasNextResultSet() bool { return r.sets.HasNextResultSet() }
func (r *cryptRowsSets) NextResultSet() error   { return r.sets.NextResultSet() }

func wrapRows(in driver.Rows) driver.Rows {
	if n, ok := in.(driver.RowsNextResultSet); ok {
		return &cryptRowsSets{cryptRows: cryptRows{in: in}, sets: n}
	}
	return &cryptRows{in: in}
}

func (r *cryptRows) Columns() []string { return r.in.Columns() }
func (r *cryptRows) Close() error      { return r.in.Close() }

func (r *cryptRows) Next(dest []driver.Value) error {
	if err := r.in.Next(dest); err != nil {
		return err
	}
	decryptValues(dest)
	return nil
}

var scanTypeAny = reflect.TypeOf(new(any)).Elem()

func (r *cryptRows) ColumnTypeScanType(index int) reflect.Type {
	if t, ok := r.in.(driver.RowsColumnTypeScanType); ok {
		return t.ColumnTypeScanType(index)
	}
	return scanTypeAny
}

func (r *cryptRows) ColumnTypeDatabaseTypeName(index int) string {
	if t, ok := r.in.(driver.RowsColumnTypeDatabaseTypeName); ok {
		return t.ColumnTypeDatabaseTypeName(index)
	}
	return ""
}

func (r *cryptRows) ColumnTypeLength(index int) (int64, bool) {
	if t, ok := r.in.(driver.RowsColumnTypeLength); ok {
		return t.ColumnTypeLength(index)
	}
	return 0, false
}

func (r *cryptRows) ColumnTypeNullable(index int) (bool, bool) {
	if t, ok := r.in.(driver.RowsColumnTypeNullable); ok {
		return t.ColumnTypeNullable(index)
	}
	return false, false
}

func (r *cryptRows) ColumnTypePrecisionScale(index int) (int64, int64, bool) {
	if t, ok := r.in.(driver.RowsColumnTypePrecisionScale); ok {
		return t.ColumnTypePrecisionScale(index)
	}
	return 0, 0, false
}
