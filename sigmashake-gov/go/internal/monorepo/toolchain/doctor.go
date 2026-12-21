package toolchain

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	posixpath "path"
	"path/filepath"
	"regexp"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

const (
	nextInstall = "ssg mono doctor --install"
	nextYes     = "ssg mono doctor --install --yes"
)

type ExitError struct{ Code int }

func (e *ExitError) Error() string { return "" }

func (e *ExitError) SSGExitCode() int { return e.Code }

type Options struct {
	Install     bool
	Yes         bool
	DryRun      bool
	JSON        bool
	StepTimeout time.Duration
}

type StepResult struct {
	ID       string `json:"id"`
	Tool     string `json:"tool"`
	Status   string `json:"status"`
	Error    string `json:"error,omitempty"`
	NextStep string `json:"nextStep,omitempty"`
	Shadowed string `json:"shadowed,omitempty"`
}

type Report struct {
	Schema   int             `json:"schema"`
	Root     string          `json:"root,omitempty"`
	MonoRepo bool            `json:"monoRepo"`
	OK       bool            `json:"ok"`
	Tools    []ToolStatus    `json:"tools"`
	Services []ServiceStatus `json:"services"`
	Plan     []StepInfo      `json:"plan,omitempty"`
	Results  []StepResult    `json:"results,omitempty"`
	NextStep string          `json:"nextStep,omitempty"`
}

func NewDoctorCmd() *cobra.Command {
	env := DefaultEnv()
	env.Out, env.Err, env.Stdin = nil, nil, nil
	return newDoctorCmd(env)
}

func newDoctorCmd(env *Env) *cobra.Command {
	var opts Options
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the toolchain and the workflow tools of a mono repo",
		Long: "Check git, bun, ssg, the workflow tools, and the tools that the projects need.\n" +
			"Exit 0 only when every required tool is ok.\n" +
			"With --install, print a plan and install what is missing after you agree.\n" +
			"The doctor never runs sudo, su, doas, or runas. A step that needs elevation is printed.",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			e := *env
			if e.Out == nil {
				e.Out = cmd.OutOrStdout()
			}
			if e.Err == nil {
				e.Err = cmd.ErrOrStderr()
			}
			if e.Stdin == nil {
				in := cmd.InOrStdin()
				e.Stdin, e.StdinTTY = in, fileIsTerminal(in)
			}
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			if code := e.Run(ctx, opts); code != 0 {
				return &ExitError{Code: code}
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&opts.Install, "install", false, "install the missing tools (asks first)")
	f.BoolVarP(&opts.Yes, "yes", "y", false, "do not ask before the install")
	f.BoolVar(&opts.DryRun, "dry-run", false, "print the install plan and change nothing")
	f.BoolVar(&opts.JSON, "json", false, "print the result as JSON")
	f.DurationVar(&opts.StepTimeout, "step-timeout", 15*time.Minute, "time limit for one install step")
	return cmd
}

func (e *Env) check(ctx context.Context, m *Manifest) ([]ToolStatus, []ServiceStatus) {
	var tools []ToolStatus
	var svcs []ServiceStatus
	for _, t := range Tools() {
		req := requiredFor(t, m)
		st := e.detect(ctx, t, req)
		if t.ID != "ssg" && (st.Status == StatusOutdated || st.Status == StatusUnreadable) {
			st.Shadowed = e.shadowedBy(ctx, t, st)
		}
		tools = append(tools, st)
		if t.Service != nil && req {
			url := t.Service.URL()
			svcs = append(svcs, ServiceStatus{Tool: t.ID, URL: url, Healthy: e.Health(ctx, url)})
		}
	}
	return tools, svcs
}

func allOK(tools []ToolStatus) bool {
	for _, t := range tools {
		if !t.OK() {
			return false
		}
	}
	return true
}

func readyOrServices(w io.Writer, svcs []ServiceStatus, printNext bool) string {
	var down []string
	for _, s := range svcs {
		if !s.Healthy {
			down = append(down, s.Tool)
		}
	}
	if len(down) == 0 {
		fmt.Fprintln(w, "All required tools are ready.")
		return ""
	}
	fmt.Fprintln(w, "The required tools are ok.")
	fmt.Fprintf(w, "These required services are down: %s.\n", strings.Join(down, ", "))
	if printNext {
		fmt.Fprintln(w, "Next step: "+nextInstall)
	}
	return nextInstall
}

