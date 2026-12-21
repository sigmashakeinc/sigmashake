package classes

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
)

const runScratchName = "run-scratch"

func RunScope() []core.Class {
	return []core.Class{NewWorktrees(), NewRunScratch()}
}

func NewRunScratch() core.Class { return runScratch{} }

type runScratch struct{}

func (runScratch) Name() string { return runScratchName }

func (runScratch) Run(ctx context.Context, g *guard.Guard, o core.Options, enough func() bool) (core.Result, error) {
	r, err := newSlRun(runScratchName, ctx, g, o, enough)
	if err != nil {
		return core.Result{Class: runScratchName}, err
	}
	if o.RunID == "" {
		return r.finish()
	}
	if err := ValidRunID(o.RunID); err != nil {
		return r.res, err
	}
	if root := slBase(o.RunScratch); root != "" && o.InVolume(root) {
		(&srRun{slRun: r, root: root, home: slBase(o.Home)}).runDir(filepath.Join(root, o.RunID))
	}
	return r.finish()
}

func (r *srRun) runDir(p string) {
	if _, err := os.Lstat(p); err != nil {
		r.readErr(p, err)
		return
	}
	real, rerr := filepath.EvalSymlinks(r.root)
	if rerr != nil {
		r.fail(r.root, rerr)
		return
	}
	r.realRoot = filepath.Clean(real)
	claims, berr := wtRunClaims(r.ctx, r.now, r.o.RunID)
	r.claims, r.age = claims, 0
	if berr != nil {
		r.age, r.blind = srBlindAge, "cannot read the board: "+berr.Error()
		r.logf("run-scratch: %s. A dir that changed in the last %d days stays", r.blind, int(srBlindAge/idleDay))
	}
	if cerr := r.g.Check(p); cerr != nil {
		r.keep(p, cerr.Error())
		return
	}
	if why := r.escapes(p); why != "" {
		r.keep(p, why)
		return
	}
	if claimNames(r.claims, r.o.RunID) {
		r.keep(p, "a live claim on the board names it")
		return
	}
	scan, serr := scanScratchEntry(p, r.now, r.age)
	if why, kept := r.keepAfterScan(scan, serr, r.age); kept {
		r.keep(p, why)
		return
	}
	if why := r.runDirLive(p); why != "" {
		r.keep(p, why)
		return
	}
	if why, kept := clonesKept(p, scan.repos); kept {
		r.keep(p, why)
		return
	}
	exempt, eerr := trackedExempt(p, scan.repos)
	if eerr != nil {
		r.keep(p, "cannot list the tracked files: "+eerr.Error())
		return
	}
	r.removeTree(runScratchName, p, "scratch dir of the run "+r.o.RunID, scan.newest, exempt)
}

func (r *srRun) runDirLive(p string) string {
	if why := sessionCwdWhy(r.o.Home, p); why != "" {
		return why
	}
	b := newBusyChecker(srTakeOpen, r.o.DryRun)
	why, _, stuck := b.why(p)
	if stuck != nil {
		r.fail(p, stuck)
		return "the in-use check could not restore the dir: " + stuck.Error()
	}
	return why
}

func sessionCwdWhy(home, p string) string {
	cwds, err := wtSessionCwds(home)
	if err != nil {
		return "the SS Terminal sessions cannot be listed: " + err.Error()
	}
	for _, c := range cwds {
		if cwdInside(p, c) {
			return "an SS Terminal session has its cwd inside"
		}
	}
	return ""
}

func cwdInside(p, cwd string) bool { return core.Under(p, cwd) }

const seatsDirName = "seats"

func (r *srRun) judgeSeats(p string) {
	if cerr := r.g.Check(p); cerr != nil {
		r.keep(p, cerr.Error())
		return
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		r.readErr(p, err)
		return
	}
	for _, e := range oldestFirst(p, entries) {
		if r.stop() {
			return
		}
		if !e.IsDir() {
			continue
		}
		seat := filepath.Join(p, e.Name())
		if why, kept := r.keepBeforeScan(seat, e.Name()); kept {
			r.keep(seat, why)
			continue
		}
		if why := sessionCwdWhy(r.home, seat); why != "" {
			r.keep(seat, why)
			continue
		}
		r.judgeWhole(seat)
	}
}

func isSeatsDir(p, name string) bool {
	if !strings.EqualFold(name, seatsDirName) {
		return false
	}
	fi, err := os.Lstat(p)
	return err == nil && fi.IsDir()
}
