package db

import (
	"path/filepath"
	"strings"
)

func (d *DB) FilePath() string {
	if d == nil {
		return ""
	}
	f := dsnFilePath(d.path)
	if f == "" || strings.Contains(d.path, ":memory:") || strings.Contains(d.path, "mode=memory") {
		return ""
	}
	if abs, err := filepath.Abs(f); err == nil {
		return abs
	}
	return f
}