func (e *Env) nextAfterCheck(tools []ToolStatus) string {
	var advice []string
	seen := map[string]bool{}
	for _, t := range tools {
		if t.OK() {
			continue
		}
		if t.Shadowed == "" {
			return nextInstall
		}
		if a := e.pathAdvice(t.Shadowed); !seen[a] {
			seen[a] = true
			advice = append(advice, a)
		}
	}
	if len(advice) == 0 {
		return nextInstall
	}
	return strings.Join(advice, "; ") + ", then run: ssg mono doctor"
}

func exitFor(ok bool) int {
	if ok {
		return 0
	}
	return 1
}

func (e *Env) Run(ctx context.Context, opts Options) int {
	human := e.Out
	if opts.JSON {
		human = e.Err
	}
	e.log = human
	rep := Report{Schema: 1}
	manifest, ok := e.doctorLoadManifest(human, opts, &rep)
	if !ok {
		return 1
	}
	if !rep.MonoRepo {
		fmt.Fprintln(human, "Not inside a mono repo. Checking the base set only (go and node are not required).")
	}
	rep.Tools, rep.Services = e.check(ctx, manifest)
	rep.OK = allOK(rep.Tools)
	printTable(human, rep)

	if !opts.Install && !opts.DryRun {
		return e.doctorCheckOnly(human, opts, &rep)
	}

	steps := e.buildPlan(ctx, rep.Tools, rep.Services)
	rep.Plan = doctorPlanInfo(steps)
	if code, stop := e.doctorPreview(human, opts, &rep, steps); stop {
		return code
	}

	runnable := doctorRunnable(steps)
	if runnable == 0 {
		rep.Results = manualResults(steps)
		rep.NextStep = e.finish(human, rep.Results, nil)
		e.emit(opts, rep)
		return exitFor(rep.OK)
	}
	if code, stop := e.doctorConfirm(human, opts, &rep, runnable); stop {
		return code
	}
	return e.doctorInstall(ctx, human, opts, &rep, steps, manifest)
}

func (e *Env) doctorLoadManifest(human io.Writer, opts Options, rep *Report) (*Manifest, bool) {
	cwd, err := e.Getwd()
	if err != nil {
		return nil, true
	}
	root, ok := FindRoot(cwd)
	if !ok {
		return nil, true
	}
	m, err := ReadManifest(root)
	if err != nil {
		fmt.Fprintf(human, "ssg mono doctor: %v\n", err)
		fmt.Fprintf(human, "Next step: fix or restore %s, then run: ssg mono doctor\n", filepath.Join(root, filepath.FromSlash(ManifestRel)))
		rep.Root, rep.NextStep = root, "ssg mono doctor"
		e.emit(opts, *rep)
		return nil, false
	}
	rep.Root, rep.MonoRepo = root, true
	return &m, true
}

func (e *Env) doctorCheckOnly(human io.Writer, opts Options, rep *Report) int {
	if rep.OK {
		rep.NextStep = readyOrServices(human, rep.Services, true)
	} else {
		rep.NextStep = e.nextAfterCheck(rep.Tools)
		fmt.Fprintln(human, "Some required tools are not ready.")
		fmt.Fprintln(human, "Next step: "+rep.NextStep)
	}
	e.emit(opts, *rep)
	return exitFor(rep.OK)
}

func doctorPlanInfo(steps []Step) []StepInfo {
	var out []StepInfo
	if len(steps) > 0 {
		out = make([]StepInfo, 0, len(steps))
	}
	for _, s := range steps {
		out = append(out, s.Info())
	}
	return out
}

func (e *Env) doctorPreview(human io.Writer, opts Options, rep *Report, steps []Step) (int, bool) {
	if len(steps) == 0 {
		fmt.Fprintln(human, "Nothing to install.")
		return e.doctorStop(human, opts, rep), true
	}
	printPlan(human, steps)
	if opts.DryRun {
		fmt.Fprintln(human, "Dry run: nothing was changed.")
		return e.doctorStop(human, opts, rep), true
	}
	return 0, false
}

func (e *Env) doctorStop(human io.Writer, opts Options, rep *Report) int {
	if !rep.OK {
		rep.NextStep = e.nextAfterCheck(rep.Tools)
		fmt.Fprintln(human, "Next step: "+rep.NextStep)
	}
	e.emit(opts, *rep)
	return exitFor(rep.OK)
}

func doctorRunnable(steps []Step) int {
	n := 0
	for _, s := range steps {
		if s.Runnable() {
			n++
		}
	}
	return n
}

