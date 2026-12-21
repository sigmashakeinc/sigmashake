package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/scanstore"
	"github.com/sigmashakeinc/ssg-go/internal/transcriptscan"
)

const (
	scanRedactPrompt = "Replace these secrets in the transcript files? This cannot be undone. [y/N] "
	scanRedactNote   = "Redaction removes the secrets from the files on this machine. A secret that went to the model provider is still exposed: rotate it."
)

type scanRedactArgs struct {
	path   string
	redact bool
	yes    bool
	dryRun bool
	json   bool
}

type scanIO struct {
	in   io.Reader
	out  io.Writer
	errw io.Writer
}

var scanStdinIsTTY = func() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

type scanRedactOutput struct {
	Scan      *transcriptscan.Result       `json:"scan"`
	Redact    *transcriptscan.RedactResult `json:"redact"`
	Remaining transcriptscan.Summary       `json:"remaining"`
}

func runScanRedact(ctx context.Context, sio scanIO, a scanRedactArgs) error {
	if a.needsPrompt() && !scanStdinIsTTY() {
		return scanFailure("use --yes to redact without a prompt")
	}
	if err := checkScanPath(a.path); err != nil {
		return err
	}
	res, rep, err := doScan(ctx, sio.out, a.path, !a.json)
	if err != nil {
		return err
	}
	files := scanstore.FilesOf(res)
	if !a.json {
		printScanFooter(sio.out, res)
		fmt.Fprintf(sio.out, "redact: %d likely secrets in %d files\n", res.Summary.Findings, len(files))
	}
	if res.Summary.Findings == 0 {
		return finishRedact(sio, a, res, &transcriptscan.RedactResult{Skipped: []transcriptscan.Skip{}}, remainingOf(res))
	}
	if a.needsPrompt() && !confirmRedact(sio) {
		return &scanExitError{code: scanExitFindings}
	}
	return redactAndRescan(ctx, sio, a, res, rep, files)
}

func (a scanRedactArgs) needsPrompt() bool { return !a.dryRun && !a.yes }

func redactAndRescan(ctx context.Context, sio scanIO, a scanRedactArgs, res *transcriptscan.Result, rep *scanstore.Report, files []string) error {
	rr, err := transcriptscan.Redact(ctx, transcriptscan.RedactOptions{Roots: scanRoots(a.path), Files: files, DryRun: a.dryRun})
	if err != nil {
		return scanFailure("redact: %v", err)
	}
	rem := remainingOf(res)
	if !a.dryRun {
		if rem, err = rescanRedacted(ctx, a, res, rep, rr, files); err != nil {
			return err
		}
	}
	return finishRedact(sio, a, res, rr, rem)
}

type remaining struct {
	summary transcriptscan.Summary
	files   int
}

func remainingOf(res *transcriptscan.Result) remaining {
	return remaining{summary: res.Summary, files: len(scanstore.FilesOf(res))}
}

func rescanRedacted(ctx context.Context, a scanRedactArgs, res *transcriptscan.Result, rep *scanstore.Report, rr *transcriptscan.RedactResult, files []string) (remaining, error) {
	if len(files) == 0 {
		return remainingOf(res), nil
	}
	again, err := transcriptscan.Scan(ctx, transcriptscan.Options{Roots: scanRoots(a.path), Files: files})
	if err != nil {
		return remaining{}, scanFailure("scan: %v", err)
	}
	guardResult(again)
	merged := scanstore.Merge(res, again, files)
	rep.Result = merged
	rep.LastRedact = scanstore.NewLastRedact(rr, time.Now())
	saveScanReport(rep)
	return remainingOf(merged), nil
}

func confirmRedact(sio scanIO) bool {
	fmt.Fprint(sio.errw, scanRedactPrompt)
	line, _ := bufio.NewReader(sio.in).ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}

func finishRedact(sio scanIO, a scanRedactArgs, res *transcriptscan.Result, rr *transcriptscan.RedactResult, rem remaining) error {
	if a.json {
		if err := encodeScanJSON(sio.out, scanRedactOutput{Scan: res, Redact: rr, Remaining: rem.summary}); err != nil {
			return err
		}
	} else {
		printRedactText(sio.out, a.dryRun, rr, rem)
	}
	if rem.summary.Findings > 0 {
		return &scanExitError{code: scanExitFindings}
	}
	if hasReadFailure(res) {
		return scanFailure("scan: some transcripts could not be read (see the not scanned lines)")
	}
	return nil
}

func encodeScanJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return scanFailure("scan: %v", err)
	}
	return nil
}

func printRedactText(w io.Writer, dry bool, rr *transcriptscan.RedactResult, rem remaining) {
	verb := "redacted"
	if dry {
		verb = "dry run: would redact"
	}
	fmt.Fprintf(w, "%s: %d secrets in %d files\n", verb, rr.Redacted, rr.FilesChanged)
	if rr.Unlocated > 0 {
		fmt.Fprintf(w, "left in place: %d secrets (not found in the raw text, or the change would break the line)\n", rr.Unlocated)
	}
	for _, s := range rr.Skipped {
		fmt.Fprintf(w, "skipped: %s (%s)\n", escapeCtl(s.Path), escapeCtl(s.Reason))
	}
	if dry {
		fmt.Fprintln(w, "dry run: nothing was written")
		return
	}
	fmt.Fprintf(w, "remaining: %d likely secrets in %d files\n", rem.summary.Findings, rem.files)
	fmt.Fprintln(w, scanRedactNote)
}
