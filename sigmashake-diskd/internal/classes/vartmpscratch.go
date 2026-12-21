package classes

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
	"github.com/sigmashakeinc/diskd/internal/proc"
)

const varTmpScratchName = "var-tmp-scratch"

const ClassVarTmpScratch = varTmpScratchName

const (
	VarTmpScratchAge = 24 * time.Hour
	vsBlindAge       = 7 * idleDay
	vsPrivatePrefix  = "systemd-private-"
)

var (
	vsTakeOpen = proc.TakeOpen
	vsOwned    = ownedByMe
	vsGOOS     = runtime.GOOS
	vsClaims   = boardLiveClaims
)

func NewVarTmpScratch() core.Class { return varTmpScratch{} }

type varTmpScratch struct{}

func (varTmpScratch) Name() string { return varTmpScratchName }

func (varTmpScratch) Run(ctx context.Context, g *guard.Guard, o core.Options, enough func() bool) (core.Result, error) {
	r, err := newSlRun(varTmpScratchName, ctx, g, o, enough)
	if err != nil {
		return core.Result{Class: varTmpScratchName}, err
	}
	if root := slBase(o.VarTmp); root != "" && vsGOOS != "windows" && o.OptedIn(varTmpScratchName) && o.InVolume(root) {
		(&vsRun{slRun: r, root: root, label: varTmpScratchName, nameWhy: vsNameWhy}).run()
	}
	return r.finish()
}

type vsRun struct {
	*slRun
	root    string
	label   string
	nameWhy func(p, name string) string
	age     time.Duration
	claims  []string
	busy    *busyChecker
}

func (r *vsRun) run() {
	entries, err := os.ReadDir(r.root)
	if err != nil {
		r.readErr(r.root, err)
		return
	}
	var cands []os.DirEntry
	for _, e := range entries {
		info, ierr := e.Info()
		if ierr == nil && vsOwned(filepath.Join(r.root, e.Name()), info) {
			cands = append(cands, e)
		}
	}
	if len(cands) == 0 {
		return
	}
	r.busy = newBusyChecker(vsTakeOpen, r.o.DryRun)
	r.loadClaims()
	for _, e := range oldestFirst(r.root, cands) {
		if r.stop() {
			return
		}
		r.judge(filepath.Join(r.root, e.Name()), e.Name())
	}
}

func (r *vsRun) loadClaims() {
	claims, err := vsClaims(r.ctx, r.now)
	r.age = VarTmpScratchAge
	if err != nil {
		r.age = vsBlindAge
		r.logf("%s: the board cannot be read, so an entry needs %s of idle time: %v", r.label, r.age, err)
		return
	}
	r.claims = claims
}

func (r *vsRun) judge(p, name string) {
	if cerr := r.g.Check(p); cerr != nil {
		r.keep(p, cerr.Error())
		return
	}
	if why := r.nameWhy(p, name); why != "" {
		r.keep(p, why)
		return
	}
	if claimNames(r.claims, name) {
		r.keep(p, "a live claim on the board names it")
		return
	}
	scan, serr := scanVarTmpScratch(p, r.now, r.age)
	switch {
	case serr != nil:
		r.keep(p, "cannot read the whole tree: "+serr.Error())
		return
	case scan.recent:
		r.keep(p, fmt.Sprintf("changed in the last %s", r.age))
		return
	case scan.git != "":
		r.keep(p, "a git repo is inside, and the var-tmp-clones class judges it: "+scan.git)
		return
	}
	why, note, stuck := r.busy.why(p)
	if stuck != nil {
		r.fail(p, stuck)
		r.canceled = true
		return
	}
	if why != "" {
		r.keep(p, why)
		return
	}
	r.removeTree(r.label, p, fmt.Sprintf("%s entry idle for %s or more%s", r.label, r.age, note), scan.newest, nil)
}

func vsNameWhy(p, name string) string {
	if strings.HasPrefix(name, vsPrivatePrefix) {
		return "a private dir of a systemd service"
	}
	if fi, err := os.Lstat(p); err != nil {
		return "cannot read it: " + err.Error()
	} else if fi.Mode()&fs.ModeSocket != 0 {
		return "a unix socket"
	}
	return ""
}

type varTmpScratchScan struct {
	recent bool
	newest time.Time
	git    string
}

func scanVarTmpScratch(p string, now time.Time, age time.Duration) (varTmpScratchScan, error) {
	var s varTmpScratchScan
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
		switch {
		case d.Name() == ".git":
			s.git = q
		case d.Name() == "objects" && d.IsDir() && isDir(filepath.Join(filepath.Dir(q), "refs")):
			s.git = filepath.Dir(q)
		default:
			return nil
		}
		return filepath.SkipAll
	})
	return s, err
}

func isDir(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.IsDir()
}
