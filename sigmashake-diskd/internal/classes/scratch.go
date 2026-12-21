package classes

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
	"github.com/sigmashakeinc/diskd/internal/proc"
)

const scratchLogsName = "scratch-logs"

const (
	slBigLog       = 100 << 20
	slDatedAge     = 8 * idleDay
	slScratchAge   = 4 * idleDay
	slSnapshotKeep = 7
	slSnapshotDays = 14
)

var slSnapshotName = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

var slMainLogs = []string{
	"navi-brain.systemd.log",
	"navi.systemd.log",
	"screen-rotator.log",
	"navi-window.log",
	"predictions-engine.log",
}

var (
	slPidAlive = slPidAliveOS
	slCwdUnder = proc.CwdUnder
)

func NewScratchLogs() core.Class { return scratchLogs{} }

type scratchLogs struct{}

func (scratchLogs) Name() string { return scratchLogsName }

func (scratchLogs) Run(ctx context.Context, g *guard.Guard, o core.Options, enough func() bool) (core.Result, error) {
	r, err := newSlRun(scratchLogsName, ctx, g, o, enough)
	if err != nil {
		return core.Result{Class: scratchLogsName}, err
	}
	if home := slBase(o.Home); home != "" {
		h := filepath.Join(home, ".sigmashake")
		r.truncateLogs(h)
		r.datedLogs(h)
		r.runDirs(filepath.Join(h, "run"))
	}
	r.graphifySnapshots(slBase(o.Mono))
	if !sameDir(o.Scratch, o.RunScratch) {
		r.scratch(slBase(o.Scratch), slBase(o.Home))
	}
	return r.finish()
}

func slBase(p string) string {
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	return filepath.Clean(p)
}

type slRun struct {
	ctx      context.Context
	g        *guard.Guard
	o        core.Options
	enough   func() bool
	now      time.Time
	res      core.Result
	acted    bool
	done     bool
	canceled bool
}

func newSlRun(class string, ctx context.Context, g *guard.Guard, o core.Options, enough func() bool) (*slRun, error) {
	if g == nil {
		return nil, errors.New(class + ": guard is nil")
	}
	now := o.Now
	if now.IsZero() {
		now = time.Now()
	}
	return &slRun{ctx: ctx, g: g, o: o, enough: enough, now: now, res: core.Result{Class: class}}, nil
}

func (r *slRun) logf(format string, args ...any) {
	if r.o.Log != nil {
		fmt.Fprintf(r.o.Log, format+"\n", args...)
	}
}

func (r *slRun) debugf(format string, args ...any) {
	if r.o.Debug != nil {
		fmt.Fprintf(r.o.Debug, format+"\n", args...)
	}
}

func (r *slRun) stop() bool {
	if r.canceled || r.done {
		return true
	}
	if r.ctx.Err() != nil {
		r.canceled = true
		return true
	}
	if r.acted {
		r.acted = false
		if r.enough != nil && r.enough() {
			r.done = true
			return true
		}
	}
	return false
}

func (r *slRun) finish() (core.Result, error) {
	if r.canceled {
		return r.res, r.ctx.Err()
	}
	return r.res, nil
}

func (r *slRun) keep(path, reason string) {
	r.res.Kept = append(r.res.Kept, core.Item{Class: r.res.Class, Path: path, Reason: reason})
	r.debugf("keep %s: %s", path, reason)
}

func (r *slRun) fail(path string, err error) {
	r.res.Errors = append(r.res.Errors, fmt.Sprintf("%s: %v", path, err))
}

func (r *slRun) readErr(path string, err error) {
	if !errors.Is(err, fs.ErrNotExist) {
		r.fail(path, err)
	}
}

func (r *slRun) remove(path, reason string) {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return
	}
	freed, err := r.g.RemoveTree(path)
	r.account(path, reason, freed, err)
}

func (r *slRun) account(path, reason string, freed int64, err error) {
	if recordGuard(&r.res, r.keep, path, reason, freed, err) {
		r.acted = true
	}
}

func (r *slRun) truncateLogs(h string) {
	for _, name := range slMainLogs {
		p := filepath.Join(h, name)
		fi, err := os.Lstat(p)
		if err != nil {
			r.readErr(p, err)
			continue
		}
		if !fi.Mode().IsRegular() || fi.Size() <= slBigLog {
			continue
		}
		if r.stop() {
			return
		}
		freed, terr := r.g.Truncate(p)
		r.account(p, "log over 100 MiB truncated", freed, terr)
	}
}

func slDatedName(name string) bool {
	if ok, _ := filepath.Match("*.log.*", name); ok {
		return true
	}
	return strings.HasPrefix(name, ".eval_counter_") || name == "flight_logs.jsonl.1"
}

