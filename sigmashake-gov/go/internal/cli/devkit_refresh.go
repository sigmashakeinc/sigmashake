package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/devkit"
	"github.com/sigmashakeinc/ssg-go/internal/server"
)

type devkitRefreshOutcome string

const (
	devkitRefreshCurrent      devkitRefreshOutcome = "current"
	devkitRefreshSkipped      devkitRefreshOutcome = "skipped"
	devkitRefreshNotInstalled devkitRefreshOutcome = "not_installed"
	devkitRefreshRefreshed    devkitRefreshOutcome = "refreshed"
	devkitRefreshDeferred     devkitRefreshOutcome = "deferred"
	devkitRefreshFailed       devkitRefreshOutcome = "failed"
)

const (
	devkitRefreshStampName = "refreshed-version"
	devkitRefreshAttempts  = 6
	devkitRefreshRetryWait = 10 * time.Minute
	devkitRefreshScionID   = "scion"
)

var devkitRefreshAllow = []string{"traffic", "thinktrace", "worktrees", "prompt", devkitRefreshScionID}

var devkitRefreshDevBuild = func() bool { return devkitSSGVersion() == "dev" }

type devkitRefreshDeps struct {
	InstallAllowed func() bool
	Plan           func(context.Context, devkit.Options) ([]devkit.Step, error)
	Apply          func(context.Context, devkit.Options, []devkit.Step) ([]devkit.Result, error)
	ScionIdle      func(context.Context) (bool, string)
	Wait           func(context.Context, time.Duration) bool
}

func devkitRefreshWait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func devkitRefreshRealDeps() devkitRefreshDeps {
	return devkitRefreshDeps{
		InstallAllowed: devkitInstallAllowed,
		Plan:           devkit.Plan,
		Apply:          devkit.Apply,
		ScionIdle:      server.ScionLandIdle,
		Wait:           devkitRefreshWait,
	}
}

func devkitRefreshStart(version string, stop <-chan struct{}) {
	deps := devkitRefreshRealDeps()
	if !deps.InstallAllowed() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	go func() {
		defer cancel()
		devkitRefreshOnServe(ctx, version, os.Stderr, deps)
	}()
}

func devkitRefreshOnServe(ctx context.Context, version string, errw io.Writer, d devkitRefreshDeps) (out devkitRefreshOutcome) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(errw, "devkit refresh: %v\n", r)
			out = devkitRefreshFailed
		}
	}()
	for attempt := 1; ; attempt++ {
		out := devkitRefreshOnce(ctx, version, errw, d)
		if out != devkitRefreshDeferred || attempt >= devkitRefreshAttempts {
			return out
		}
		if d.Wait == nil || !d.Wait(ctx, devkitRefreshRetryWait) {
			return out
		}
	}
}

func devkitRefreshGOOSOK(goos string) bool {
	if goos == "" {
		goos = runtime.GOOS
	}
	return goos == "linux" || goos == "darwin"
}

func devkitRefreshSkipReason(version string, d devkitRefreshDeps) bool {
	switch {
	case d.InstallAllowed == nil || !d.InstallAllowed():
		return true
	case devkitInitSkipReason(nil) != "":
		return true
	case devkitStoreLaneRefused():
		return true
	case version == "" || version == "dev" || devkitRefreshDevBuild():
		return true
	}
	return false
}

func devkitRefreshGuard(d devkitRefreshDeps) func(context.Context, string) bool {
	return func(ctx context.Context, id string) bool {
		if id != devkitRefreshScionID {
			return true
		}
		if d.ScionIdle == nil || ctx.Err() != nil {
			return false
		}
		idle, _ := d.ScionIdle(ctx)
		return idle
	}
}

func devkitRefreshStampPath(opts devkit.Options) string {
	return filepath.Join(opts.Root, devkitRefreshStampName)
}

func devkitRefreshGate(version string, opts devkit.Options) (devkitRefreshOutcome, bool) {
	if !devkitRefreshGOOSOK(opts.GOOS) {
		return devkitRefreshSkipped, true
	}
	if b, err := os.ReadFile(devkitRefreshStampPath(opts)); err == nil && strings.TrimSpace(string(b)) == version {
		return devkitRefreshCurrent, true
	}
	if _, err := os.Stat(filepath.Join(opts.Root, "state.json")); err != nil {
		return devkitRefreshNotInstalled, true
	}
	return "", false
}

func devkitRefreshKeep(steps []devkit.Step) []devkit.Step {
	var keep []devkit.Step
	for _, s := range steps {
		if !devkitRefreshAllowed(s.ID) || !s.Detected.Managed() {
			continue
		}
		s.Action = devkit.ActionInstall
		keep = append(keep, s)
	}
	return keep
}

func devkitRefreshOnce(ctx context.Context, version string, errw io.Writer, d devkitRefreshDeps) devkitRefreshOutcome {
	if devkitRefreshSkipReason(version, d) || ctx.Err() != nil {
		return devkitRefreshSkipped
	}
	opts := devkitBaseOptions(io.Discard)
	if out, stop := devkitRefreshGate(version, opts); stop {
		return out
	}
	opts.InstallAllowed = true
	opts.Only = append([]string(nil), devkitRefreshAllow...)
	opts.Guard = devkitRefreshGuard(d)
	steps, err := d.Plan(ctx, opts)
	if err != nil {
		fmt.Fprintf(errw, "devkit refresh: plan: %v\n", err)
		return devkitRefreshFailed
	}
	keep := devkitRefreshKeep(steps)
	if len(keep) == 0 {
		return devkitRefreshNotInstalled
	}
	if ctx.Err() != nil {
		return devkitRefreshSkipped
	}
	rs, err := d.Apply(ctx, opts, keep)
	if err != nil {
		fmt.Fprintf(errw, "devkit refresh: apply: %v\n", err)
		return devkitRefreshFailed
	}
	return devkitRefreshSettle(errw, devkitRefreshStampPath(opts), version, rs)
}

func devkitRefreshAllowed(id string) bool {
	for _, a := range devkitRefreshAllow {
		if a == id {
			return true
		}
	}
	return false
}

func devkitRefreshTally(errw io.Writer, rs []devkit.Result) (deferred, failed bool, skipped int) {
	for _, r := range rs {
		switch r.Status {
		case devkit.StatusOK, devkit.StatusInstalled:
		case devkit.StatusSkipped:
			skipped++
		case devkit.StatusDeferred:
			deferred = true
		default:
			failed = true
			fmt.Fprintf(errw, "devkit refresh: %s: %s\n", r.ID, r.Status)
		}
	}
	return deferred, failed, skipped
}

func devkitRefreshStamp(errw io.Writer, stamp, version string) devkitRefreshOutcome {
	if err := allowrule.WriteFileAtomic(stamp, []byte(version+"\n"), 0o600); err != nil {
		fmt.Fprintf(errw, "devkit refresh: stamp: %v\n", err)
		return devkitRefreshFailed
	}
	return devkitRefreshRefreshed
}

func devkitRefreshSettle(errw io.Writer, stamp, version string, rs []devkit.Result) devkitRefreshOutcome {
	if len(rs) == 0 {
		fmt.Fprintln(errw, "devkit refresh: the run returned no result")
		return devkitRefreshFailed
	}
	if devkitBusy(rs) {
		return devkitRefreshDeferred
	}
	deferred, failed, skipped := devkitRefreshTally(errw, rs)
	switch {
	case deferred:
		return devkitRefreshDeferred
	case failed:
		return devkitRefreshFailed
	case skipped == len(rs):
		return devkitRefreshNotInstalled
	}
	return devkitRefreshStamp(errw, stamp, version)
}
