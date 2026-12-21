package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mattn/go-isatty"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/devkit"
)

const devkitInitPendingMsg = "devkit: not installed. This build cannot install the devkit (run ssg devkit install on the standalone build)"

const devkitNextStep = " (run: ssg devkit install)"

var devkitStdinTerminal = func() bool {
	fd := os.Stdin.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}

type initPlanDevkitRow struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Action string `json:"action"`
	Detail string `json:"detail,omitempty"`
}

type initPlanDevkit struct {
	Skipped        string              `json:"skipped,omitempty"`
	InstallAllowed bool                `json:"install_allowed"`
	Tools          []initPlanDevkitRow `json:"tools"`
}

func devkitEnvOff() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("SSG_DEVKIT")), "off")
}

func devkitInitSkipReason(f *initFlags) string {
	switch {
	case f != nil && f.noDevkit:
		return "--no-devkit"
	case devkitEnvOff():
		return "SSG_DEVKIT=off"
	case os.Getenv("CI") != "":
		return "CI"
	}
	return ""
}

func devkitInitShowsPlan(f *initFlags) bool {
	return f != nil && (f.jsonOut || f.dryRun || !f.yes)
}

func devkitInitPlan(f *initFlags) initPlanDevkit {
	plan := initPlanDevkit{Tools: []initPlanDevkitRow{}}
	if !devkitInitShowsPlan(f) {
		return plan
	}
	if reason := devkitInitSkipReason(f); reason != "" {
		plan.Skipped = reason
		return plan
	}
	if devkitStoreLaneRefused() {
		plan.Skipped = "App Store builds must not download and run executables"
		return plan
	}
	plan.InstallAllowed = devkitInstallAllowed()
	opts := devkitPlanOptions(io.Discard)
	opts.InstallAllowed = plan.InstallAllowed
	opts.DryRun = true
	steps, err := devkit.Plan(context.Background(), opts)
	if err != nil {
		plan.Skipped = "plan failed: " + err.Error()
		return plan
	}
	for _, s := range steps {
		detail := ""
		if s.Detected.Found {
			detail = devkitDetail(s.Detected.Version, s.Detected.Path)
		}
		plan.Tools = append(plan.Tools, initPlanDevkitRow{
			ID: s.ID, Name: s.Name, Action: string(s.Action), Detail: detail,
		})
	}
	return plan
}

func devkitInitRenderPlan(p initPlanDevkit) string {
	var b strings.Builder
	b.WriteString("\n5) Devkit tools (the developer tools for AI agents)\n")
	if p.Skipped != "" {
		b.WriteString("   skipped (" + p.Skipped + ")\n")
		return b.String()
	}
	if !p.InstallAllowed {
		b.WriteString("   refused: this build cannot install the devkit\n")
	}
	for _, r := range p.Tools {
		b.WriteString(fmt.Sprintf("   %-16s %-8s %s\n", r.ID, r.Action, r.Detail))
	}
	b.WriteString("   revert: ssg uninstall (removes the devkit entries from the AI host configs and the devkit folder)\n")
	return b.String()
}

func devkitWritePending() error {
	root := devkitPlanOptions(io.Discard).Root
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	marker := filepath.Join(root, devkitPendingName)
	if _, err := os.Stat(marker); err == nil {
		return nil
	}
	body := time.Now().UTC().Format(time.RFC3339) + "\n"
	return allowrule.WriteFileAtomic(marker, []byte(body), 0o600)
}

func devkitInitAfter(f *initFlags, scaffoldErr error) error {
	if scaffoldErr == nil {
		devkitInitStep(f, os.Stderr)
	}
	return scaffoldErr
}

