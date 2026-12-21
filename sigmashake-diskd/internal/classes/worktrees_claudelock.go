package classes

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var wtClaudeLockRe = regexp.MustCompile(`^claude session ([^\s()]+) \(pid ([0-9]{1,9}) start ([0-9]{1,19})\)$`)

type wtClaudeLock struct {
	name  string
	pid   int
	start uint64
}

func wtParseClaudeLock(reason string) (wtClaudeLock, bool) {
	m := wtClaudeLockRe.FindStringSubmatch(reason)
	if m == nil {
		return wtClaudeLock{}, false
	}
	pid, err := strconv.Atoi(m[2])
	if err != nil || pid <= 1 {
		return wtClaudeLock{}, false
	}
	start, err := strconv.ParseUint(m[3], 10, 64)
	if err != nil {
		return wtClaudeLock{}, false
	}
	return wtClaudeLock{name: m[1], pid: pid, start: start}, true
}

var wtPidStartCapable = wtHostReadsPidStart

var wtPidStart = wtPidStartTime

func wtParseStatStart(stat string) (uint64, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, false
	}
	f := strings.Fields(stat[i+1:])
	if len(f) < 20 {
		return 0, false
	}
	n, err := strconv.ParseUint(f[19], 10, 64)
	return n, err == nil
}

var (
	wtLockSettle = 2 * time.Second
	wtLockPoll   = 100 * time.Millisecond
)

func wtClaudeLockStale(l wtClaudeLock) bool {
	if !wtPidStartCapable {
		return false
	}
	if !wtAlive(l.pid) {
		return true
	}
	start, ok := wtPidStart(l.pid)
	return ok && start != l.start
}

func wtStaleClaudeLock(e wtEntry) bool {
	l, ok := wtParseClaudeLock(e.lockReason)
	return e.locked && ok && wtClaudeLockStale(l)
}

func (t *wtOp) staleClaudeLockSettled(ctx context.Context, e wtEntry) bool {
	l, ok := wtParseClaudeLock(e.lockReason)
	if !e.locked || !ok {
		return false
	}
	deadline := time.Now().Add(wtLockSettle)
	for {
		if wtClaudeLockStale(l) {
			return true
		}
		if wtLockSettle <= 0 || !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(wtLockPoll):
		}
	}
}

func (t *wtTick) unlockStaleClaude(ctx context.Context, c *wtCand) string {
	if c.unlock == "" {
		return ""
	}
	if l, ok := wtParseClaudeLock(c.unlock); !ok || !wtClaudeLockStale(l) {
		return wtUnlockKept + "the claude lock is not stale any more"
	}
	e, why := t.lockEntryOf(ctx, c)
	if why != "" {
		return why
	}
	if e.locked && e.lockReason != c.unlock {
		return wtUnlockKept + "the lock changed since the check"
	}
	when := "the unlock"
	if !e.locked {
		when = "the removal"
	}
	if why := t.busyBeforeUnlock(c, when); why != "" {
		return why
	}
	if !e.locked {
		return ""
	}
	return t.runUnlock(ctx, c)
}

func (t *wtTick) lockEntryOf(ctx context.Context, c *wtCand) (e wtEntry, why string) {
	r, err := t.git(ctx, t.r.path, "worktree", "list", "--porcelain")
	if f := wtFailure(r, err); f != "" {
		return wtEntry{}, wtUnlockKept + "git worktree list failed: " + f
	}
	for _, e := range wtParseList(r.Stdout) {
		if sameDir(e.path, c.path) {
			return e, ""
		}
	}
	return wtEntry{}, wtUnlockKept + "it is not a worktree of the repo any more"
}

func (t *wtTick) busyBeforeUnlock(c *wtCand, when string) string {
	why, fatal := t.busyNow(c.path)
	switch {
	case fatal != nil:
		return wtUnlockKept + "the process check did not finish: " + fatal.Error()
	case why != "":
		return wtUnlockKept + why + " (found right before " + when + ")"
	}
	return ""
}

func (t *wtTick) runUnlock(ctx context.Context, c *wtCand) string {
	r, err := t.git(ctx, t.r.path, "worktree", "unlock", c.path)
	if f := wtFailure(r, err); f != "" {
		return wtUnlockKept + "git worktree unlock failed: " + f
	}
	t.logf("unlocked the stale claude lock of %s (%s)", c.path, c.unlock)
	return ""
}

const wtUnlockKept = "kept: "

const wtSnapshotNote = "; the tree was reset and cleaned"

var wtSavedSuffixRe = regexp.MustCompile(`^(.*) \(the work is kept on (.+?)(` + regexp.QuoteMeta(wtSnapshotNote) + `)?\)$`)

func wtUnlockKeptPlain(reason string) string {
	rest, ok := strings.CutPrefix(reason, wtUnlockKept)
	if !ok {
		return reason
	}
	m := wtSavedSuffixRe.FindStringSubmatch(rest)
	switch {
	case m == nil:
		return rest
	case m[3] != "":
		return m[1] + "; the work is saved on " + m[2] + ", and the uncommitted changes of the tree are only there: the tree was reset and cleaned"
	}
	return m[1] + "; the work is saved on " + m[2]
}
