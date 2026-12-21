package toolchain

import (
	"context"
	"sort"
	"strings"
)

type Action struct {
	Show     string
	Argv     []string
	Fn       func(ctx context.Context) error
	Requires []string
}

type Step struct {
	ID      string
	Tool    string
	Kind    string
	Title   string
	Needs   []string
	Actions []Action
	Manual  string
	Hint    string
}

type StepInfo struct {
	ID       string   `json:"id"`
	Tool     string   `json:"tool"`
	Kind     string   `json:"kind"`
	Title    string   `json:"title"`
	Needs    []string `json:"needs,omitempty"`
	Commands []string `json:"commands,omitempty"`
	Manual   string   `json:"manual,omitempty"`
}

func (s Step) Info() StepInfo {
	in := StepInfo{ID: s.ID, Tool: s.Tool, Kind: s.Kind, Title: s.Title, Needs: s.Needs, Manual: s.Manual}
	for _, a := range s.Actions {
		in.Commands = append(in.Commands, a.Show)
	}
	return in
}

func (s Step) Runnable() bool { return s.Manual == "" && len(s.Actions) > 0 }

func (e *Env) buildPlan(ctx context.Context, tools []ToolStatus, svcs []ServiceStatus) []Step {
	byID := map[string]ToolStatus{}
	planned := map[string]bool{}
	for _, ts := range tools {
		byID[ts.ID] = ts
		if !ts.OK() && ts.Shadowed == "" {
			planned[ts.ID] = true
		}
	}
	var steps []Step
	for _, t := range Tools() {
		if planned[t.ID] {
			steps = append(steps, e.installStep(ctx, t, planned))
		}
	}
	steps = sortSteps(steps)
	return append(steps, e.planServiceSteps(byID, planned, svcs)...)
}

func (e *Env) planServiceSteps(byID map[string]ToolStatus, planned map[string]bool, svcs []ServiceStatus) []Step {
	healthy := map[string]bool{}
	for _, sv := range svcs {
		healthy[sv.Tool] = sv.Healthy
	}
	var steps []Step
	for _, t := range Tools() {
		if t.Service == nil || healthy[t.ID] {
			continue
		}
		if ts, ok := byID[t.ID]; !ok || !ts.Required {
			continue
		}
		steps = append(steps, e.serviceStep(t, planned))
	}
	return steps
}

func sortSteps(steps []Step) []Step {
	index := map[string]int{}
	for i, s := range steps {
		index[s.Tool] = i
	}
	done := map[string]bool{}
	out := make([]Step, 0, len(steps))
	var visit func(i int)
	visit = func(i int) {
		s := steps[i]
		if done[s.ID] {
			return
		}
		done[s.ID] = true
		needs := append([]string(nil), s.Needs...)
		sort.Strings(needs)
		for _, n := range needs {
			if j, ok := index[n]; ok {
				visit(j)
			}
		}
		out = append(out, s)
	}
	for i := range steps {
		visit(i)
	}
	return out
}

func (e *Env) installStep(ctx context.Context, t Tool, planned map[string]bool) Step {
	st := Step{ID: "install:" + t.ID, Tool: t.ID, Kind: "install", Title: "Install " + t.ID}
	for _, n := range t.Needs {
		if planned[n] {
			st.Needs = append(st.Needs, n)
		}
	}
	if t.ID == "ssg" {
		st.Manual = "ssg is not installed. Run: npm install -g @sigmashake/ssg"
		return st
	}
	acts, manual := e.strategies(ctx, t)
	st.Hint = manual
	for _, a := range acts {
		if e.planSatisfiable(a, planned) {
			st.Actions = append(st.Actions, a)
		}
	}
	if len(st.Actions) == 0 {
		st.Manual = e.planManual(t.ID, manual, acts, planned)
	}
	return st
}

func (e *Env) planSatisfiable(a Action, planned map[string]bool) bool {
	for _, r := range a.Requires {
		if !e.have(r) && !planned[r] {
			return false
		}
	}
	return true
}

func (e *Env) planManual(id, manual string, acts []Action, planned map[string]bool) string {
	if manual == "" && len(acts) > 0 {
		manual = e.manualForMissing(acts[0], planned)
	}
	if manual == "" {
		manual = "install " + id + " by hand"
	}
	return manual
}

func (e *Env) manualForMissing(a Action, planned map[string]bool) string {
	var missing []string
	for _, r := range a.Requires {
		if !e.have(r) && !planned[r] {
			missing = append(missing, r)
		}
	}
	if e.GOOS == "linux" {
		return e.distroInstall(missing...)
	}
	return "install " + strings.Join(missing, ", ") + " first"
}

func (e *Env) distroInstall(pkgs ...string) string {
	list := strings.Join(pkgs, " ")
	mgr := e.planManagerFromOS()
	if mgr == "" {
		mgr = e.planManagerFromPath()
	}
	if prefix, ok := planInstallPrefix[mgr]; ok {
		return prefix + list
	}
	return "install " + list + " with your package manager"
}

var planInstallPrefix = map[string]string{
	"apt-get": "sudo apt-get install -y ",
	"dnf":     "sudo dnf install -y ",
	"pacman":  "sudo pacman -S --noconfirm ",
	"zypper":  "sudo zypper install -y ",
}

func (e *Env) planManagerFromOS() string {
	data, err := e.ReadFile("/etc/os-release")
	if err != nil {
		return ""
	}
	for _, id := range osReleaseIDs(string(data)) {
		if mgr := managerForID(id); mgr != "" {
			return mgr
		}
	}
	return ""
}

func (e *Env) planManagerFromPath() string {
	for _, m := range []string{"apt-get", "dnf", "pacman", "zypper"} {
		if _, err := e.LookPath(m); err == nil {
			return m
		}
	}
	return ""
}

func managerForID(id string) string {
	switch id {
	case "debian", "ubuntu", "linuxmint", "pop", "raspbian":
		return "apt-get"
	case "fedora", "rhel", "centos", "rocky", "almalinux", "amzn":
		return "dnf"
	case "arch", "manjaro", "endeavouros":
		return "pacman"
	case "opensuse", "opensuse-leap", "opensuse-tumbleweed", "suse", "sles":
		return "zypper"
	}
	return ""
}

func osReleaseIDs(text string) []string {
	var ids []string
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || (k != "ID" && k != "ID_LIKE") {
			continue
		}
		v = strings.Trim(v, `"'`)
		ids = append(ids, strings.Fields(strings.ToLower(v))...)
	}
	return ids
}