func (e *Env) doctorConfirm(human io.Writer, opts Options, rep *Report, runnable int) (int, bool) {
	if opts.Yes {
		return 0, false
	}
	if !e.StdinTTY {
		fmt.Fprintln(human, "Refusing to install: stdin is not a terminal and --yes is not set.")
		fmt.Fprintln(human, "Next step: "+nextYes)
		rep.NextStep = nextYes
		e.emit(opts, *rep)
		return 1, true
	}
	fmt.Fprintf(human, "Install %d items? [y/N] ", runnable)
	line, _ := bufio.NewReader(e.Stdin).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
		fmt.Fprintln(human, "Aborted. Nothing was installed.")
		rep.NextStep = nextInstall
		e.emit(opts, *rep)
		return exitFor(rep.OK), true
	}
	return 0, false
}

func (e *Env) doctorInstall(ctx context.Context, human io.Writer, opts Options, rep *Report, steps []Step, manifest *Manifest) int {
	timeout := opts.StepTimeout
	if timeout <= 0 {
		timeout = e.StepTimeout
	}
	rep.Results = e.execute(ctx, human, steps, timeout)
	rep.Tools, rep.Services = e.check(ctx, manifest)
	rep.OK = allOK(rep.Tools)
	printTable(human, *rep)
	rep.NextStep = e.finish(human, rep.Results, rep.Tools)
	if rep.OK {
		if svc := readyOrServices(human, rep.Services, rep.NextStep == ""); rep.NextStep == "" {
			rep.NextStep = svc
		}
	} else if rep.NextStep == "" {
		rep.NextStep = e.nextAfterCheck(rep.Tools)
		fmt.Fprintln(human, "Next step: "+rep.NextStep)
	}
	e.emit(opts, *rep)
	return exitFor(rep.OK)
}

func (e *Env) emit(opts Options, rep Report) {
	if !opts.JSON {
		return
	}
	if rep.Tools == nil {
		rep.Tools = []ToolStatus{}
	}
	if rep.Services == nil {
		rep.Services = []ServiceStatus{}
	}
	data, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Fprintln(e.Out, string(data))
}

func printTable(w io.Writer, rep Report) {
	doctorToolTable(w, rep.Tools)
	if len(rep.Services) == 0 {
		return
	}
	fmt.Fprintln(w)
	doctorServiceTable(w, rep.Services)
}

func doctorToolTable(w io.Writer, tools []ToolStatus) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "TOOL\tREQUIRED\tFOUND\tMINIMUM\tSTATUS")
	for _, t := range tools {
		req, min, status := "no", "-", t.Status
		if t.Required {
			req = "yes"
		} else if status != StatusOK {
			status += " (optional)"
		}
		if t.Minimum != "" {
			min = ">=" + t.Minimum
		}
		found := t.Found
		if found == "" {
			found = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", t.ID, req, found, min, status)
	}
	_ = tw.Flush()
	for _, t := range tools {
		if t.Shadowed != "" {
			fmt.Fprintf(w, "Note: the new %s is at %s, but an older %s on PATH hides it.\n", t.ID, t.Shadowed, t.ID)
		}
	}
}

func doctorServiceTable(w io.Writer, svcs []ServiceStatus) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SERVICE\tURL\tSTATE")
	for _, s := range svcs {
		state := "down"
		if s.Healthy {
			state = "healthy"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", s.Tool, s.URL, state)
	}
	_ = tw.Flush()
}

func printPlan(w io.Writer, steps []Step) {
	fmt.Fprintf(w, "\nInstall plan (%d steps):\n", len(steps))
	for i, s := range steps {
		fmt.Fprintf(w, "%d. %s\n", i+1, s.Title)
		if s.Manual != "" {
			fmt.Fprintf(w, "   MANUAL (not run): %s\n", s.Manual)
			continue
		}
		for j, a := range s.Actions {
			label := "run"
			if j > 0 {
				label = "fallback"
			}
			fmt.Fprintf(w, "   %s: %s\n", label, a.Show)
		}
	}
	fmt.Fprintln(w)
}

func manualResults(steps []Step) []StepResult {
	var out []StepResult
	for _, s := range steps {
		if s.Manual != "" {
			out = append(out, StepResult{ID: s.ID, Tool: s.Tool, Status: "manual", NextStep: s.Manual})
		}
	}
	return out
}

