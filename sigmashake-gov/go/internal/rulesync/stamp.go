package rulesync

import (
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
)

const scopeStampDDL = `CREATE TABLE IF NOT EXISTS rule_scope_state (
  dir TEXT PRIMARY KEY,
  fingerprint TEXT NOT NULL,
  applied_unix_ms INTEGER NOT NULL
)`

func scopeFingerprint(scopeDirs []string) string {
	var b strings.Builder
	for _, dir := range scopeDirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		b.WriteString("D:")
		b.WriteString(dir)
		b.WriteByte(';')
		if _, err := os.Stat(dir); err != nil {
			b.WriteString("!")
			b.WriteString(err.Error())
			b.WriteByte(';')
			continue
		}
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, werr error) error {
			writeFingerprintEntry(&b, path, d, werr)
			return nil
		})
	}
	return b.String()
}

func writeFingerprintEntry(b *strings.Builder, path string, d fs.DirEntry, werr error) {
	if werr != nil {
		writeFingerprintError(b, path, werr)
		return
	}
	if d.IsDir() || !strings.HasSuffix(d.Name(), ".rules") {
		return
	}
	info, ierr := d.Info()
	if ierr != nil {
		writeFingerprintError(b, path, ierr)
		return
	}
	b.WriteString(path)
	writeStatSig(b, info)
	if d.Type()&fs.ModeSymlink != 0 {
		writeSymlinkTargetSig(b, path)
	}
	b.WriteByte(';')
}

func writeFingerprintError(b *strings.Builder, path string, err error) {
	b.WriteString(path)
	b.WriteString("!")
	b.WriteString(err.Error())
	b.WriteByte(';')
}

func writeSymlinkTargetSig(b *strings.Builder, path string) {
	b.WriteString("->")
	if tinfo, terr := os.Stat(path); terr != nil {
		b.WriteString("!")
		b.WriteString(terr.Error())
	} else {
		writeStatSig(b, tinfo)
	}
}

func writeStatSig(b *strings.Builder, info fs.FileInfo) {
	b.WriteByte('@')
	b.WriteString(info.ModTime().UTC().Format(time.RFC3339Nano))
	b.WriteByte('#')
	b.WriteString(strconv.FormatInt(info.Size(), 10))
}

func scopeFingerprints(scopeDirs []string) map[string]string {
	out := make(map[string]string, len(scopeDirs))
	for _, dir := range cleanScopeDirs(scopeDirs) {
		out[dir] = scopeFingerprint([]string{dir})
	}
	return out
}

func writeScopeStampsTx(ctx context.Context, tx *sql.Tx, stamps map[string]string, appliedUnixMs int64) error {
	if _, err := tx.ExecContext(ctx, scopeStampDDL); err != nil {
		return err
	}
	for dir, fp := range stamps {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO rule_scope_state (dir, fingerprint, applied_unix_ms) VALUES (?, ?, ?)`,
			dir, fp, appliedUnixMs); err != nil {
			return err
		}
	}
	return nil
}

func readScopeStamps(ctx context.Context, database *db.DB) (map[string]string, error) {
	var name string
	err := database.SQLDB().QueryRowContext(ctx,
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'rule_scope_state'`).Scan(&name)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := database.SQLDB().QueryContext(ctx, `SELECT dir, fingerprint FROM rule_scope_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectScopeStamps(rows)
}

type stampRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}

func collectScopeStamps(rows stampRows) (map[string]string, error) {
	out := map[string]string{}
	for rows.Next() {
		var dir, fp string
		if err := rows.Scan(&dir, &fp); err != nil {
			return nil, err
		}
		out[dir] = fp
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func scopesSettled(stamps map[string]string, scopeDirs []string) bool {
	dirs := cleanScopeDirs(scopeDirs)
	if len(dirs) == 0 {
		return false
	}
	for _, dir := range dirs {
		recorded, ok := stamps[dir]
		if !ok || recorded != scopeFingerprint([]string{dir}) {
			return false
		}
	}
	return true
}
