package classes

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
	"github.com/sigmashakeinc/diskd/internal/proc"
)

const varTmpName = "var-tmp-clones"

const (
	VarTmpAge    = 72 * time.Hour
	VarTmpMinAge = time.Hour
	vtRepoDepth  = 2
)

var (
	vtTakeOpen = proc.TakeOpen
	vtOwned    = ownedByMe
	vtGOOS     = runtime.GOOS
)

func NewVarTmpClones() core.Class { return varTmpClones{} }

type varTmpClones struct{}

func (varTmpClones) Name() string { return varTmpName }

func (varTmpClones) Run(ctx context.Context, g *guard.Guard, o core.Options, enough func() bool) (core.Result, error) {
	r, err := newSlRun(varTmpName, ctx, g, o, enough)
	if err != nil {
		return core.Result{Class: varTmpName}, err
	}
	if root := slBase(o.VarTmp); root != "" && vtGOOS != "windows" && o.InVolume(root) {
		(&vtRun{slRun: r, root: root}).run()
	}
	return r.finish()
}

type vtRun struct {
	*slRun
	root     string
	age      time.Duration
	snap     *proc.Snapshot
	snapErr  error
	snapDone bool
}

func (r *vtRun) run() {
	entries, err := os.ReadDir(r.root)
	if err != nil {
		r.readErr(r.root, err)
		return
	}
	r.age = max(r.o.VarTmpAge, VarTmpMinAge)
	if r.o.VarTmpAge <= 0 {
		r.age = VarTmpAge
	}
	var cands []os.DirEntry
	for _, e := range entries {
		if r.candidate(e) {
			cands = append(cands, e)
		}
	}
	for _, e := range oldestFirst(r.root, cands) {
		if r.stop() {
			return
		}
		r.judge(filepath.Join(r.root, e.Name()))
	}
}

func (r *vtRun) candidate(e os.DirEntry) bool {
	if !e.Type().IsDir() {
		return false
	}
	p := filepath.Join(r.root, e.Name())
	info, err := e.Info()
	if err != nil || !vtOwned(p, info) {
		return false
	}
	return holdsGit(p, vtRepoDepth)
}

func holdsGit(dir string, depth int) bool {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		return true
	}
	if depth <= 1 {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Type().IsDir() && holdsGit(filepath.Join(dir, e.Name()), depth-1) {
			return true
		}
	}
	return false
}

func (r *vtRun) judge(p string) {
	if cerr := r.g.Check(p); cerr != nil {
		r.keep(p, cerr.Error())
		return
	}
	scan, serr := scanVarTmp(p, r.now, r.age)
	if serr != nil {
		r.keep(p, "cannot read the whole tree: "+serr.Error())
		return
	}
	if why := scan.keepWhy(p, r.age); why != "" {
		r.keep(p, why)
		return
	}
	if why := r.inUse(p); why != "" {
		r.keep(p, why)
		return
	}
	if why := reposWhy(scan.repos); why != "" {
		r.keep(p, why)
		return
	}
	exempt, eerr := trackedExempt(p, scan.repos)
	if eerr != nil {
		r.keep(p, "cannot list the tracked files: "+eerr.Error())
		return
	}
	r.removeTree(varTmpName, p, fmt.Sprintf("agent clone idle for %s or more, with nothing unpushed", r.age), scan.newest, exempt)
}

func (r *vtRun) inUse(p string) string {
	if !r.snapDone {
		r.snap, r.snapErr = vtTakeOpen()
		r.snapDone = true
	}
	switch {
	case r.snapErr != nil:
		return "cannot list the processes: " + r.snapErr.Error()
	case r.snap.Under(p):
		return "a process works inside it or has a file open inside it"
	}
	return ""
}

func (s varTmpScan) keepWhy(p string, age time.Duration) string {
	switch {
	case s.gitfile != "":
		return "a linked worktree or submodule (a .git file) is inside: " + s.gitfile
	case s.badgit != "":
		return "a .git entry that is not a plain dir or file (a symlink?) is inside: " + s.badgit
	case s.recent:
		return fmt.Sprintf("changed in the last %s", age)
	case len(s.repos) == 0:
		return "no repo to check: the .git entry that made it a candidate is not a repo that diskd can judge"
	}
	out, err := outsideRepo(p, s.repos)
	switch {
	case err != nil:
		return "cannot list the dirs around the repos: " + err.Error()
	case out != "":
		return "an entry is outside a repo work tree, so git does not know it: " + out
	}
	return ""
}

func reposWhy(repos []string) string {
	for _, repo := range repos {
		if pushed, why := ClonePushed(repo); !pushed {
			return "the clone " + repo + " must stay: " + why
		}
	}
	return ""
}

func outsideRepo(top string, repos []string) (string, error) {
	isRepo := map[string]bool{}
	way := map[string]bool{top: true}
	for _, repo := range repos {
		isRepo[repo] = true
		for d := repo; !way[d]; d = filepath.Dir(d) {
			way[d] = true
		}
	}
	for d := range way {
		if isRepo[d] {
			continue
		}
		entries, err := os.ReadDir(d)
		if err != nil {
			return "", err
		}
		for _, e := range entries {
			if q := filepath.Join(d, e.Name()); !way[q] {
				return q, nil
			}
		}
	}
	return "", nil
}

type varTmpScan struct {
	recent  bool
	newest  time.Time
	gitfile string
	badgit  string
	repos   []string
}

func scanVarTmp(p string, now time.Time, age time.Duration) (varTmpScan, error) {
	var s varTmpScan
	err := filepath.WalkDir(p, func(q string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if recent(info, now, age, false) {
			s.recent = true
			return filepath.SkipAll
		}
		if info.ModTime().After(s.newest) {
			s.newest = info.ModTime()
		}
		if d.Name() != ".git" || underNodeModules(p, q) {
			return nil
		}
		switch {
		case info.Mode().IsRegular():
			s.gitfile = q
			return filepath.SkipAll
		case info.IsDir():
			s.repos = append(s.repos, filepath.Dir(q))
		default:
			s.badgit = q
			return filepath.SkipAll
		}
		return nil
	})
	return s, err
}
