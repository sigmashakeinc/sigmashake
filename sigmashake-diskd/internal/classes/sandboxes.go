package classes

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
	"github.com/sigmashakeinc/diskd/internal/proc"
)

const (
	sandboxClassName = "run-sandboxes"
	runDirPrefix     = "mono-run-"
	newestClones     = 3
	activeIdle       = 6 * time.Hour
	plainIdle        = 72 * time.Hour
)

var cwdUnder = proc.CwdUnder

var errStop = errors.New("stop: enough space")

type runSandboxes struct {
	sweep bool
}

func NewRunSandboxes(sweep bool) core.Class { return runSandboxes{sweep: sweep} }

func (runSandboxes) Name() string { return sandboxClassName }

type sbRun struct {
	sweep bool
	g     *guard.Guard
	o     core.Options
	now   time.Time
	res   *core.Result
}

func (c runSandboxes) Run(ctx context.Context, g *guard.Guard, o core.Options, enough func() bool) (core.Result, error) {
	res := core.Result{Class: sandboxClassName}
	if o.Home == "" {
		return res, errors.New("run-sandboxes: Home is empty")
	}
	r := &sbRun{sweep: c.sweep, g: g, o: o, now: o.Now, res: &res}
	if r.now.IsZero() {
		r.now = time.Now()
	}
	for _, base := range []string{filepath.Join(o.Home, ".sigmashake"), filepath.Join(o.Home, ".cache")} {
		if err := r.runBase(ctx, base, enough); err != nil {
			if errors.Is(err, errStop) {
				return res, nil
			}
			return res, err
		}
	}
	return res, nil
}

func (r *sbRun) runBase(ctx context.Context, base string, enough func() bool) error {
	entries, err := os.ReadDir(base)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.res.Errors = append(r.res.Errors, err.Error())
		}
		return nil
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), runDirPrefix) || !e.Type().IsDir() {
			continue
		}
		if !r.o.InVolume(filepath.Join(base, e.Name())) {
			continue
		}
		if err := r.runDir(ctx, filepath.Join(base, e.Name()), enough); err != nil {
			return err
		}
	}
	return nil
}

type candidate struct {
	path  string
	mtime time.Time
	clone bool
}

type sbKind int

const (
	sbSkip sbKind = iota
	sbPlain
	sbClone
)

func (r *sbRun) runDir(ctx context.Context, dir string, enough func() bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		r.res.Errors = append(r.res.Errors, err.Error())
		return nil
	}
	plain, clones := r.classifyAll(dir, entries)
	plain = r.holdPlain(dir, plain)
	cands := r.pickCandidates(plain, clones)
	for _, c := range cands {
		if err := ctx.Err(); err != nil {
			return err
		}
		if enough != nil && enough() {
			return errStop
		}
		r.judge(c)
	}
	return nil
}

func (r *sbRun) classifyAll(dir string, entries []fs.DirEntry) (plain, clones []candidate) {
	for _, e := range entries {
		if !e.Type().IsDir() {
			continue
		}
		c, kind := r.classify(filepath.Join(dir, e.Name()), e)
		switch kind {
		case sbPlain:
			plain = append(plain, c)
		case sbClone:
			clones = append(clones, c)
		}
	}
	return plain, clones
}

func (r *sbRun) classify(p string, e fs.DirEntry) (candidate, sbKind) {
	info, err := e.Info()
	if err != nil {
		r.keep(p, "cannot read the dir: "+err.Error())
		return candidate{}, sbSkip
	}
	gi, err := os.Lstat(filepath.Join(p, ".git"))
	switch {
	case err == nil && gi.IsDir():
		return candidate{p, info.ModTime(), true}, sbClone
	case err == nil:
		r.keep(p, "not a clone: .git is not a directory, the worktree class decides")
	case errors.Is(err, fs.ErrNotExist):
		if r.sweep {
			r.keep(p, "not a clone, the sweep judges only clones")
			return candidate{}, sbSkip
		}
		return candidate{p, info.ModTime(), false}, sbPlain
	default:
		r.keep(p, "cannot read .git: "+err.Error())
	}
	return candidate{}, sbSkip
}