func (e *Env) finish(w io.Writer, results []StepResult, tools []ToolStatus) string {
	counts := map[string]int{}
	next := ""
	for _, r := range results {
		counts[r.Status]++
		if next == "" {
			next = doctorNextFor(r)
		}
	}
	fmt.Fprintf(w, "Summary: %d ok, %d failed, %d manual, %d blocked.\n",
		counts["ok"], counts["failed"], counts["manual"], counts["blocked"])
	if next != "" {
		fmt.Fprintln(w, "Next step: "+next)
	}
	e.doctorPathNotes(w, tools)
	return next
}

func doctorNextFor(r StepResult) string {
	if r.NextStep == "" || (r.Status == "ok" && r.Shadowed == "") {
		return ""
	}
	switch {
	case r.Status == "manual":
		return r.NextStep + ", then run: " + nextInstall
	case r.Shadowed != "":
		return r.NextStep + ", then run: ssg mono doctor"
	}
	return r.NextStep
}

func (e *Env) doctorPathNotes(w io.Writer, tools []ToolStatus) {
	seen := map[string]bool{}
	for _, t := range tools {
		if t.Status != StatusOK || t.OnPath || t.Path == "" {
			continue
		}
		dir := e.dirOf(t.Path)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if e.isWindows() {
			fmt.Fprintf(w, "Note: %s is not on PATH. Add %s to your PATH.\n", t.ID, dir)
		} else {
			fmt.Fprintf(w, "Note: %s is not on PATH. Run: export PATH=\"%s:$PATH\"\n", t.ID, dir)
		}
	}
}

