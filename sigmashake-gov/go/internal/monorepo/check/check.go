package check

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/sigmashakeinc/ssg-go/internal/server"
)

const manifestRel = ".sigmashake/mono.json"

const (
	exitFail  = 1
	exitUsage = 2
)

type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

func (e *exitError) SSGExitCode() int { return e.code }

func usageErr(format string, a ...any) error {
	return &exitError{code: exitUsage, msg: fmt.Sprintf(format, a...)}
}

type manifest struct {
	Projects []manifestProject `json:"projects"`
}

type manifestProject struct {
	Slug string `json:"slug"`
	Kind string `json:"kind"`
}

type ProjectResult struct {
	Slug     string                       `json:"slug"`
	Dir      string                       `json:"dir"`
	Kind     string                       `json:"kind"`
	Pass     bool                         `json:"pass"`
	AINative server.OfflineAINativeResult `json:"aiNative"`
	Certify  server.OfflineCertifyResult  `json:"certify"`
}

type Report struct {
	Schema   int             `json:"schema"`
	Root     string          `json:"root"`
	Pass     bool            `json:"pass"`
	Projects []ProjectResult `json:"projects"`
}

func NewCmd() *cobra.Command {
	return newCmd(os.Getwd)
}

func newCmd(getwd func() (string, error)) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "check [dir...]",
		Short: "Check that each project is AI native and certified gold",
		Long: "Score each project with the AI-native and certification evaluators of the SigmaShake workspace.\n" +
			"A project passes when it is AI native and certified gold.\n" +
			"With no argument, check every project in .sigmashake/mono.json.\n" +
			"With one or more directories, check each directory. No manifest is needed.\n" +
			"Exit 0 when every project passes. Exit 1 when a project fails. Exit 2 for a usage error.",
		Args:          cobra.ArbitraryArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			wd, err := getwd()
			if err != nil {
				return usageErr("cannot read the working directory: %v", err)
			}
			return run(cmd.OutOrStdout(), wd, args, asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the result as JSON")
	return cmd
}

type target struct {
	slug string
	kind string
	abs  string
}

func run(out io.Writer, wd string, args []string, asJSON bool) error {
	wd, err := filepath.Abs(wd)
	if err != nil {
		return usageErr("cannot resolve the working directory: %v", err)
	}
	root := findRoot(wd)
	mf, mfErr := readManifest(root)
	targets, err := collectTargets(root, wd, args, mf, mfErr)
	if err != nil {
		return err
	}
	report := Report{Schema: 1, Root: filepath.ToSlash(root), Pass: true, Projects: make([]ProjectResult, 0, len(targets))}
	for _, t := range targets {
		res, err := checkScoreTarget(root, t)
		if err != nil {
			return err
		}
		if !res.Pass {
			report.Pass = false
		}
		report.Projects = append(report.Projects, res)
	}
	if err := checkWriteReport(out, report, asJSON); err != nil {
		return err
	}
	if !report.Pass {
		return &exitError{code: exitFail}
	}
	return nil
}

func checkScoreTarget(root string, t target) (ProjectResult, error) {
	info, statErr := os.Stat(t.abs)
	if statErr != nil || !info.IsDir() {
		return ProjectResult{}, usageErr("project directory %q does not exist", relSlash(root, t.abs))
	}
	ai, aiErr := server.OfflineAINative(root, t.abs)
	if aiErr != nil {
		return ProjectResult{}, usageErr("cannot score %q: %v", relSlash(root, t.abs), aiErr)
	}
	cert, certErr := server.OfflineCertify(root, t.abs)
	if certErr != nil {
		return ProjectResult{}, usageErr("cannot score %q: %v", relSlash(root, t.abs), certErr)
	}
	ai.Dir = relSlash(root, ai.Dir)
	cert.Dir = relSlash(root, cert.Dir)
	return ProjectResult{
		Slug: t.slug, Dir: relSlash(root, t.abs), Kind: t.kind, Pass: ai.Native && cert.Gold, AINative: ai, Certify: cert,
	}, nil
}

func checkWriteReport(out io.Writer, report Report, asJSON bool) error {
	if asJSON {
		return writeJSON(out, report)
	}
	return writeText(out, report)
}

