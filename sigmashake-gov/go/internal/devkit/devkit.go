package devkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

type ResultStatus string

const (
	StatusOK          ResultStatus = "ok"
	StatusExternal    ResultStatus = "external"
	StatusInstalled   ResultStatus = "installed"
	StatusSkipped     ResultStatus = "skipped"
	StatusFailed      ResultStatus = "failed"
	StatusGuided      ResultStatus = "guided"
	StatusUnavailable ResultStatus = "unavailable"
	StatusRefused     ResultStatus = "refused"
	StatusAdopted     ResultStatus = "adopted"
	StatusDeferred    ResultStatus = "deferred"
)

const (
	NextStepRefused = "Use the standalone ssg build. App store builds cannot install the devkit."
	NextStepInstall = "ssg devkit install"
	NextStepBusy    = "Another ssg devkit run is active. Wait for it to end. Then run the command again."
)

func installStep(id string) string { return "ssg devkit install --only " + id }

type Runner interface {
	Run(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error)
}

var execWaitDelay = 10 * time.Second

type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	winhide.Hide(cmd)
	cmd.Dir = dir
	cmd.WaitDelay = execWaitDelay
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	out, err := cmd.CombinedOutput()
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		err = nil
	}
	return out, err
}

type ReleaseAsset struct {
	Version   string
	Name      string
	Path      string
	SHA256    string
	Checksums []byte
}

type ReleaseVerifier interface {
	VerifyRelease(ctx context.Context, a ReleaseAsset) error
}

type Options struct {
	Only            []string
	catalog         []Tool
	Root            string
	BinDir          string
	Runner          Runner
	GOOS            string
	GOARCH          string
	Progress        io.Writer
	ReleaseVerifier ReleaseVerifier
	SSGVersion      string
	BrowsersDir     string
	HTTP            *http.Client
	LookPath        func(string) (string, error)
	BaseURLs        map[string]string
	MaxBytes        int64
	Timeout         time.Duration
	DryRun          bool
	InstallAllowed  bool
	Services        bool

	Home        string
	Uid         int
	ServicesDir string
	HealthWait  time.Duration
	PortBusy    func(port int) bool
	Healthy     func(ctx context.Context, url string) bool

	Guard func(ctx context.Context, toolID string) bool
}

type Result struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	Status   ResultStatus `json:"status"`
	Source   string       `json:"source,omitempty"`
	Version  string       `json:"version,omitempty"`
	Path     string       `json:"path,omitempty"`
	NextStep string       `json:"next_step,omitempty"`
	Note     string       `json:"note,omitempty"`
	Error    string       `json:"error,omitempty"`
	Unit     string       `json:"unit,omitempty"`
	Stop     string       `json:"stop,omitempty"`
}

type Action string

const (
	ActionNone    Action = "none"
	ActionInstall Action = "install"
	ActionGuide   Action = "guide"
)

type Detection struct {
	Found   bool   `json:"found"`
	Usable  bool   `json:"usable"`
	Source  string `json:"source,omitempty"`
	Version string `json:"version,omitempty"`
	Path    string `json:"path,omitempty"`
	Note    string `json:"note,omitempty"`
}

func (d Detection) Managed() bool {
	return d.Found && d.Path != "" && d.Source == sourceDevkit
}

type Step struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Method   Method    `json:"method"`
	Detected Detection `json:"detected"`
	Action   Action    `json:"action"`
}

type kit struct {
	o     Options
	tools []Tool
	wrote []string
}

func applyDefaults(o *Options) error {
	if err := pathDefaults(o); err != nil {
		return err
	}
	runtimeDefaults(o)
	return nil
}

func pathDefaults(o *Options) error {
	if o.Root == "" {
		o.Root = config.Path("devkit")
	}
	root, err := filepath.Abs(o.Root)
	if err != nil {
		return err
	}
	o.Root = root
	if o.BinDir == "" {
		o.BinDir = filepath.Join(o.Root, "bin")
	}
	o.BinDir, err = filepath.Abs(o.BinDir)
	return err
}

