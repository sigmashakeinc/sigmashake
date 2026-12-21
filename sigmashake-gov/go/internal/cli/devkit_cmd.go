package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/devkit"
	"github.com/spf13/cobra"
)

const devkitPendingName = "pending"

var devkitInstallAllowed = func() bool { return !devkitStoreLaneRefused() }

var devkitGOOS = runtime.GOOS

const devkitStoreRefusalText = "devkit: not available in the App Store build. App Store builds must not download and run executables"

func devkitStoreLaneRefused() bool {
	return config.IsMAS() && (devkitGOOS == "darwin" || devkitGOOS == "")
}

func devkitStoreRefusal() error {
	if devkitStoreLaneRefused() {
		return errors.New(devkitStoreRefusalText)
	}
	return nil
}

var devkitExecutable = os.Executable

var devkitTune func(*devkit.Options)

type devkitReleaseVerifier struct{}

func (devkitReleaseVerifier) VerifyRelease(_ context.Context, a devkit.ReleaseAsset) error {
	if _, err := updateVerifySignature(a.Checksums, a.Version, updatePlatform()+"-"+updateArch()); err != nil {
		return fmt.Errorf("signature check failed: %w", err)
	}
	b, err := os.ReadFile(a.Path)
	if err != nil {
		return err
	}
	return updateVerifyCDNChecksum(b, a.Checksums, a.Name)
}

func devkitSSGVersion() string {
	if Version == "" || updateIsDevBuild() {
		return "dev"
	}
	return Version
}

func devkitBaseOptions(progress io.Writer) devkit.Options {
	return devkitOptions(progress, devkitWritable)
}

func devkitPlanOptions(progress io.Writer) devkit.Options {
	return devkitOptions(progress, devkitLooksWritable)
}

func devkitDetail(version, path string) string {
	return strings.TrimSpace(version + " " + path)
}

func devkitOptions(progress io.Writer, writable func(string) bool) devkit.Options {
	o := devkit.Options{
		Root:            config.Path("devkit"),
		Progress:        progress,
		ReleaseVerifier: devkitReleaseVerifier{},
		SSGVersion:      devkitSSGVersion(),
		ServicesDir:     config.Path("services"),
		Services:        true,
	}
	o.BinDir = devkitBinDir(o.Root, writable)
	if devkitTune != nil {
		devkitTune(&o)
	}
	return o
}

func devkitBinDir(root string, writable func(string) bool) string {
	fallback := filepath.Join(root, "bin")
	exe, err := devkitExecutable()
	if err != nil {
		return fallback
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	dir := filepath.Dir(exe)
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		dir = r
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fallback
	}
	if r, err := filepath.EvalSymlinks(home); err == nil {
		home = r
	}
	if !devkitUnder(home, dir) || devkitInNodeModules(dir) || !writable(dir) {
		return fallback
	}
	return dir
}

func devkitInNodeModules(dir string) bool {
	parts := strings.FieldsFunc(dir, func(r rune) bool { return r == '/' || r == '\\' })
	return slices.ContainsFunc(parts, func(p string) bool { return strings.EqualFold(p, "node_modules") })
}

func devkitUnder(base, dir string) bool {
	rel, err := filepath.Rel(base, dir)
	if err != nil || rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func devkitWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".ssg-devkit-w-*")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return true
}

func devkitLooksWritable(dir string) bool {
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir() && fi.Mode().Perm()&0o200 != 0
}

func devkitOnPath(dir string) bool {
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		if p == dir || (runtime.GOOS == "windows" && strings.EqualFold(p, dir)) {
			return true
		}
	}
	return false
}

func devkitPathHint(binDir string, rs []devkit.Result) string {
	if devkitOnPath(binDir) {
		return ""
	}
	for _, r := range rs {
		if r.Source == "devkit" || r.Status == devkit.StatusInstalled {
			return "next: add " + binDir + " to PATH to run the installed tools"
		}
	}
	return ""
}

type devkitReport struct {
	BinDir   string          `json:"bin_dir"`
	OnPath   bool            `json:"on_path"`
	DryRun   bool            `json:"dry_run,omitempty"`
	NextStep string          `json:"next_step,omitempty"`
	Results  []devkit.Result `json:"results,omitempty"`
	Steps    []devkit.Step   `json:"steps,omitempty"`
}

func devkitPrintResults(w io.Writer, rs []devkit.Result) {
	for _, r := range rs {
		detail := r.Version
		if r.Path != "" {
			detail = strings.TrimSpace(detail + " " + r.Path)
		}
		if r.Note != "" {
			detail = strings.TrimSpace(detail + " " + r.Note)
		}
		if r.Error != "" {
			detail = strings.TrimSpace(detail + " " + r.Error)
		}
		fmt.Fprintf(w, "%-16s %-12s %s\n", r.ID, r.Status, detail)
		if r.NextStep != "" {
			fmt.Fprintf(w, "  next: %s\n", r.NextStep)
		}
		if r.Unit != "" {
			fmt.Fprintf(w, "  unit: %s  stop: %s\n", r.Unit, r.Stop)
		}
	}
}

func devkitPrintSteps(w io.Writer, steps []devkit.Step) {
	for _, s := range steps {
		detail := ""
		if s.Detected.Found {
			detail = devkitDetail(s.Detected.Version, s.Detected.Path)
		}
		fmt.Fprintf(w, "%-16s %-12s %s\n", s.ID, s.Action, detail)
	}
}

