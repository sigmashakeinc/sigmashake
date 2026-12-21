package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var errReadOnlyHandle = errors.New("db: audit write on a read-only handle")

const roConnPragmas = "_pragma=busy_timeout(5000)&_pragma=query_only(1)"

func roDSN(path string) string {
	esc := strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").
		Replace(filepath.ToSlash(path))
	return "file:" + esc + "?mode=ro&" + roConnPragmas
}

func OpenReadOnly(path string) (*DB, error) {
	file := dsnFilePath(path)
	if roNeedsWritableOpen(path, file) {
		return Open(path)
	}

	sqlDB, err := sql.Open(cryptDriverName, roDSN(file))
	if err != nil {
		return nil, fmt.Errorf("db.OpenReadOnly: sql.Open %q: %w", path, err)
	}
	sqlDB.SetMaxOpenConns(1)

	pending, err := pendingMigrations(context.Background(), sqlDB)
	if err != nil && !strings.Contains(err.Error(), "no such table") {
		_ = sqlDB.Close()
		return openImmutable(file, err)
	}
	if err != nil || pending > 0 {
		_ = sqlDB.Close()
		d, openErr := Open(path)
		if openErr != nil {
			return nil, fmt.Errorf("db.OpenReadOnly: the schema needs a migration "+
				"and the database cannot be written (run any ssg write verb, "+
				"for example `ssg status`, once with write access): %w", openErr)
		}
		return d, nil
	}
	return &DB{sql: sqlDB, ro: true}, nil
}

func roNeedsWritableOpen(path, file string) bool {
	if file == "" || strings.HasPrefix(file, ":memory:") || strings.Contains(path, "mode=memory") {
		return true
	}
	_, err := os.Stat(file)
	return err != nil
}

func openImmutable(file string, probeErr error) (*DB, error) {
	fail := fmt.Errorf("db.OpenReadOnly: cannot read %q: %w", file, probeErr)
	if fi, err := os.Stat(file + "-wal"); err == nil && fi.Size() > 0 {
		return nil, fail
	}
	sqlDB, err := sql.Open(cryptDriverName, roDSN(file)+"&immutable=1")
	if err != nil {
		return nil, fail
	}
	sqlDB.SetMaxOpenConns(1)
	if pending, err := pendingMigrations(context.Background(), sqlDB); err != nil || pending > 0 {
		_ = sqlDB.Close()
		return nil, fail
	}
	return &DB{sql: sqlDB, ro: true}, nil
}

func pendingMigrations(ctx context.Context, sqlDB *sql.DB) (int, error) {
	rows, err := sqlDB.QueryContext(ctx, `SELECT version FROM schema_versions`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	seen := make(map[int]bool, len(migrations))
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return 0, err
		}
		seen[v] = true
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	pending := 0
	for _, m := range migrations {
		if !seen[m.index] {
			pending++
		}
	}
	return pending, nil
}
