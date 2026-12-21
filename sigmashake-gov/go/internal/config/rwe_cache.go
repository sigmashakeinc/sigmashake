package config

import (
	"errors"
	"io/fs"
	"os"
	"sync/atomic"
	"time"
)

const ruleWriteEnforcementTTL = time.Second

type ruleWriteEnforcementEntry struct {
	path  string
	mtime int64
	size  int64
	at    time.Time
	value bool
}

var (
	ruleWriteEnforcementCache atomic.Pointer[ruleWriteEnforcementEntry]
	ruleWriteEnforcementNow   = time.Now
)

func cachedRuleWriteEnforcement(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		ruleWriteEnforcementCache.Store(nil)
		if errors.Is(err, fs.ErrNotExist) {
			return true
		}
		return configValueAt(path, "hook", "rule_write_enforcement") != "false"
	}
	now := ruleWriteEnforcementNow()
	mtime, size := fi.ModTime().UnixNano(), fi.Size()
	if e := ruleWriteEnforcementCache.Load(); e != nil && e.path == path && e.mtime == mtime && e.size == size {
		if age := now.Sub(e.at); age >= 0 && age < ruleWriteEnforcementTTL {
			return e.value
		}
	}
	value := configValueAt(path, "hook", "rule_write_enforcement") != "false"
	ruleWriteEnforcementCache.Store(&ruleWriteEnforcementEntry{path: path, mtime: mtime, size: size, at: now, value: value})
	return value
}
