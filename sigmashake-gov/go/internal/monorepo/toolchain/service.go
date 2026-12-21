package toolchain

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/svcunit"
)

const windowsRunKey = svcunit.WindowsRunKey

func serviceName(id string) string { return svcunit.Name(id) }

func launchdLabel(id string) string { return svcunit.Label(id) }

type servicePlan struct{ svcunit.Plan }

func (p servicePlan) show() string { return p.Show() }

func (e *Env) servicePlanFor(t Tool, exe string) (servicePlan, error) {
	p, err := svcunit.PlanFor(svcunit.Spec{
		GOOS: e.GOOS, ID: t.ID, Exe: exe, Args: t.Service.Args,
		Home: e.Home, Uid: e.Uid, PathEnv: e.servicePath(),
	})
	return servicePlan{p}, err
}

func (e *Env) servicePath() string {
	var dirs []string
	seen := map[string]bool{}
	for _, d := range append(e.commonDirs(), "/usr/local/bin", "/usr/bin", "/bin") {
		if !seen[d] {
			seen[d] = true
			dirs = append(dirs, d)
		}
	}
	return strings.Join(dirs, ":")
}

func systemdQuote(s string) string { return svcunit.SystemdQuote(s) }

func systemdUnit(id, exe string, args []string, pathEnv string) string {
	return svcunit.SystemdUnit(id, exe, args, pathEnv, "")
}

func xmlEsc(s string) string { return svcunit.XMLEsc(s) }

func launchdPlist(id, exe string, args []string, home, pathEnv, logPath string) string {
	return svcunit.LaunchdPlist(id, exe, args, home, pathEnv, logPath, "")
}

func windowsRunData(exe string, args []string) string { return svcunit.WindowsRunData(exe, args) }

func windowsRegAdd(name, data string) []string { return svcunit.WindowsRegAdd(name, data) }

func windowsStart(exe string, args []string) []string { return svcunit.WindowsStart(exe, args) }

func (e *Env) serviceStep(t Tool, planned map[string]bool) Step {
	st := Step{ID: "service:" + t.ID, Tool: t.ID, Kind: "service", Title: "Start the " + t.ID + " service"}
	if planned[t.ID] {
		st.Needs = []string{t.ID}
	}
	st.Hint = t.Bin + " " + strings.Join(t.Service.Args, " ")
	exe, _, found := e.resolve(t.Bin)
	if !found {
		exe = t.Bin
	}
	plan, err := e.servicePlanFor(t, exe)
	if err != nil {
		st.Manual = "start the service by hand: " + t.Bin + " " + strings.Join(t.Service.Args, " ")
		return st
	}
	st.Actions = []Action{{
		Show: plan.show(),
		Fn:   func(ctx context.Context) error { return e.registerService(ctx, t) },
	}}
	return st
}

func (e *Env) registerService(ctx context.Context, t Tool) error {
	exe, _, ok := e.resolve(t.Bin)
	if !ok {
		return fmt.Errorf("%s is not installed", t.Bin)
	}
	plan, err := e.servicePlanFor(t, exe)
	if err != nil {
		return err
	}
	if e.ownedByDevkit(ctx, plan) {
		e.logf("  keep the %s unit: ssg devkit manages it\n", serviceName(t.ID))
		return nil
	}
	if plan.File != "" {
		if err := e.writeServiceFile(filepath.FromSlash(plan.File), plan.Content); err != nil {
			return err
		}
	}
	skipReg := plan.RegName != "" && e.regSame(ctx, plan.RegName, plan.RegData)
	return svcunit.RunCmds(ctx, e.Runner.Run, plan.Plan, skipReg)
}

func (e *Env) ownedByDevkit(ctx context.Context, plan servicePlan) bool {
	if plan.File != "" {
		b, err := os.ReadFile(filepath.FromSlash(plan.File))
		return err == nil && strings.Contains(string(b), svcunit.Marker)
	}
	if plan.RegName == "" {
		return false
	}
	out, err := e.Runner.Run(ctx, svcunit.WindowsRegQuery(plan.RegName))
	return err == nil && regDataUnderServices(out, e.Home)
}

func regDataUnderServices(out, home string) bool {
	norm := func(s string) string { return strings.ToLower(strings.ReplaceAll(s, `\`, "/")) }
	dir := norm(filepath.Join(home, ".sigmashake", "services")) + "/"
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, "REG_SZ"); i >= 0 && strings.Contains(norm(line[i:]), dir) {
			return true
		}
	}
	return false
}

func (e *Env) writeServiceFile(file, content string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if old, err := os.ReadFile(file); err == nil {
		if string(old) == content || strings.Contains(string(old), svcunit.Marker) {
			return nil
		}
		bak := file + ".bak"
		if err := os.WriteFile(bak, old, 0o644); err != nil {
			return err
		}
		e.logf("  replace %s (the old file is saved as %s)\n", file, bak)
	}
	return os.WriteFile(file, []byte(content), 0o644)
}

func (e *Env) regSame(ctx context.Context, name, data string) bool {
	out, err := e.Runner.Run(ctx, []string{"reg", "query", windowsRunKey, "/v", name})
	out = strings.TrimSpace(out)
	if err != nil || out == "" {
		return false
	}
	if regDataUnderServices(out, e.Home) {
		return true
	}
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, "REG_SZ"); i >= 0 && strings.TrimSpace(line[i+len("REG_SZ"):]) == data {
			return true
		}
	}
	last := out[strings.LastIndex(out, "\n")+1:]
	e.logf("  replace the Run value %s (old: %s)\n", name, strings.TrimSpace(last))
	return false
}

func (e *Env) logf(format string, args ...any) {
	if e.log != nil {
		fmt.Fprintf(e.log, format, args...)
	}
}

func tail(out string) string { return svcunit.Tail(out) }

func (e *Env) waitHealthy(ctx context.Context, url string) bool {
	return svcunit.WaitHealthy(ctx, e.Health, url, e.HealthWait)
}