func devkitEmit(w io.Writer, rep devkitReport, jsonOut bool) error {
	if jsonOut {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	if rep.DryRun {
		fmt.Fprintln(w, "devkit: dry run, no change made")
		devkitPrintSteps(w, rep.Steps)
	}
	devkitPrintResults(w, rep.Results)
	if rep.NextStep != "" {
		fmt.Fprintln(w, rep.NextStep)
	}
	return nil
}

func devkitCtx(cmd *cobra.Command) context.Context {
	if ctx := cmd.Context(); ctx != nil {
		return ctx
	}
	return context.Background()
}

func newDevkitCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "devkit",
		Short: "Install the developer tools for AI agents",
		Long: "The devkit finds the tools that AI agents need and installs the missing ones.\n" +
			"It never replaces a tool that is already on this machine.\n" +
			"Run `ssg devkit status` to see the state.\n" +
			"To install, you need the network.",
	}
	cmd.AddCommand(newDevkitStatusCmd(), newDevkitInstallCmd())
	return cmd
}

func newDevkitStatusCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show which devkit tools are installed (no network)",
		Long: "Show which devkit tools are installed. It uses no network.\n" +
			"It needs no license.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDevkitStatus(devkitCtx(cmd), cmd.OutOrStdout(), jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func runDevkitStatus(ctx context.Context, w io.Writer, jsonOut bool) error {
	if err := devkitStoreRefusal(); err != nil {
		return err
	}
	opts := devkitPlanOptions(io.Discard)
	rs, err := devkit.Status(ctx, opts)
	if err != nil {
		return err
	}
	return devkitEmit(w, devkitReport{
		BinDir:   opts.BinDir,
		OnPath:   devkitOnPath(opts.BinDir),
		NextStep: devkitPathHint(opts.BinDir, rs),
		Results:  rs,
	}, jsonOut)
}

func newDevkitInstallCmd() *cobra.Command {
	var (
		only    []string
		dryRun  bool
		jsonOut bool
		yes     bool
	)
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install the missing devkit tools (needs the network)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDevkitInstall(devkitCtx(cmd), cmd.OutOrStdout(), cmd.ErrOrStderr(), only, dryRun, jsonOut, yes)
		},
	}
	f := cmd.Flags()
	f.StringSliceVar(&only, "only", nil, "install only these tool ids (comma separated)")
	f.BoolVar(&dryRun, "dry-run", false, "show the plan and change nothing")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output (implies --yes)")
	f.BoolVar(&yes, "yes", false, "do not ask for confirmation")
	return cmd
}

func runDevkitInstall(ctx context.Context, w, progress io.Writer, only []string, dryRun, jsonOut, yes bool) error {
	if err := devkitStoreRefusal(); err != nil {
		return err
	}
	var opts devkit.Options
	if dryRun {
		opts = devkitPlanOptions(progress)
	} else {
		opts = devkitBaseOptions(progress)
	}
	opts.Only = only
	opts.DryRun = dryRun
	opts.InstallAllowed = devkitInstallAllowed()
	steps, err := devkit.Plan(ctx, opts)
	if err != nil {
		return err
	}
	rep := devkitReport{BinDir: opts.BinDir, OnPath: devkitOnPath(opts.BinDir), DryRun: dryRun}
	if dryRun {
		rep.Steps = steps
		return devkitEmit(w, rep, jsonOut)
	}
	if err := devkitConfirm(opts, steps, yes, jsonOut); err != nil {
		return err
	}
	return devkitApplyAndReport(ctx, w, progress, opts, steps, rep, jsonOut)
}

func devkitConfirm(opts devkit.Options, steps []devkit.Step, yes, jsonOut bool) error {
	if !opts.InstallAllowed || yes || jsonOut || !devkitHasInstall(steps) {
		return nil
	}
	if !bundleConfirmTTY("Install the devkit tools into " + opts.BinDir + "?") {
		return errors.New("devkit: not confirmed (use --yes to skip the question)")
	}
	return nil
}

func devkitApplyAndReport(ctx context.Context, w, progress io.Writer, opts devkit.Options, steps []devkit.Step, rep devkitReport, jsonOut bool) error {
	rs, applyErr := devkit.Apply(ctx, opts, steps)
	if devkitBusy(rs) {
		return devkitBusyError(opts)
	}
	rep.Results = rs
	rep.NextStep = devkitPathHint(opts.BinDir, rs)
	if err := devkitEmit(w, rep, jsonOut); err != nil {
		return err
	}
	devkitWireHosts(progress, opts, rs)
	if applyErr != nil {
		return applyErr
	}
	return devkitFinish(opts, rs)
}

func devkitHasInstall(steps []devkit.Step) bool {
	return slices.ContainsFunc(steps, func(s devkit.Step) bool { return s.Action == devkit.ActionInstall })
}

var errDevkitBusy = errors.New(devkit.NextStepBusy)

func devkitBusyError(opts devkit.Options) error {
	return fmt.Errorf("%w\nlock file: %s", errDevkitBusy, devkit.LockPath(opts.Root))
}

func devkitBusy(rs []devkit.Result) bool {
	return slices.ContainsFunc(rs, func(r devkit.Result) bool { return r.NextStep == devkit.NextStepBusy })
}

func devkitFinish(opts devkit.Options, rs []devkit.Result) error {
	if len(rs) == 0 {
		return errors.New("devkit: the run returned no result")
	}
	if devkitBusy(rs) {
		return devkitBusyError(opts)
	}
	bad := 0
	for _, r := range rs {
		switch r.Status {
		case devkit.StatusRefused:
			return errors.New("devkit: the tools are refused on this build")
		case devkit.StatusFailed:
			bad++
		}
	}
	if bad > 0 {
		return fmt.Errorf("devkit: %d tool(s) failed", bad)
	}
	return devkitClearPending(opts)
}

func devkitClearPending(opts devkit.Options) error {
	if len(opts.Only) > 0 {
		return nil
	}
	if err := os.Remove(filepath.Join(opts.Root, devkitPendingName)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