func runtimeDefaults(o *Options) {
	if o.HTTP == nil {
		o.HTTP = &http.Client{}
	}
	if o.Runner == nil {
		o.Runner = ExecRunner{}
	}
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.GOOS == "" {
		o.GOOS = runtime.GOOS
	}
	if o.GOARCH == "" {
		o.GOARCH = runtime.GOARCH
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = 1 << 30
	}
	if o.Timeout <= 0 {
		o.Timeout = 10 * time.Minute
	}
	if o.Progress == nil {
		o.Progress = io.Discard
	}
	serviceDefaults(o)
}

func newKit(opts Options) (*kit, error) {
	o := opts
	if err := applyDefaults(&o); err != nil {
		return nil, err
	}
	tools := o.catalog
	if tools == nil {
		tools = catalog
		if o.Services {
			tools = append(Catalog(), serviceCatalog...)
		}
	}
	k := &kit{o: o, tools: tools}
	for _, id := range o.Only {
		if _, ok := k.tool(id); !ok {
			return nil, fmt.Errorf("devkit: unknown tool id %q", id)
		}
	}
	return k, nil
}

func (k *kit) tool(id string) (Tool, bool) {
	for _, t := range k.tools {
		if t.ID == id {
			return t, true
		}
	}
	return Tool{}, false
}

func (k *kit) selected() []Tool {
	if len(k.o.Only) == 0 {
		return k.tools
	}
	want := map[string]bool{}
	for _, id := range k.o.Only {
		want[id] = true
	}
	var out []Tool
	for _, t := range k.tools {
		if want[t.ID] {
			out = append(out, t)
		}
	}
	return out
}

func (k *kit) say(format string, a ...any) {
	fmt.Fprintf(k.o.Progress, "devkit: "+format+"\n", a...)
}

func Plan(ctx context.Context, opts Options) ([]Step, error) {
	k, err := newKit(opts)
	if err != nil {
		return nil, err
	}
	return k.plan(ctx), nil
}

func (k *kit) plan(ctx context.Context) []Step {
	st := k.loadState()
	var steps []Step
	for _, t := range k.selected() {
		d := k.detect(ctx, t, st)
		a := ActionNone
		switch {
		case t.Method == MethodGuided:
			a = ActionGuide
		case !d.Usable:
			a = ActionInstall
		}
		steps = append(steps, Step{ID: t.ID, Name: t.Name, Method: t.Method, Detected: d, Action: a})
	}
	return steps
}

func Status(ctx context.Context, opts Options) ([]Result, error) {
	k, err := newKit(opts)
	if err != nil {
		return nil, err
	}
	var out []Result
	for _, s := range k.plan(ctx) {
		t, _ := k.tool(s.ID)
		r := k.detectedResult(t, s)
		if r.Status == StatusSkipped {
			r.NextStep = installStep(r.ID)
		}
		out = append(out, r)
	}
	return out, nil
}

