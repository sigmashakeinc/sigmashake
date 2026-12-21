package server

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	wsrunPidStartFile  = "pidstart"
	wsrunPidStartSlack = time.Minute
)

type wsrunProcStart struct {
	Token string
	At    time.Time
}

var wsrunProcStartFn = wsrunReadProcStart

func wsrunReadPidStart(dir string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(dir, wsrunPidStartFile))
	if err != nil {
		return "", false
	}
	tok := strings.TrimSpace(string(b))
	return tok, tok != ""
}

func wsrunPidIsWrapper(dir string, meta wsrunJobMeta, pid int) bool {
	if pid <= 0 || !wsrunPidAliveFn(pid) {
		return false
	}
	cur, ok := wsrunProcStartFn(pid)
	if !ok {
		return true
	}
	if saved, has := wsrunReadPidStart(dir); has {
		return saved == cur.Token
	}
	started := time.UnixMilli(meta.StartedAt)
	if cur.At.Before(started.Add(-wsrunPidStartSlack)) ||
		cur.At.After(started.Add(wsrunPidGrace+wsrunPidStartSlack)) {
		return false
	}
	_ = wsrunWriteFileAtomic(filepath.Join(dir, wsrunPidStartFile), []byte(cur.Token+"\n"))
	return true
}
