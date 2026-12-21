package run

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sigmashakeinc/diskd/internal/classes"
	"github.com/sigmashakeinc/diskd/internal/guard"
)

const ModeRunScope = "run-scope"

var ErrRunID = errors.New("the work id cannot be used")

func RunScope(ctx context.Context, cfg Config) (Report, error) {
	if err := classes.ValidRunID(cfg.RunID); err != nil {
		return Report{}, fmt.Errorf("%w: %v", ErrRunID, err)
	}
	c, err := cfg.normalize()
	if err != nil {
		return Report{}, err
	}
	c.Force = true
	rep := Report{Mode: ModeRunScope, DryRun: c.DryRun, Force: true, StartedAt: c.Now}
	var dropped []string
	c.TempDirs, dropped = safeTempDirs(c)
	rep.Errors = append(rep.Errors, dropped...)
	deny, err := c.denylist()
	if err != nil {
		return rep, fmt.Errorf("%w: %v", ErrDenylist, err)
	}
	deny = deny.WithTempScope(tempScopeDirs(c))
	if !c.DryRun {
		release, lerr := lockRunScope(c.StateDir)
		if lerr != nil {
			return rep, lerr
		}
		defer release()
	}
	w := &worker{c: c, deny: deny, rep: &rep}
	g := guard.New(deny, runScopeRoots(c), c.DryRun, c.Log)
	never := func() bool { return false }
	list := c.runScope
	if list == nil {
		list = classes.RunScope()
	}
	var runErr error
	for _, cl := range list {
		if err := w.runClass(ctx, cl, g, never, false, ""); err != nil {
			runErr = err
			break
		}
	}
	w.finishKept(ctx)
	sumFreed(&rep)
	if runErr == nil {
		runErr = runScopeFailures(rep)
	}
	return rep, runErr
}

func runScopeFailures(rep Report) error {
	n := 0
	for _, cr := range rep.Classes {
		n += len(cr.Errors)
	}
	if n == 0 {
		return nil
	}
	return fmt.Errorf("run scope: %d item(s) failed. See the error lines", n)
}

func runScopeRoots(c Config) []string {
	roots := []string{
		filepath.Join(c.Home, ".sigmashake"),
		c.RunScratch,
	}
	if c.Mono != "" {
		roots = append(roots, subDirs(filepath.Dir(c.Mono), "sigmashake-mono.")...)
		if base := filepath.Base(c.Mono); base != "sigmashake-mono" {
			roots = append(roots, subDirs(filepath.Dir(c.Mono), base+".")...)
		}
	}
	for _, repo := range c.Repos {
		roots = append(roots, subDirs(filepath.Dir(repo), filepath.Base(repo)+".")...)
	}
	roots = append(roots, subDirs(filepath.Join(c.Home, ".cache"), "mono-run-")...)
	out := roots[:0]
	for _, p := range roots {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func lockRunScope(stateDir string) (func(), error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("create the state dir: %w", err)
	}
	return acquire(filepath.Join(stateDir, "run-scope.lock"))
}
