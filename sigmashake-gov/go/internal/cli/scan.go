package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sigmashakeinc/ssg-go/internal/scanstore"
	"github.com/sigmashakeinc/ssg-go/internal/transcriptscan"
)

const (
	scanExitFindings = 1
	scanExitFailure  = 2
)

type scanExitError struct {
	code int
	msg  string
}

func (e *scanExitError) Error() string { return e.msg }

func (e *scanExitError) SSGExitCode() int { return e.code }

func scanFailure(format string, a ...any) error {
	return &scanExitError{code: scanExitFailure, msg: fmt.Sprintf(format, a...)}
}

func newScanCmd() *cobra.Command {
	var (
		jsonOut  bool
		scanPath string
		redact   scanRedactArgs
	)
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Scan local AI agent transcripts for secrets (read-only unless --redact, local)",
		Long: "ssg scan: find likely secrets in the transcripts of AI coding agents.\n\n" +
			"It reads Claude Code (~/.claude/projects, or CLAUDE_CONFIG_DIR) and Codex\n" +
			"(~/.codex/sessions, or CODEX_HOME). It shows each secret masked. It shows\n" +
			"where the secret sits, and whether it went to the model provider.\n" +
			"It is read-only unless you give --redact. It uses no network and no telemetry.\n\n" +
			"With --redact, it replaces each secret in the transcript files with a mask of\n" +
			"the same length, in place. It makes no backup copy. It skips a file that\n" +
			"changed in the last 2 minutes. A secret that went to the model provider is\n" +
			"still exposed: rotate it. Use --dry-run to see the plan, and --yes to skip\n" +
			"the prompt.\n\n" +
			"Exit codes:\n" +
			"  0  no likely secret found\n" +
			"  1  at least one likely secret found\n" +
			"  2  usage error or read error",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return scanFailure("scan takes no argument, got %q", args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			if redact.dryRun && !redact.redact {
				return scanFailure("--dry-run needs --redact")
			}
			if redact.redact {
				redact.path, redact.json = scanPath, jsonOut
				return runScanRedact(ctx, scanIO{in: cmd.InOrStdin(), out: cmd.OutOrStdout(), errw: cmd.ErrOrStderr()}, redact)
			}
			return runScan(ctx, cmd.OutOrStdout(), scanPath, jsonOut)
		},
	}
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return scanFailure("%v", err) })
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.StringVar(&scanPath, "path", "", "scan the .jsonl files under this directory only")
	f.BoolVar(&redact.redact, "redact", false, "replace each found secret in the transcript files with a mask of the same length (cannot be undone)")
	f.BoolVar(&redact.yes, "yes", false, "with --redact: do not ask for confirmation")
	f.BoolVar(&redact.dryRun, "dry-run", false, "with --redact: show what would change and write nothing")
	return cmd
}

func scanRoots(path string) []transcriptscan.Root {
	if path != "" {
		return []transcriptscan.Root{{Dir: path}}
	}
	return scanstore.DefaultRoots()
}

func checkScanPath(path string) error {
	if path == "" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return scanFailure("scan --path %q: %v", path, err)
	}
	if !info.IsDir() {
		return scanFailure("scan --path %q: not a directory", path)
	}
	return nil
}

func doScan(ctx context.Context, w io.Writer, path string, live bool) (*transcriptscan.Result, *scanstore.Report, error) {
	opts := transcriptscan.Options{Roots: scanRoots(path)}
	if live {
		opts.OnFinding = func(f transcriptscan.Finding) { fmt.Fprintln(w, scanLine(f)) }
	}
	start := time.Now()
	res, err := transcriptscan.Scan(ctx, opts)
	if err != nil {
		return nil, nil, scanFailure("scan: %v", err)
	}
	rep := scanstore.New(res, scanstore.SourceCLI, start, time.Since(start))
	if old := scanstore.Load(); old != nil {
		rep.LastRedact = old.LastRedact
	}
	saveScanReport(rep)
	return res, rep, nil
}

func saveScanReport(rep *scanstore.Report) {
	_ = scanstore.Save(rep)
}

func runScan(ctx context.Context, w io.Writer, path string, jsonOut bool) error {
	if err := checkScanPath(path); err != nil {
		return err
	}
	res, _, err := doScan(ctx, w, path, !jsonOut)
	if err != nil {
		return err
	}
	if jsonOut {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res); err != nil {
			return scanFailure("scan: %v", err)
		}
	} else {
		printScanFooter(w, res)
	}
	if res.Summary.Findings > 0 {
		return &scanExitError{code: scanExitFindings}
	}
	if hasReadFailure(res) {
		return scanFailure("scan: some transcripts could not be read (see the not scanned lines)")
	}
	return nil
}

func hasReadFailure(res *transcriptscan.Result) bool {
	for _, s := range res.NotScanned {
		if s.ReadFailure {
			return true
		}
	}
	return false
}

func guardResult(res *transcriptscan.Result) { transcriptscan.GuardResult(res) }

func escapeCtl(s string) string { return transcriptscan.EscapeCtl(s) }

func scanLine(f transcriptscan.Finding) string {
	sent := "model-authored"
	if f.SentToProvider {
		sent = "sent to provider: yes"
	} else if f.Location == transcriptscan.LocOther {
		sent = "sent to provider: unknown"
	}
	parts := []string{f.Agent, shortSession(f.Session), scanTime(f.Time), f.LocationText(), sent, f.Type, f.Masked}
	if f.Count > 1 {
		parts = append(parts, fmt.Sprintf("x%d", f.Count))
	}
	parts = append(parts, "fix: "+f.Fix)
	return escapeCtl(transcriptscan.Guard(strings.Join(parts, " · ")))
}

func shortSession(id string) string {
	if r := []rune(id); len(r) > 8 {
		return string(r[:8])
	}
	return id
}

func scanTime(ts string) string {
	if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		return t.UTC().Format("2006-01-02 15:04Z")
	}
	return "unknown time"
}

func printScanFooter(w io.Writer, res *transcriptscan.Result) {
	for _, r := range res.Scanned {
		fmt.Fprintf(w, "scanned: %s %s (%d files)\n", escapeCtl(r.Agent), escapeCtl(r.Dir), r.Files)
	}
	for _, s := range res.NotScanned {
		agent := s.Agent
		if agent == "" {
			agent = "transcripts"
		}
		fmt.Fprintf(w, "not scanned: %s %s (%s)\n", escapeCtl(agent), escapeCtl(s.Path), escapeCtl(s.Reason))
	}
	fmt.Fprintf(w, "ssg scan: %d likely secrets in %d sessions · %d files scanned · nothing left this machine\n",
		res.Summary.Findings, res.Summary.Sessions, res.Summary.Files)
}
