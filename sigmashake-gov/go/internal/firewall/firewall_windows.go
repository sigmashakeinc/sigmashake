//go:build windows

package firewall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

var isElevatedFn = func() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

func elevationRequiredErr() error {
	return fmt.Errorf("%w - re-run from an elevated (Administrator) terminal", ErrNeedsElevation)
}

func netshPath() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32", "netsh.exe")
}

func (c *Controller) windowsDetectBackend() (Backend, string, error) {
	path := netshPath()
	if _, err := os.Stat(path); err != nil {
		return "", "", fmt.Errorf("%w: netsh.exe not found at %s: %v", ErrNoBackend, path, err)
	}
	return BackendNetsh, path, nil
}

func (c *Controller) osDetectBackend() (Backend, error) {
	backend, _, err := c.windowsDetectBackend()
	return backend, err
}

func (c *Controller) osProbePlatform() probePlatform {
	return probePlatform{
		Candidates:      []probeCandidate{{Name: "netsh", Lookup: netshPath()}},
		PrivilegeNeeded: PrivilegeAdministrator,
		HavePrivilege:   isElevatedFn(),
		How: []string{
			"Re-run from an elevated (Administrator) terminal: ssg firewall status",
			"Run the ssg daemon as a Windows service under an Administrator/LocalSystem account to let the dashboard manage rules",
		},
		InstallFix: "netsh.exe ships with Windows at " + netshPath() + " — its absence means a damaged or non-standard Windows image",
	}
}

func (c *Controller) winExec(ctx context.Context, path string, args []string) (Result, error) {
	res := Result{Backend: BackendNetsh, Argv: append([]string{}, args...)}
	stdout, stderr, code, err := c.runner()(ctx, path, args...)
	res.Stdout, res.Stderr = stdout, stderr
	if err != nil {
		return res, fmt.Errorf("%w: could not launch netsh: %v", ErrBackendFailed, err)
	}
	combined := strings.ToLower(stdout + "\n" + stderr)
	if strings.Contains(combined, "requires elevation") {
		return res, fmt.Errorf("%w: netsh reported %q", ErrNeedsElevation, strings.TrimSpace(stdout+stderr))
	}
	if strings.Contains(combined, "no rules match the specified criteria") {
		return res, fmt.Errorf("%w: %s", ErrRuleNotFound, strings.TrimSpace(stdout+stderr))
	}
	if code != 0 {
		return res, fmt.Errorf("%w: netsh exited %d: %s", ErrBackendFailed, code, strings.TrimSpace(stdout+stderr))
	}
	return res, nil
}

var windowsProfileStateRe = lazyRe(`(?im)^\s*State\s+(ON|OFF)\s*$`)

func parseNetshAllProfilesState(stdout string) (bool, error) {
	matches := windowsProfileStateRe().FindAllStringSubmatch(stdout, -1)
	if len(matches) == 0 {
		return false, fmt.Errorf("%w: could not parse any profile state line from netsh output (non-English locale?): %s", ErrBackendFailed, strings.TrimSpace(stdout))
	}
	for _, m := range matches {
		if !strings.EqualFold(m[1], "ON") {
			return false, nil
		}
	}
	return true, nil
}

func (c *Controller) osStatus(ctx context.Context) (StatusResult, error) {
	_, path, err := c.windowsDetectBackend()
	if err != nil {
		return StatusResult{}, err
	}
	res, err := c.winExec(ctx, path, []string{"advfirewall", "show", "allprofiles", "state"})
	if err != nil {
		return StatusResult{}, err
	}
	enabled, err := parseNetshAllProfilesState(res.Stdout)
	if err != nil {
		return StatusResult{}, err
	}
	return StatusResult{Backend: BackendNetsh, Enabled: enabled, Summary: strings.TrimSpace(res.Stdout)}, nil
}

func (c *Controller) osEnable(ctx context.Context) (Result, error) {
	if !isElevatedFn() {
		return Result{}, elevationRequiredErr()
	}
	_, path, err := c.windowsDetectBackend()
	if err != nil {
		return Result{}, err
	}
	return c.winExec(ctx, path, []string{"advfirewall", "set", "allprofiles", "state", "on"})
}

func (c *Controller) osDisable(ctx context.Context) (Result, error) {
	if !isElevatedFn() {
		return Result{}, elevationRequiredErr()
	}
	_, path, err := c.windowsDetectBackend()
	if err != nil {
		return Result{}, err
	}
	return c.winExec(ctx, path, []string{"advfirewall", "set", "allprofiles", "state", "off"})
}

func windowsRuleName(r Rule) (string, error) {
	name := fmt.Sprintf("ssg-fw-%d-%s", r.Port, r.Proto)
	if r.From != "" {
		sum := sha256.Sum256([]byte(canonicalCIDR(r.From)))
		name += "-" + hex.EncodeToString(sum[:])[:8]
	}
	if !commentPattern().MatchString(name) {
		return "", fmt.Errorf("%w: generated rule name %q failed validation", ErrInvalidRule, name)
	}
	return name, nil
}

func (c *Controller) osApply(ctx context.Context, r Rule, d Decision) (Result, error) {
	if err := r.Validate(); err != nil {
		return Result{}, err
	}
	if !isElevatedFn() {
		return Result{}, elevationRequiredErr()
	}
	_, path, err := c.windowsDetectBackend()
	if err != nil {
		return Result{}, err
	}
	name, err := windowsRuleName(r)
	if err != nil {
		return Result{}, err
	}
	action := "allow"
	if d == DecisionDeny {
		action = "block"
	}
	args := []string{
		"advfirewall", "firewall", "add", "rule",
		"name=" + name,
		"dir=in",
		"action=" + action,
		"protocol=" + strings.ToUpper(string(r.Proto)),
		"localport=" + strconv.Itoa(r.Port),
	}
	if r.From != "" {
		args = append(args, "remoteip="+canonicalCIDR(r.From))
	}
	args = append(args, "profile=any")
	return c.winExec(ctx, path, args)
}

func (c *Controller) osDelete(ctx context.Context, r Rule) (Result, error) {
	if err := r.Validate(); err != nil {
		return Result{}, err
	}
	if !isElevatedFn() {
		return Result{}, elevationRequiredErr()
	}
	_, path, err := c.windowsDetectBackend()
	if err != nil {
		return Result{}, err
	}
	name, err := windowsRuleName(r)
	if err != nil {
		return Result{}, err
	}
	args := []string{
		"advfirewall", "firewall", "delete", "rule",
		"name=" + name,
		"protocol=" + strings.ToUpper(string(r.Proto)),
		"localport=" + strconv.Itoa(r.Port),
	}
	return c.winExec(ctx, path, args)
}
