package resourceguard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

type Capabilities struct {
	CgroupControllers []string
	NumCPU            int
	HasSystemdRun     bool
	HasTaskset        bool
}

func (c Capabilities) hasCPUAndMemory() bool {
	cpu, mem := false, false
	for _, ctrl := range c.CgroupControllers {
		if ctrl == "cpu" {
			cpu = true
		}
		if ctrl == "memory" {
			mem = true
		}
	}
	return cpu && mem
}

func DetectCapabilities() Capabilities {
	cap := Capabilities{NumCPU: runtime.NumCPU()}

	if _, err := exec.LookPath("systemd-run"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "systemd-run",
			"--user", "--scope", "--quiet", "true")
		winhide.Hide(cmd)
		if cmd.Run() == nil {
			cap.HasSystemdRun = true
		}
		cap.CgroupControllers = readCgroupControllers()
	}

	if _, err := exec.LookPath("taskset"); err == nil {
		cap.HasTaskset = true
	}

	return cap
}

func readCgroupControllers() []string {
	uid := os.Getuid()
	path := fmt.Sprintf("/sys/fs/cgroup/user.slice/user-%d.slice/user@%d.service/cgroup.controllers", uid, uid)
	data, err := os.ReadFile(path)
	if err != nil {
		data, err = os.ReadFile("/proc/self/cgroup")
		if err != nil {
			return nil
		}
		return nil
	}
	return strings.Fields(strings.TrimSpace(string(data)))
}

type LaunchPlan struct {
	Mechanism string
	Enforced  bool
	Args      []string
	Notes     []string
}

func (p LaunchPlan) Wrap(cmd []string) []string {
	if len(p.Args) == 0 {
		return cmd
	}
	out := make([]string, 0, len(p.Args)+len(cmd))
	out = append(out, p.Args...)
	out = append(out, cmd...)
	return out
}

func planSystemdScope(cfg Config) LaunchPlan {
	args := []string{
		"systemd-run", "--user", "--scope", "--quiet",
		"-p", "CPUQuota=" + strconv.Itoa(cfg.CPUQuotaPercent) + "%",
	}
	if cfg.MemoryHighMB > 0 {
		args = append(args, "-p", "MemoryHigh="+strconv.Itoa(cfg.MemoryHighMB)+"M")
	}
	if cfg.MemoryMaxMB > 0 {
		args = append(args, "-p", "MemoryMax="+strconv.Itoa(cfg.MemoryMaxMB)+"M")
	}
	return LaunchPlan{
		Mechanism: "systemd-scope",
		Enforced:  true,
		Args:      args,
		Notes: []string{
			"unprivileged cgroup-enforced ceiling on the spawned process tree (Linux, delegated controllers)",
		},
	}
}

func planTaskset(cfg Config, numCPU int) LaunchPlan {
	n := cfg.CPUQuotaPercent / 100
	if n < 1 {
		n = 1
	}
	if n > numCPU {
		n = numCPU
	}
	lo := numCPU - n
	hi := numCPU - 1
	if lo < 0 {
		lo = 0
	}
	cpuset := strconv.Itoa(lo) + "-" + strconv.Itoa(hi)
	args := []string{
		"taskset", "-c", cpuset,
		"nice", "-n", strconv.Itoa(cfg.NiceLevel),
	}
	return LaunchPlan{
		Mechanism: "taskset",
		Enforced:  false,
		Args:      args,
		Notes: []string{
			"soft taskset/nice bound (no cgroup ceiling); affinity confined to CPUs " + cpuset,
		},
	}
}

func Plan(cfg Config, probe Capabilities) LaunchPlan {
	if !cfg.Enabled {
		return LaunchPlan{
			Mechanism: "disabled",
			Enforced:  false,
			Args:      nil,
			Notes:     []string{"resource-guard is disabled (enabled=false); spawned trees run ungated"},
		}
	}

	numCPU := probe.NumCPU
	if numCPU < 1 {
		numCPU = runtime.NumCPU()
	}

	if probe.HasSystemdRun && probe.hasCPUAndMemory() {
		return planSystemdScope(cfg)
	}

	if probe.HasTaskset {
		return planTaskset(cfg, numCPU)
	}

	return LaunchPlan{
		Mechanism: "nice-only",
		Enforced:  false,
		Args:      []string{"nice", "-n", strconv.Itoa(cfg.NiceLevel)},
		Notes: []string{
			"degraded: taskset and systemd-run unavailable; only nice priority applied (soft, no CPU affinity)",
		},
	}
}