func (e *Env) dirOf(p string) string {
	if e.isWindows() {
		if i := strings.LastIndex(p, `\`); i >= 0 {
			return p[:i]
		}
		return "."
	}
	return posixpath.Dir(p)
}

var elevationRe = regexp.MustCompile("(?i)(^|[\\s;&|(`])(sudo|su|doas|runas)(\\.exe)?(\\s|$)|-verb\\s+runas")

func needsElevation(a Action) bool {
	if elevationRe.MatchString(a.Show) {
		return true
	}
	if len(a.Argv) > 0 {
		base := strings.ToLower(filepath.Base(strings.ReplaceAll(a.Argv[0], `\`, "/")))
		base = strings.TrimSuffix(base, ".exe")
		switch base {
		case "sudo", "su", "doas", "runas":
			return true
		}
		return elevationRe.MatchString(strings.Join(a.Argv, " "))
	}
	return false
}

func firstArg(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	return argv[0]
}

func (e *Env) runAction(ctx context.Context, a Action, timeout time.Duration) error {
	if needsElevation(a) {
		return errors.New("refused: this step needs elevation, and the doctor never elevates")
	}
	if p, ok := e.pinned[firstArg(a.Argv)]; ok {
		a.Argv = append([]string{p}, a.Argv[1:]...)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		if a.Fn != nil {
			done <- a.Fn(ctx)
			return
		}
		out, err := e.Runner.Run(ctx, a.Argv)
		if err != nil {
			err = fmt.Errorf("%w: %s", err, tail(out))
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("timed out after %s", timeout)
		}
		return err
	case <-ctx.Done():
		return fmt.Errorf("timed out after %s", timeout)
	}
}

func (e *Env) execute(ctx context.Context, w io.Writer, steps []Step, timeout time.Duration) []StepResult {
	var results []StepResult
	if len(steps) > 0 {
		results = make([]StepResult, 0, len(steps))
	}
	toolByID := map[string]Tool{}
	for _, t := range Tools() {
		toolByID[t.ID] = t
	}
	for i, s := range steps {
		fmt.Fprintf(w, "[%d/%d] %s\n", i+1, len(steps), s.Title)
		results = append(results, e.doctorRunStep(ctx, w, s, toolByID, timeout))
	}
	return results
}

type doctorOutcome struct {
	done     bool
	shadow   string
	lastErr  error
	lastShow string
}

func (e *Env) doctorRunStep(ctx context.Context, w io.Writer, s Step, toolByID map[string]Tool, timeout time.Duration) StepResult {
	res := StepResult{ID: s.ID, Tool: s.Tool}
	if s.Manual != "" {
		fmt.Fprintf(w, "  MANUAL (not run): %s\n", s.Manual)
		res.Status, res.NextStep = "manual", s.Manual
		return res
	}
	if need, blocked := e.blockedBy(ctx, s, toolByID); blocked {
		fmt.Fprintf(w, "  skipped: %s is not ready\n", need)
		res.Status, res.NextStep = "blocked", "fix "+need+" first, then run: "+nextInstall
		return res
	}
	return e.doctorStepResult(w, s, res, e.doctorTryActions(ctx, w, s, toolByID[s.Tool], timeout))
}

func (e *Env) doctorTryActions(ctx context.Context, w io.Writer, s Step, t Tool, timeout time.Duration) doctorOutcome {
	var out doctorOutcome
	for _, a := range s.Actions {
		out.lastShow = a.Show
		alt, err := e.doctorTryAction(ctx, w, s, t, a, timeout)
		if err != nil {
			out.lastErr = err
			continue
		}
		out.done, out.shadow = true, alt
		if alt != "" {
			e.pin(t.Bin, alt)
		}
		break
	}
	return out
}

func (e *Env) doctorTryAction(ctx context.Context, w io.Writer, s Step, t Tool, a Action, timeout time.Duration) (string, error) {
	if miss := e.missingRequires(a); miss != "" {
		fmt.Fprintf(w, "  skipped: %s is not available: %s\n", miss, a.Show)
		return "", fmt.Errorf("%s is not available", miss)
	}
	fmt.Fprintf(w, "  run: %s\n", a.Show)
	if err := e.runAction(ctx, a, timeout); err != nil {
		fmt.Fprintf(w, "  failed: %v\n", err)
		return "", err
	}
	alt, err := e.verify(ctx, s, t)
	if err != nil {
		fmt.Fprintf(w, "  failed: %v\n", err)
		return "", err
	}
	return alt, nil
}

func (e *Env) doctorStepResult(w io.Writer, s Step, res StepResult, out doctorOutcome) StepResult {
	if !out.done {
		res.Status = "failed"
		if out.lastErr != nil {
			res.Error = out.lastErr.Error()
		}
		res.NextStep = failNext(s, out.lastShow)
		fmt.Fprintf(w, "  next step: %s\n", res.NextStep)
		return res
	}
	fmt.Fprintln(w, "  ok")
	res.Status = "ok"
	if out.shadow != "" {
		res.Shadowed, res.NextStep = out.shadow, e.pathAdvice(out.shadow)
		fmt.Fprintf(w, "  note: the new %s is at %s, but an older %s on PATH hides it.\n", s.Tool, out.shadow, s.Tool)
		fmt.Fprintf(w, "  next step: %s\n", res.NextStep)
	}
	return res
}

func failNext(s Step, lastShow string) string {
	if s.Hint != "" {
		return s.Hint
	}
	return lastShow
}

func (e *Env) blockedBy(ctx context.Context, s Step, byID map[string]Tool) (string, bool) {
	for _, n := range s.Needs {
		t, ok := byID[n]
		if !ok {
			continue
		}
		st := e.detect(ctx, t, true)
		if st.Status == StatusOK {
			continue
		}
		if alt := e.shadowedBy(ctx, t, st); alt != "" {
			e.pin(t.Bin, alt)
			continue
		}
		return n, true
	}
	return "", false
}

func (e *Env) missingRequires(a Action) string {
	for _, r := range a.Requires {
		if !e.have(r) {
			return r
		}
	}
	return ""
}

func (e *Env) verify(ctx context.Context, s Step, t Tool) (string, error) {
	if s.Kind == "service" {
		if !e.waitHealthy(ctx, t.Service.URL()) {
			return "", fmt.Errorf("the service did not answer at %s", t.Service.URL())
		}
		return "", nil
	}
	st := e.detect(ctx, t, true)
	if st.Status == StatusOK {
		return "", nil
	}
	if alt := e.shadowedBy(ctx, t, st); alt != "" {
		return alt, nil
	}
	return "", fmt.Errorf("the step finished, but %s is still %s", t.ID, st.Status)
}

func (e *Env) shadowedBy(ctx context.Context, t Tool, st ToolStatus) string {
	for _, p := range e.candidates(t.Bin) {
		if p == st.Path {
			continue
		}
		if e.probeAt(ctx, t, p, false, true).Status == StatusOK {
			return p
		}
	}
	return ""
}

func (e *Env) pathAdvice(p string) string {
	dir := e.dirOf(p)
	if e.isWindows() {
		return "Add " + dir + " to your PATH first"
	}
	if e.Home != "" && strings.HasPrefix(dir, e.Home+"/") {
		dir = "$HOME" + dir[len(e.Home):]
	}
	return `export PATH="` + dir + `:$PATH"`
}
