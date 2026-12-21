package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-desktop/internal/supplychain"
)

const (
	vcScanTimeout = 10 * time.Minute
	vcScanOutCap  = 256 << 20
	vcGoListCap   = 16 << 20
	vcStderrCap   = 2 << 10

	vcInstallHint = "govulncheck not found: go install golang.org/x/vuln/cmd/govulncheck@v1.5.0"
	vcStdlibHint  = "fix: pin toolchain goX.Y.Z in the target go.mod, or set GOTOOLCHAIN"
)

var (
	vcNameRE = regexp.MustCompile(`^[a-z0-9-]+$`)
	vcTagsRE = regexp.MustCompile(`^[a-z0-9_]+(,[a-z0-9_]+)*$`)
	vcPkgRE  = regexp.MustCompile(`^(\.|\./[A-Za-z0-9_./-]+)$`)
	vcDepRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./~-]*$`)
)

func vexVerifier() supplychain.SigVerifier {
	return func(fileName string, body, sigJSON []byte) error {
		sig, err := supplychain.ReadDetachedSig(bytes.NewReader(sigJSON))
		if err != nil {
			return err
		}
		return supplychain.VerifyDetached(sig, supplychain.VEXPayloadType, body, pinnedPubkeyHex)
	}
}

func failSummary(t supplychain.Target, reasons ...string) supplychain.Summary {
	t.Tags = append([]string{}, t.Tags...)
	return supplychain.Summary{
		Schema:       supplychain.SummarySchema,
		Target:       t,
		Verdict:      supplychain.VerdictFail,
		Reasons:      append([]string{}, reasons...),
		Called:       []supplychain.Advisory{},
		Accepted:     []supplychain.AcceptedAdvisory{},
		ImportedOnly: []supplychain.Advisory{},
	}
}

func vcFail(stderr io.Writer, out string, t supplychain.Target, code int, reason string) int {
	fmt.Fprintf(stderr, "vulncheck %s: FAIL: %s\n", t.Name, reason)
	if err := supplychain.WriteSummary(out, failSummary(t, reason)); err != nil {
		fmt.Fprintf(stderr, "vulncheck %s: cannot write summary: %v\n", t.Name, err)
	}
	return code
}

type capWriter struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	n := len(p)
	if room := w.max - w.buf.Len(); n > room {
		w.over = true
		p = p[:max(room, 0)]
	}
	w.buf.Write(p)
	return n, nil
}

func vcExec(ctx context.Context, dir, path string, argv []string, outMax int) ([]byte, string, error) {
	for attempt := 0; ; attempt++ {
		cmd := exec.CommandContext(ctx, path, argv...)
		cmd.Dir = dir
		so := &capWriter{max: outMax}
		se := &capWriter{max: vcStderrCap}
		cmd.Stdout, cmd.Stderr = so, se
		err := cmd.Run()
		if err != nil && attempt == 0 && errors.Is(err, syscall.ETXTBSY) {
			continue
		}
		if err == nil && so.over {
			err = fmt.Errorf("output exceeds %d bytes", outMax)
		}
		if err == nil {
			err = ctx.Err()
		}
		return so.buf.Bytes(), strings.TrimSpace(se.buf.String()), err
	}
}

type vcFlags struct {
	name, dir, tags, pkg, requireDep, vexDir, out string
}

func parseVulncheckFlags(args []string, stderr io.Writer) (vcFlags, int, bool) {
	var f vcFlags
	fs := flag.NewFlagSet("vulncheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&f.name, "name", "", "target name (^[a-z0-9-]+$)")
	fs.StringVar(&f.dir, "dir", ".", "module directory to scan")
	fs.StringVar(&f.tags, "tags", "", "comma-separated build tags")
	fs.StringVar(&f.pkg, "pkg", ".", "package to scan ('.' or ./path)")
	fs.StringVar(&f.requireDep, "require-dep", "", "import path the scan tags must reach")
	fs.StringVar(&f.vexDir, "vex-dir", "", "directory of signed VEX files")
	fs.StringVar(&f.out, "out", "", "summary file to write")
	if err := fs.Parse(args); err != nil {
		return f, 2, false
	}
	usage := func(msg string) (vcFlags, int, bool) {
		fmt.Fprintf(stderr, "vulncheck: %s\n", msg)
		return f, 2, false
	}
	switch {
	case fs.NArg() != 0:
		return usage("unexpected argument " + fs.Arg(0))
	case !vcNameRE.MatchString(f.name):
		return usage("--name is required and must match ^[a-z0-9-]+$")
	case !vcTagsRE.MatchString(f.tags):
		return usage("--tags is required and must match ^[a-z0-9_]+(,[a-z0-9_]+)*$")
	case !vcPkgRE.MatchString(f.pkg) || strings.Contains(f.pkg, ".."):
		return usage("--pkg must be '.' or ./path")
	case f.requireDep != "" && !vcDepRE.MatchString(f.requireDep):
		return usage("--require-dep is not an import path")
	case f.out == "":
		return usage("--out is required")
	}
	return f, 0, true
}

func runVulncheck(args []string, stdout, stderr io.Writer) int {
	f, code, ok := parseVulncheckFlags(args, stderr)
	if !ok {
		return code
	}
	target := supplychain.Target{Name: f.name, Dir: f.dir, Tags: strings.Split(f.tags, ","), Pkg: f.pkg}

	if err := supplychain.WriteSummary(f.out, failSummary(target, "scan did not complete")); err != nil {
		fmt.Fprintf(stderr, "vulncheck %s: cannot write summary: %v\n", f.name, err)
		return 1
	}

	if os.Getenv("GOVULNDB") != "" {
		return vcFail(stderr, f.out, target, 1, "GOVULNDB is set: the scan must use the official database")
	}
	scanner, err := lookPath("govulncheck")
	if err != nil {
		return vcFail(stderr, f.out, target, 2, vcInstallHint)
	}
	if f.requireDep != "" {
		if code := vcReachCheck(stderr, f, target); code != 0 {
			return code
		}
	}
	scan, code, ok := vcRunScan(stderr, f, target, scanner)
	if !ok {
		return code
	}
	sum, code, ok := vcSummarize(stderr, f, target, scan)
	if !ok {
		return code
	}
	return vcFinish(stdout, stderr, f, sum)
}

func vcRunScan(stderr io.Writer, f vcFlags, target supplychain.Target, scanner string) (supplychain.Scan, int, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), vcScanTimeout)
	defer cancel()
	argv := []string{"-tags", f.tags, "-format", "json", f.pkg}
	raw, errText, err := vcExec(ctx, f.dir, scanner, argv, vcScanOutCap)
	if err != nil {
		return supplychain.Scan{}, vcFail(stderr, f.out, target, 1, vcDescribe("govulncheck failed", err, errText)), false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return supplychain.Scan{}, vcFail(stderr, f.out, target, 1, vcDescribe("govulncheck printed nothing", nil, errText)), false
	}
	scan, err := supplychain.ParseGovulncheckJSON(bytes.NewReader(raw))
	if err != nil {
		return supplychain.Scan{}, vcFail(stderr, f.out, target, 1, "govulncheck output rejected: "+err.Error()), false
	}
	return scan, 0, true
}

func vcSummarize(stderr io.Writer, f vcFlags, target supplychain.Target, scan supplychain.Scan) (supplychain.Summary, int, bool) {
	var vex supplychain.VEXSet
	if f.vexDir != "" {
		var err error
		if vex, err = supplychain.LoadVEXDir(f.vexDir, vexVerifier()); err != nil {
			return supplychain.Summary{}, vcFail(stderr, f.out, target, 1, "VEX load failed: "+err.Error()), false
		}
	}
	return supplychain.Evaluate(scan, target, vex), 0, true
}

func vcFinish(stdout, stderr io.Writer, f vcFlags, sum supplychain.Summary) int {
	if err := supplychain.WriteSummary(f.out, sum); err != nil {
		fmt.Fprintf(stderr, "vulncheck %s: cannot write summary: %v\n", f.name, err)
		return 1
	}
	vcReport(stdout, sum)
	for _, r := range sum.Reasons {
		fmt.Fprintf(stderr, "vulncheck %s: %s\n", f.name, r)
	}
	fmt.Fprintf(stdout, "vulncheck %s: %s\n", f.name, sum.Verdict)
	if sum.Verdict != supplychain.VerdictPass {
		return 1
	}
	return 0
}

func vcReachCheck(stderr io.Writer, f vcFlags, target supplychain.Target) int {
	goPath, err := lookPath("go")
	if err != nil {
		return vcFail(stderr, f.out, target, 2, "go not found: the tag reach check cannot run")
	}
	ctx, cancel := context.WithTimeout(context.Background(), vcScanTimeout)
	defer cancel()
	raw, errText, err := vcExec(ctx, f.dir, goPath, []string{"list", "-deps", "-tags", f.tags, f.pkg}, vcGoListCap)
	if err != nil {
		return vcFail(stderr, f.out, target, 1, vcDescribe("go list failed", err, errText))
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == f.requireDep {
			return 0
		}
	}
	return vcFail(stderr, f.out, target, 1, "scan tags do not reach "+f.requireDep)
}

func vcDescribe(what string, err error, stderrText string) string {
	msg := what
	if err != nil {
		msg += ": " + err.Error()
	}
	if stderrText != "" {
		msg += ": " + stderrText
	}
	return msg
}

func vcReport(w io.Writer, s supplychain.Summary) {
	line := func(kind string, a supplychain.Advisory, extra string) {
		fmt.Fprintf(w, "%s %s %s@%s fixed=%s%s\n", kind, a.ID, a.Module, a.Version, a.FixedVersion, extra)
		if a.Module == "stdlib" {
			fmt.Fprintln(w, vcStdlibHint)
		}
	}
	for _, a := range s.Called {
		line("called", a, " symbol="+a.Symbol)
	}
	for _, a := range s.Accepted {
		line("accepted", a.Advisory, " vex="+a.File)
	}
	for _, a := range s.ImportedOnly {
		line("imported_only", a, "")
	}
}

type vcSummaryList []string

func (l *vcSummaryList) String() string     { return strings.Join(*l, ",") }
func (l *vcSummaryList) Set(v string) error { *l = append(*l, v); return nil }

func runVulncheckVerdict(args []string, stdout, stderr io.Writer) int {
	var files vcSummaryList
	fs := flag.NewFlagSet("vulncheck-verdict", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Var(&files, "summary", "summary file to check (repeatable)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 || len(files) == 0 {
		fmt.Fprintln(stderr, "vulncheck-verdict: at least one --summary is required and no other argument")
		return 2
	}
	code := 0
	for _, p := range files {
		s, err := supplychain.ReadSummary(p)
		switch {
		case err != nil:
			fmt.Fprintf(stderr, "vulncheck-verdict: %s: %v\n", p, err)
			code = 1
		case s.Verdict != supplychain.VerdictPass:
			fmt.Fprintf(stderr, "vulncheck-verdict: %s: verdict %s\n", p, s.Verdict)
			code = 1
		default:
			fmt.Fprintf(stdout, "vulncheck-verdict: %s: pass\n", p)
		}
	}
	return code
}
