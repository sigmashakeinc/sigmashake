package firewall

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

var (
	ErrUnsupportedOS  = errors.New("firewall: control is only supported on Linux, macOS, and Windows")
	ErrNoBackend      = errors.New("firewall: no supported backend found for this OS")
	ErrNeedsRoot      = errors.New("firewall: this change requires root privileges")
	ErrNeedsElevation = errors.New("firewall: this change requires Administrator elevation")
	ErrInvalidRule    = errors.New("firewall: invalid rule")
	ErrRuleNotFound   = errors.New("firewall: no matching rule found to delete")
	ErrBackendFailed  = errors.New("firewall: backend command failed")
)

type Backend string

const (
	BackendUFW      Backend = "ufw"
	BackendNFT      Backend = "nft"
	BackendNetsh    Backend = "netsh"
	BackendDarwinFW Backend = "pf+socketfilterfw"
)

type Proto string

const (
	ProtoTCP Proto = "tcp"
	ProtoUDP Proto = "udp"
)

var commentPattern = lazyRe(`^[A-Za-z0-9 _.-]{0,64}$`)

type Rule struct {
	Port    int
	Proto   Proto
	From    string
	Comment string
}

func (r Rule) Validate() error {
	if r.Port < 1 || r.Port > 65535 {
		return fmt.Errorf("%w: port %d is out of range 1-65535", ErrInvalidRule, r.Port)
	}
	if r.Proto != ProtoTCP && r.Proto != ProtoUDP {
		return fmt.Errorf("%w: proto must be %q or %q, got %q", ErrInvalidRule, ProtoTCP, ProtoUDP, r.Proto)
	}
	if r.From != "" {
		if _, err := netip.ParsePrefix(r.From); err != nil {
			return fmt.Errorf("%w: from-CIDR %q is invalid: %v", ErrInvalidRule, r.From, err)
		}
	}
	if !commentPattern().MatchString(r.Comment) {
		return fmt.Errorf("%w: comment must match the allowed charset", ErrInvalidRule)
	}
	return nil
}

func canonicalCIDR(cidr string) string {
	p, err := netip.ParsePrefix(cidr)
	if err != nil {
		return cidr
	}
	return p.Masked().String()
}

type Runner func(ctx context.Context, name string, args ...string) (stdout, stderr string, exitCode int, err error)

func DefaultRunner(ctx context.Context, name string, args ...string) (stdout, stderr string, exitCode int, err error) {
	cmd := exec.CommandContext(ctx, name, args...)
	winhide.Hide(cmd)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	runErr := cmd.Run()
	code := 0
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			return outBuf.String(), errBuf.String(), code, nil
		}
		return outBuf.String(), errBuf.String(), code, runErr
	}
	return outBuf.String(), errBuf.String(), code, nil
}

type RunnerStdin func(ctx context.Context, name, stdin string, args ...string) (stdout, stderr string, exitCode int, err error)

func DefaultRunnerStdin(ctx context.Context, name, stdin string, args ...string) (stdout, stderr string, exitCode int, err error) {
	cmd := exec.CommandContext(ctx, name, args...)
	winhide.Hide(cmd)
	cmd.Stdin = strings.NewReader(stdin)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	runErr := cmd.Run()
	code := 0
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			return outBuf.String(), errBuf.String(), code, nil
		}
		return outBuf.String(), errBuf.String(), code, runErr
	}
	return outBuf.String(), errBuf.String(), code, nil
}

type Controller struct {
	Runner   Runner
	LookPath func(file string) (string, error)

	RunnerStdin RunnerStdin

	ConfReader func(path string) ([]byte, error)
}

func New() *Controller {
	return &Controller{Runner: DefaultRunner, LookPath: exec.LookPath, RunnerStdin: DefaultRunnerStdin, ConfReader: os.ReadFile}
}

func (c *Controller) runner() Runner {
	if c.Runner != nil {
		return c.Runner
	}
	return DefaultRunner
}

func (c *Controller) lookPath() func(string) (string, error) {
	if c.LookPath != nil {
		return c.LookPath
	}
	return exec.LookPath
}

func (c *Controller) runnerStdin() RunnerStdin {
	if c.RunnerStdin != nil {
		return c.RunnerStdin
	}
	if c.Runner != nil {
		return runnerStdinNotConfigured
	}
	return DefaultRunnerStdin
}

func runnerStdinNotConfigured(_ context.Context, _, _ string, _ ...string) (string, string, int, error) {
	return "", "", 0, errors.New("firewall: RunnerStdin not configured on a Controller with a faked Runner — refusing to exec the real host")
}

func (c *Controller) confReader() func(string) ([]byte, error) {
	if c.ConfReader != nil {
		return c.ConfReader
	}
	if c.Runner != nil {
		return confReaderNotConfigured
	}
	return os.ReadFile
}

func confReaderNotConfigured(path string) ([]byte, error) {
	return nil, fmt.Errorf("firewall: ConfReader not configured on a Controller with a faked Runner — refusing to read real host state at %s", path)
}

func checkOS() error {
	switch runtime.GOOS {
	case "linux", "windows", "darwin":
		return nil
	default:
		return fmt.Errorf("%w (running on %s)", ErrUnsupportedOS, runtime.GOOS)
	}
}

func (c *Controller) DetectBackend() (Backend, error) {
	return c.osDetectBackend()
}

type Result struct {
	Backend Backend
	Argv    []string
	Stdout  string
	Stderr  string
}

type StatusResult struct {
	Backend Backend
	Enabled bool
	Summary string

	FallbackSource string
}

func (c *Controller) Status(ctx context.Context) (StatusResult, error) {
	return c.osStatus(ctx)
}

func (c *Controller) Enable(ctx context.Context) (Result, error) {
	return c.osEnable(ctx)
}

func (c *Controller) Disable(ctx context.Context) (Result, error) {
	return c.osDisable(ctx)
}

type Decision string

const (
	DecisionAllow Decision = "allow"
	DecisionDeny  Decision = "deny"
)

func (c *Controller) Allow(ctx context.Context, r Rule) (Result, error) {
	res, err := c.osApply(ctx, r, DecisionAllow)
	if err == nil {
		ledgerRecord(r, DecisionAllow)
	}
	return res, err
}

func (c *Controller) Deny(ctx context.Context, r Rule) (Result, error) {
	res, err := c.osApply(ctx, r, DecisionDeny)
	if err == nil {
		ledgerRecord(r, DecisionDeny)
	}
	return res, err
}

func (c *Controller) Delete(ctx context.Context, r Rule) (Result, error) {
	res, err := c.osDelete(ctx, r)
	if err == nil {
		ledgerForget(r)
	}
	return res, err
}