func (r *sbRun) holdPlain(dir string, plain []candidate) []candidate {
	if len(plain) == 0 || filepath.Dir(dir) != filepath.Join(r.o.Home, ".sigmashake") {
		return plain
	}
	why := idleWhy(dir, plainIdle, r.now)
	if why == "" {
		return plain
	}
	for _, c := range plain {
		r.keep(c.path, "the run dir is not idle: "+why)
	}
	return nil
}

func (r *sbRun) pickCandidates(plain, clones []candidate) []candidate {
	sort.SliceStable(clones, func(i, j int) bool { return clones[i].mtime.After(clones[j].mtime) })
	cands := plain
	for i, c := range clones {
		if i < newestClones {
			r.keep(c.path, fmt.Sprintf("one of the newest %d clones", newestClones))
			continue
		}
		cands = append(cands, c)
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].mtime.Before(cands[j].mtime) })
	return cands
}

func (r *sbRun) judge(c candidate) {
	p := c.path
	age := plainIdle
	if c.clone {
		age = activeIdle
	}
	if why := r.keepWhy(c, age); why != "" {
		r.keep(p, why)
		return
	}
	if why := r.busy(p, age); why != "" {
		r.keep(p, why+" (seen again before the delete)")
		return
	}
	r.removeDir(c)
}

func (r *sbRun) keepWhy(c candidate, age time.Duration) string {
	p := c.path
	if err := r.g.Check(p); err != nil {
		return err.Error()
	}
	if why := r.busy(p, age); why != "" {
		return why
	}
	repos, linked, err := nestedRepos(p)
	if err != nil {
		return "cannot read the tree: " + err.Error()
	}
	if linked {
		return "holds a linked worktree, the worktree class decides"
	}
	if why := unpushedRepo(repos); why != "" {
		return why
	}
	if !c.clone {
		if why := bareBesideWhy(p, repos); why != "" {
			return why
		}
	}
	if c.clone {
		if ok, why := ClonePushed(p); !ok {
			return "the clone holds work that origin does not have: " + why
		}
	}
	return ""
}

func unpushedRepo(repos []string) string {
	for _, repo := range repos {
		if ok, why := ClonePushed(repo); !ok {
			return "nested repo " + repo + " holds work that origin does not have: " + why
		}
	}
	return ""
}

func (r *sbRun) removeDir(c candidate) {
	p := c.path
	var exempt func(rel string) bool
	if c.clone {
		exempt = guard.ExemptGit
	}
	freed, err := r.g.RemoveTreeExempt(p, exempt)
	if recordGuard(r.res, r.keep, p, "run sandbox", freed, err) && err == nil {
		r.logf("removed %s", p)
	}
}

func (r *sbRun) busy(p string, age time.Duration) string {
	if why := idleWhy(p, age, r.now); why != "" {
		return why
	}
	inUse, err := cwdUnder(p)
	if err != nil {
		return "cannot list the working directories of processes: " + err.Error()
	}
	if inUse {
		return "a live process has its working directory inside"
	}
	return ""
}

func (r *sbRun) keep(p, reason string) {
	r.res.Kept = append(r.res.Kept, core.Item{Class: sandboxClassName, Path: p, Reason: reason})
	if r.o.Debug != nil {
		fmt.Fprintf(r.o.Debug, "kept (%s): %s\n", reason, p)
	}
}

func (r *sbRun) logf(format string, args ...any) {
	if r.o.Log != nil {
		fmt.Fprintf(r.o.Log, format+"\n", args...)
	}
}

func idleWhy(dir string, minAge time.Duration, now time.Time) string {
	changed, err := treeChanged(dir, now, minAge, false)
	switch {
	case err != nil:
		return "cannot read the whole tree: " + err.Error()
	case changed:
		return fmt.Sprintf("an entry changed in the last %s", minAge)
	}
	return ""
}

func nestedRepos(dir string) (repos []string, linked bool, err error) {
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if d.IsDir() && d.Name() == "node_modules" {
			return filepath.SkipDir
		}
		if d.Name() != ".git" {
			return nil
		}
		if parent := filepath.Dir(p); parent != dir {
			repos = append(repos, parent)
			linked = linked || !d.IsDir()
		}
		if d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
	return repos, linked, err
}