func devkitInitStep(f *initFlags, errw io.Writer) {
	if reason := devkitInitSkipReason(f); reason != "" {
		fmt.Fprintf(errw, "devkit: skipped (%s)\n", reason)
		devkitDropPendingOnOptOut(f, errw)
		return
	}
	if err := devkitStoreRefusal(); err != nil {
		fmt.Fprintln(errw, err)
		return
	}
	if !devkitInstallAllowed() {
		if err := devkitWritePending(); err != nil {
			devkitInitFail(errw, fmt.Errorf("could not save the pending marker: %w", err))
			return
		}
		fmt.Fprintln(errw, devkitInitPendingMsg)
		return
	}
	if devkitInitNonInteractive(f) {
		devkitInitBackground(errw)
		return
	}
	devkitInitInline(errw)
}

func devkitInitNonInteractive(f *initFlags) bool {
	return (f != nil && f.yes) || !devkitStdinTerminal()
}

func devkitNamesNextStep(msg string) bool {
	return strings.Contains(msg, "(run ") || strings.Contains(msg, "Next: ")
}

func devkitInitFail(errw io.Writer, err error) {
	msg := strings.TrimPrefix(err.Error(), "devkit: ")
	if !devkitNamesNextStep(msg) {
		msg += devkitNextStep
	}
	fmt.Fprintf(errw, "devkit: %s\n", msg)
}

func devkitDropPendingOnOptOut(f *initFlags, errw io.Writer) {
	if (f == nil || !f.noDevkit) && !devkitEnvOff() {
		return
	}
	err := os.Remove(devkitPendingPath())
	switch {
	case err == nil:
		fmt.Fprintln(errw, "devkit: removed the pending install marker")
	case !os.IsNotExist(err):
		fmt.Fprintf(errw, "devkit: could not remove the pending install marker %s: %v\n", devkitPendingPath(), err)
	}
}

func devkitInitBackground(errw io.Writer) {
	if err := devkitWritePending(); err != nil {
		devkitInitFail(errw, fmt.Errorf("could not save the pending marker: %w", err))
		return
	}
	if logPath, ok := devkitStartInstall(errw); ok {
		fmt.Fprintf(errw, "devkit: running `ssg devkit install --yes` in the background (log: %s). To skip it, run ssg init --no-devkit or set SSG_DEVKIT=off\n", logPath)
	}
}

func devkitInitInline(errw io.Writer) {
	ctx := context.Background()
	opts := devkitBaseOptions(errw)
	opts.InstallAllowed = true
	steps, err := devkit.Plan(ctx, opts)
	if err != nil {
		devkitInitFail(errw, err)
		return
	}
	rs, err := devkit.Apply(ctx, opts, steps)
	if err != nil {
		devkitInitFail(errw, err)
		return
	}
	if devkitBusy(rs) {
		fmt.Fprintf(errw, "%v\n", devkitBusyError(opts))
		return
	}
	devkitInitSummary(errw, opts, rs)
	devkitWireHosts(errw, opts, rs)
	if err := devkitFinish(opts, rs); err != nil {
		devkitInitFail(errw, err)
	}
}

func devkitInitSummary(w io.Writer, opts devkit.Options, rs []devkit.Result) {
	counts := map[devkit.ResultStatus]int{}
	for _, r := range rs {
		counts[r.Status]++
	}
	var parts []string
	for _, st := range []devkit.ResultStatus{
		devkit.StatusInstalled, devkit.StatusOK, devkit.StatusAdopted, devkit.StatusExternal, devkit.StatusGuided,
		devkit.StatusUnavailable, devkit.StatusFailed, devkit.StatusRefused, devkit.StatusDeferred, devkit.StatusSkipped,
	} {
		if n := counts[st]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, st))
		}
	}
	fmt.Fprintf(w, "devkit: %s\n", strings.Join(parts, ", "))
	for _, r := range rs {
		if r.NextStep != "" {
			fmt.Fprintf(w, "  next: %s: %s\n", r.ID, r.NextStep)
		}
	}
	if hint := devkitPathHint(opts.BinDir, rs); hint != "" {
		fmt.Fprintf(w, "  %s\n", hint)
	}
}