func Apply(ctx context.Context, opts Options, plan []Step) ([]Result, error) {
	k, err := newKit(opts)
	if err != nil {
		return nil, err
	}
	if !k.o.InstallAllowed {
		return k.allResults(StatusRefused, "", NextStepRefused), nil
	}
	if !k.o.DryRun {
		release, err := k.lock()
		if errors.Is(err, errLocked) {
			return k.allResults(StatusFailed, err.Error(), NextStepBusy), nil
		}
		if err != nil {
			return nil, err
		}
		defer release()
	}
	out := k.runSteps(ctx, plan)
	if !k.o.DryRun {
		if err := k.saveState(out); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (k *kit) allResults(status ResultStatus, errText, next string) []Result {
	var out []Result
	for _, t := range k.selected() {
		out = append(out, Result{ID: t.ID, Name: t.Name, Status: status, Error: errText, NextStep: next})
	}
	return out
}

func (k *kit) runSteps(ctx context.Context, plan []Step) []Result {
	byID := map[string]Step{}
	for _, s := range plan {
		byID[s.ID] = s
	}
	var out []Result
	for _, t := range k.selected() {
		s, ok := byID[t.ID]
		if !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			out = append(out, Result{ID: t.ID, Name: t.Name, Status: StatusFailed, Error: err.Error(), NextStep: installStep(t.ID)})
			continue
		}
		r := k.step(ctx, t, s)
		k.say("%s: %s", r.ID, r.Status)
		out = append(out, r)
	}
	return out
}

func (k *kit) step(ctx context.Context, t Tool, s Step) Result {
	switch {
	case s.Action == ActionGuide:
		return k.guided(t)
	case s.Action == ActionNone:
		return k.detectedResult(t, s)
	case k.o.DryRun:
		return Result{ID: t.ID, Name: t.Name, Status: StatusSkipped, Note: "dry run: would install", NextStep: installStep(t.ID)}
	}
	r := k.install(ctx, t)
	r.ID, r.Name = t.ID, t.Name
	k.annotateService(t, &r)
	if r.Status == StatusFailed && r.NextStep == NextStepInstall {
		r.NextStep = installStep(t.ID)
	}
	return r
}

func (k *kit) install(ctx context.Context, t Tool) Result {
	switch t.Method {
	case MethodArchive:
		return k.installArchive(ctx, t)
	case MethodNPM:
		return k.installNPM(ctx, t)
	case MethodBrowser:
		return k.installChromium(ctx, t)
	case MethodMCP:
		return k.mcpResult(t)
	case MethodClaudePlugin:
		return k.installPlugin(ctx, t)
	case MethodRelease:
		return k.installRelease(ctx, t)
	case MethodService:
		return k.installService(ctx, t)
	}
	return failed(errors.New("unknown install method "+string(t.Method)), "")
}

func (k *kit) detectedResult(t Tool, s Step) Result {
	r := Result{ID: t.ID, Name: t.Name, Version: s.Detected.Version, Path: s.Detected.Path, Source: s.Detected.Source}
	switch {
	case t.Method == MethodService:
		return k.serviceDetectedResult(t, s)
	case t.Method == MethodGuided:
		return k.guided(t)
	case t.Method == MethodMCP:
		return k.mcpResult(t)
	case s.Detected.Usable && s.Detected.Source == sourceExternal:
		r.Status = StatusExternal
	case s.Detected.Usable:
		r.Status = StatusOK
	default:
		r.Status = StatusSkipped
		r.Source = ""
	}
	return r
}

func failed(err error, next string) Result {
	var fe *foreignFileError
	switch {
	case errors.As(err, &fe):
		next = fe.nextStep()
	case next == "":
		next = NextStepInstall
	}
	return Result{Status: StatusFailed, Error: err.Error(), NextStep: next}
}

type state struct {
	Schema     int               `json:"schema"`
	UpdatedAt  string            `json:"updated_at"`
	SSGVersion string            `json:"ssg_version,omitempty"`
	Tools      map[string]Result `json:"tools"`
	Files      []string          `json:"files,omitempty"`
}

func (k *kit) statePath() string { return filepath.Join(k.o.Root, "state.json") }

func (k *kit) loadState() state {
	empty := state{Schema: 1, Tools: map[string]Result{}}
	b, err := os.ReadFile(k.statePath())
	if err != nil {
		return empty
	}
	var got state
	if json.Unmarshal(b, &got) != nil || got.Tools == nil {
		return empty
	}
	return got
}

func (k *kit) saveState(results []Result) error {
	st := k.loadState()
	for _, r := range results {
		st.Tools[r.ID] = r
	}
	st.Schema = 1
	st.Files = mergeFiles(st.Files, k.wrote)
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	st.SSGVersion = k.o.SSGVersion
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(k.o.Root, 0o700); err != nil {
		return err
	}
	return allowrule.WriteFileAtomic(k.statePath(), append(b, '\n'), 0o600)
}