func (r *slRun) datedLogs(h string) {
	entries, err := os.ReadDir(h)
	if err != nil {
		r.readErr(h, err)
		return
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !slDatedName(e.Name()) {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil || r.now.Sub(info.ModTime()) < slDatedAge {
			continue
		}
		if r.stop() {
			return
		}
		r.remove(filepath.Join(h, e.Name()), fmt.Sprintf("dated log %d days old or more", int(slDatedAge/idleDay)))
	}
}

func slPid(name string) (int, bool) {
	for _, c := range name {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	pid, err := strconv.Atoi(name)
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

func slPidAliveOS(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return true
	}
	defer func() { _ = p.Release() }()
	err = p.Signal(syscall.Signal(0))
	return err == nil || !errors.Is(err, os.ErrProcessDone)
}

func (r *slRun) runDirs(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		r.readErr(dir, err)
		return
	}
	for _, e := range entries {
		if !e.Type().IsDir() {
			continue
		}
		pid, ok := slPid(e.Name())
		if !ok || slPidAlive(pid) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if sub, serr := os.ReadDir(p); serr != nil || len(sub) > 0 {
			continue
		}
		if r.stop() {
			return
		}
		r.remove(p, "run dir of a dead pid")
	}
}

func (r *slRun) idleUnit(p string, minAge time.Duration, reason string) {
	if cerr := r.g.Check(p); cerr != nil {
		r.keep(p, cerr.Error())
		return
	}
	changed, werr := treeChanged(p, r.now, minAge, true)
	if werr != nil {
		r.keep(p, "cannot read the whole tree: "+werr.Error())
		return
	}
	if changed {
		r.keep(p, fmt.Sprintf("an entry changed or was read in the last %d days", int(minAge/idleDay)))
		return
	}
	used, perr := slCwdUnder(p)
	if perr != nil {
		r.keep(p, "cannot list process working dirs: "+perr.Error())
		return
	}
	if used {
		r.keep(p, "a process works inside it")
		return
	}
	r.remove(p, reason)
}

func (r *slRun) scratch(root, home string) {
	if root == "" {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		r.readErr(root, err)
		return
	}
	names, nerr := loadLiveRunNames(home, r.now)
	for _, e := range entries {
		if r.stop() {
			return
		}
		p := filepath.Join(root, e.Name())
		if nerr != nil {
			r.keep(p, "cannot read the state of the live runs: "+nerr.Error())
			continue
		}
		if file := names.namedBy(p); file != "" {
			r.keep(p, "a live run names it: "+file)
			continue
		}
		r.idleUnit(p, slScratchAge, fmt.Sprintf("agent scratch idle for %d days or more", int(slScratchAge/idleDay)))
	}
}

func (r *slRun) graphifySnapshots(mono string) {
	if mono == "" {
		return
	}
	root := filepath.Join(mono, "graphify-out")
	entries, err := os.ReadDir(root)
	if err != nil {
		r.readErr(root, err)
		return
	}
	r.pruneSnapshots(root, r.snapshotDirs(root, entries))
}

type graphSnap struct {
	name string
	day  time.Time
}

func (r *slRun) snapshotDirs(root string, entries []os.DirEntry) []graphSnap {
	var snaps []graphSnap
	for _, e := range entries {
		if !e.Type().IsDir() || !slSnapshotName.MatchString(e.Name()) {
			continue
		}
		day, perr := time.ParseInLocation("2006-01-02", e.Name(), r.now.Location())
		if perr != nil {
			r.keep(filepath.Join(root, e.Name()), "the name is not a date")
			continue
		}
		snaps = append(snaps, graphSnap{e.Name(), day})
	}
	sort.Slice(snaps, func(i, j int) bool { return snaps[i].name < snaps[j].name })
	return snaps
}

func (r *slRun) pruneSnapshots(root string, snaps []graphSnap) {
	days := int(findAge(slSnapshotDays) / idleDay)
	for i, s := range snaps {
		p := filepath.Join(root, s.name)
		switch {
		case i >= len(snaps)-slSnapshotKeep:
			r.keep(p, fmt.Sprintf("one of the newest %d snapshots", slSnapshotKeep))
		case r.now.Sub(s.day) < findAge(slSnapshotDays):
			r.keep(p, fmt.Sprintf("the snapshot is less than %d days old", days))
		default:
			if r.stop() {
				return
			}
			r.idleUnit(p, findAge(slSnapshotDays), fmt.Sprintf("graphify snapshot %d days old or more", days))
		}
	}
}