func checkManifestTargets(root string, mf *manifest, mfErr error) ([]target, error) {
	if mfErr != nil {
		return nil, mfErr
	}
	if mf == nil {
		return nil, usageErr("no %s found. Give one or more project directories", manifestRel)
	}
	if len(mf.Projects) == 0 {
		return nil, usageErr("%s lists no projects. Give one or more project directories", manifestRel)
	}
	targets := make([]target, 0, len(mf.Projects))
	for _, p := range mf.Projects {
		if !checkSlugOK(p.Slug) {
			return nil, usageErr("%s has a bad project slug %q", manifestRel, p.Slug)
		}
		targets = append(targets, target{slug: p.Slug, kind: kindOrDash(p.Kind), abs: filepath.Join(root, p.Slug)})
	}
	return targets, nil
}

func checkSlugOK(slug string) bool {
	if slug == "" || slug == "." || slug == ".." || slug != filepath.Base(slug) {
		return false
	}
	return !strings.ContainsAny(slug, `/\`)
}

func collectTargets(root, wd string, args []string, mf *manifest, mfErr error) ([]target, error) {
	if len(args) == 0 {
		return checkManifestTargets(root, mf, mfErr)
	}
	targets := make([]target, 0, len(args))
	for _, a := range args {
		abs := a
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(wd, abs)
		}
		abs = filepath.Clean(abs)
		targets = append(targets, target{slug: filepath.Base(abs), kind: kindFor(mf, root, abs), abs: abs})
	}
	return targets, nil
}

func kindFor(mf *manifest, root, abs string) string {
	if mf == nil {
		return "-"
	}
	rel := relSlash(root, abs)
	for _, p := range mf.Projects {
		if p.Slug == rel {
			return kindOrDash(p.Kind)
		}
	}
	return "-"
}

func kindOrDash(kind string) string {
	if kind == "" {
		return "-"
	}
	return kind
}

func findRoot(dir string) string {
	if r, ok := walkUp(dir, func(d string) bool {
		info, err := os.Stat(filepath.Join(d, filepath.FromSlash(manifestRel)))
		return err == nil && !info.IsDir()
	}); ok {
		return r
	}
	if r, ok := walkUp(dir, func(d string) bool {
		_, err := os.Stat(filepath.Join(d, ".git"))
		return err == nil
	}); ok {
		return r
	}
	return dir
}

func walkUp(dir string, found func(string) bool) (string, bool) {
	for d := dir; ; {
		if found(d) {
			return d, true
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", false
		}
		d = parent
	}
}

func readManifest(root string) (*manifest, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(manifestRel)))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, usageErr("cannot read %s: %v", manifestRel, err)
	}
	var mf manifest
	if err := json.Unmarshal(data, &mf); err != nil {
		return nil, usageErr("%s is not valid JSON: %v", manifestRel, err)
	}
	return &mf, nil
}

func relSlash(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

func writeJSON(out io.Writer, r Report) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	_, err = out.Write(append(data, '\n'))
	return err
}

func verdict(p ProjectResult) string {
	if p.Pass {
		return "PASS"
	}
	return "FAIL"
}

func writeText(out io.Writer, r Report) error {
	tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	fmt.Fprintln(tw, "PROJECT\tKIND\tAI-NATIVE\tCERTIFIED\tVERDICT")
	for _, p := range r.Projects {
		fmt.Fprintf(tw, "%s\t%s\t%d %s\t%d %s\t%s\n",
			p.Dir, p.Kind, p.AINative.Score, p.AINative.Tier, p.Certify.Score, p.Certify.Level, verdict(p))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, p := range r.Projects {
		if p.Pass {
			continue
		}
		fmt.Fprintf(out, "\n%s: FAIL\n", p.Dir)
		for _, s := range p.AINative.Signals {
			writeSignal(out, "AI-native", s)
		}
		for _, d := range p.Certify.Dimensions {
			for _, s := range d.Signals {
				writeSignal(out, "Certify/"+d.Label, s)
			}
		}
	}
	return nil
}

func writeSignal(out io.Writer, group string, s server.OfflineSignal) {
	if s.State == "ok" {
		return
	}
	fmt.Fprintf(out, "  [%s] %s (%s): %s\n", group, s.Label, s.State, s.Reason)
}
