package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/resourceguard"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

func newResourceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "resource",
		Short: "Resource guard — live pressure, ceiling launcher, and config",
		Long: "Inspect and control the resource guard that ceilings heavy process trees.\n\n" +
			"  ssg resource status [--json]         live pressure + mechanism + verdict\n" +
			"  ssg resource run [--timeout=N] <cmd> wrap + exec a command under the ceiling\n" +
			"  ssg resource get [--json]             read resource-guard.json\n" +
			"  ssg resource set <key> <value>        write one field and save",
	}
	cmd.AddCommand(newResourceStatusCmd())
	cmd.AddCommand(newResourceRunCmd())
	cmd.AddCommand(newResourceGetCmd())
	cmd.AddCommand(newResourceSetCmd())
	return cmd
}

func newResourceStatusCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show live resource pressure, launch mechanism, and admission verdict",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runResourceStatus(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

type resourceStatusEnvelope struct {
	Pressure resourceguard.Pressure `json:"pressure"`
	Config   resourceguard.Config   `json:"config"`
	Plan     planSummary            `json:"plan"`
	Verdict  resourceguard.Verdict  `json:"verdict"`
}

type planSummary struct {
	Mechanism string   `json:"mechanism"`
	Enforced  bool     `json:"enforced"`
	Args      []string `json:"args"`
	Notes     []string `json:"notes"`
}

func buildResourceStatusEnvelope() resourceStatusEnvelope {
	p := resourceguard.DefaultReader().Read()
	cfg, _ := resourceguard.Load()
	caps := resourceguard.DetectCapabilities()
	lp := resourceguard.Plan(cfg, caps)
	v := resourceguard.Decide(p, cfg)
	return resourceStatusEnvelope{
		Pressure: p,
		Config:   cfg,
		Plan: planSummary{
			Mechanism: lp.Mechanism,
			Enforced:  lp.Enforced,
			Args:      lp.Args,
			Notes:     lp.Notes,
		},
		Verdict: v,
	}
}

func runResourceStatus(jsonOut bool) error {
	env := buildResourceStatusEnvelope()

	if jsonOut {
		b, _ := json.MarshalIndent(env, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	p := env.Pressure
	cfg := env.Config
	lp := env.Plan
	v := env.Verdict

	fmt.Println("SSG Resource Guard — Live Status")
	fmt.Println()

	resourcePrintPressure(p, cfg)
	fmt.Println()

	mechanismLabel := mechanismDescription(lp.Mechanism, lp.Enforced)
	fmt.Printf("  Launch mechanism:    %s\n", mechanismLabel)
	for _, n := range lp.Notes {
		fmt.Printf("    %s\n", n)
	}
	fmt.Println()

	resourcePrintVerdict(cfg, v)
	if note := capLiftedNote(v); note != "" {
		fmt.Println(note)
	}
	return nil
}

func resourcePrintPressure(p resourceguard.Pressure, cfg resourceguard.Config) {
	fmt.Printf("  CPU PSI some avg10:  %.2f%%  (hot >= %.2f%%)\n", p.CPUSome10, cfg.CPUPsiHot)
	fmt.Printf("  Mem PSI some avg10:  %.2f%%  (hot >= %.2f%%)\n", p.MemSome10, cfg.MemPsiHot)
	fmt.Printf("  Load avg 1m:         %.2f\n", p.Load1)
	if p.MemTotalMB > 0 {
		fmt.Printf("  Memory available:    %d MB / %d MB\n", p.MemAvailMB, p.MemTotalMB)
	}
	if p.GPUUtil > 0 || p.GPUDrawW > 0 || p.GPUCapW > 0 {
		fmt.Printf("  GPU util:            %d%%  (hot >= %d%%)\n", p.GPUUtil, cfg.GPUHotUtil)
		fmt.Printf("  GPU draw:            %dW  (hot >= %dW)\n", p.GPUDrawW, cfg.GPUHotDrawW)
		fmt.Printf("  GPU power limit:     %dW  (observed; advisory read — resource-guard does not cap GPU draw)\n", p.GPUCapW)
	}
	if p.Degraded {
		fmt.Printf("  Sources:             %s (degraded — some sources unavailable)\n", p.Source)
		for _, n := range p.Notes {
			fmt.Printf("    note: %s\n", n)
		}
	} else {
		fmt.Printf("  Sources:             %s\n", p.Source)
	}
}

func resourcePrintVerdict(cfg resourceguard.Config, v resourceguard.Verdict) {
	if !cfg.Enabled {
		fmt.Println("  Admission verdict:   DISABLED (resource-guard is off)")
	} else if v.Action == "run" {
		fmt.Println("  Admission verdict:   RUN (system is calm)")
	} else {
		fmt.Println("  Admission verdict:   QUEUE (system is hot — heavy spawns are held)")
		for _, r := range v.HotReasons {
			fmt.Printf("    reason: %s\n", r)
		}
	}
}

func capLiftedNote(v resourceguard.Verdict) string {
	if !v.CapLifted {
		return ""
	}
	return fmt.Sprintf("  Note: GPU power limit is above the %dW envelope.", resourceguard.GPUCapArmedMaxW)
}

func mechanismDescription(mechanism string, enforced bool) string {
	switch mechanism {
	case "systemd-scope":
		return "cgroup-enforced ceiling (Linux, systemd-run --user --scope)"
	case "taskset":
		return "soft (taskset/nice — no cgroup ceiling; affinity + priority only)"
	case "nice-only":
		return "degraded (nice priority only — taskset and systemd-run unavailable)"
	case "disabled":
		return "disabled"
	default:
		if enforced {
			return mechanism + " (enforced)"
		}
		return mechanism + " (soft)"
	}
}

func newResourceRunCmd() *cobra.Command {
	var timeoutSec int
	cmd := &cobra.Command{
		Use:                "run [--timeout=N] [--] <cmd...>",
		Short:              "Exec a command under the resource-guard ceiling (queue-not-fail)",
		DisableFlagParsing: false,
		Args:               cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return runResourceRun(args, timeoutSec)
		},
	}
	cmd.Flags().IntVar(&timeoutSec, "timeout", 600,
		"maximum seconds to wait while hot before proceeding anyway (queue-not-fail)")
	return cmd
}

func runResourceRun(args []string, timeoutSec int) error {
	cfg, _ := resourceguard.Load()

	if !cfg.Enabled {
		return execDirect(args)
	}

	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
	firstWait := true

	for {
		p := resourceguard.DefaultReader().Read()
		v := resourceguard.Decide(p, cfg)

		if v.Action == "run" {
			break
		}

		if time.Now().After(deadline) {
			fmt.Fprintf(os.Stderr, "resource-guard: timeout (%ds) reached while hot — proceeding anyway (queue-not-fail)\n", timeoutSec)
			fmt.Fprintf(os.Stderr, "resource-guard: hot reasons: %v\n", v.HotReasons)
			break
		}

		if firstWait {
			var reasons strings.Builder
			for i, r := range v.HotReasons {
				if i > 0 {
					reasons.WriteString("; ")
				}
				reasons.WriteString(r)
			}
			fmt.Fprintf(os.Stderr, "resource-guard: waiting (%s)\n", reasons.String())
			firstWait = false
		}

		time.Sleep(2 * time.Second)
	}

	caps := resourceguard.DetectCapabilities()
	lp := resourceguard.Plan(cfg, caps)
	wrapped := lp.Wrap(args)

	return execDirect(wrapped)
}

var execSyscallExec = syscall.Exec

var execCommandRun = func(cmd *exec.Cmd) error { return cmd.Run() }

func execDirect(args []string) error {
	name := args[0]
	argv := args

	if path, err := exec.LookPath(name); err == nil {
		name = path
	}

	err := execSyscallExec(name, argv, os.Environ()) //nolint:unconvert
	if err != nil {
		cmd := exec.Command(name, argv[1:]...) //nolint:gosec
		winhide.Hide(cmd)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if runErr := execCommandRun(cmd); runErr != nil {
			if exitErr, ok := runErr.(*exec.ExitError); ok {
				osExit(exitErr.ExitCode())
				return nil
			}
			return runErr
		}
		return nil
	}
	return err
}

func newResourceGetCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Read the current resource-guard config",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runResourceGet(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func runResourceGet(jsonOut bool) error {
	cfg, _ := resourceguard.Load()

	if jsonOut {
		b, _ := json.MarshalIndent(cfg, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	enabledStr := "true"
	if !cfg.Enabled {
		enabledStr = "false"
	}
	fmt.Printf("Resource Guard Config\n"+
		"  enabled:          %s\n"+
		"  cpu_quota_percent:%d\n"+
		"  memory_high_mb:   %d\n"+
		"  memory_max_mb:    %d\n"+
		"  nice_level:       %d\n"+
		"  gpu_hot_util:     %d\n"+
		"  gpu_hot_draw_w:   %d\n"+
		"  cpu_psi_hot:      %.2f\n"+
		"  mem_psi_hot:      %.2f\n",
		enabledStr,
		cfg.CPUQuotaPercent,
		cfg.MemoryHighMB,
		cfg.MemoryMaxMB,
		cfg.NiceLevel,
		cfg.GPUHotUtil,
		cfg.GPUHotDrawW,
		cfg.CPUPsiHot,
		cfg.MemPsiHot,
	)
	return nil
}

var validResourceKeys = sync.OnceValue(func() map[string]bool {
	return map[string]bool{
		"enabled":      true,
		"cpu-quota":    true,
		"mem-high-mb":  true,
		"mem-max-mb":   true,
		"nice":         true,
		"gpu-hot-util": true,
		"gpu-hot-draw": true,
		"cpu-psi-hot":  true,
		"mem-psi-hot":  true,
	}
})

type resourceIntKey struct {
	hint  string
	field func(c *resourceguard.Config) *int
}

var resourceIntKeys = map[string]resourceIntKey{
	"cpu-quota":    {"integer percent", func(c *resourceguard.Config) *int { return &c.CPUQuotaPercent }},
	"mem-high-mb":  {"integer MB", func(c *resourceguard.Config) *int { return &c.MemoryHighMB }},
	"mem-max-mb":   {"integer MB", func(c *resourceguard.Config) *int { return &c.MemoryMaxMB }},
	"nice":         {"integer 0–19", func(c *resourceguard.Config) *int { return &c.NiceLevel }},
	"gpu-hot-util": {"integer percent", func(c *resourceguard.Config) *int { return &c.GPUHotUtil }},
	"gpu-hot-draw": {"integer watts", func(c *resourceguard.Config) *int { return &c.GPUHotDrawW }},
}

var resourceFloatKeys = map[string]func(c *resourceguard.Config) *float64{
	"cpu-psi-hot": func(c *resourceguard.Config) *float64 { return &c.CPUPsiHot },
	"mem-psi-hot": func(c *resourceguard.Config) *float64 { return &c.MemPsiHot },
}

func resourceApplyKey(cfg *resourceguard.Config, key, value string) error {
	if key == "enabled" {
		switch value {
		case "true", "1":
			cfg.Enabled = true
		case "false", "0":
			cfg.Enabled = false
		default:
			return fmt.Errorf("enabled: expected true/false/1/0, got %q", value)
		}
		return nil
	}
	if k, ok := resourceIntKeys[key]; ok {
		v, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("%s: expected %s, got %q", key, k.hint, value)
		}
		*k.field(cfg) = v
		return nil
	}
	if field, ok := resourceFloatKeys[key]; ok {
		v, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return fmt.Errorf("%s: expected float percent, got %q", key, value)
		}
		*field(cfg) = v
	}
	return nil
}

func newResourceSetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Set one resource-guard config field and save",
		Long: "Keys: enabled, cpu-quota, mem-high-mb, mem-max-mb, nice,\n" +
			"      gpu-hot-util, gpu-hot-draw, cpu-psi-hot, mem-psi-hot",
		Args: cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			return runResourceSet(args[0], args[1])
		},
	}
	return cmd
}

func runResourceSet(key, value string) error {
	if !validResourceKeys()[key] {
		return fmt.Errorf("unknown key %q; valid keys: enabled, cpu-quota, mem-high-mb, mem-max-mb, nice, gpu-hot-util, gpu-hot-draw, cpu-psi-hot, mem-psi-hot", key)
	}

	cfg, _ := resourceguard.Load()

	if err := resourceApplyKey(&cfg, key, value); err != nil {
		return err
	}

	sanitized, warnings := resourceguard.Sanitize(cfg)
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}

	if err := resourceguard.Save(sanitized); err != nil {
		fmt.Fprintf(os.Stderr, "ssg resource set: %v\n", err)
		osExit(1)
		return nil
	}

	fmt.Printf("resource-guard: %s = %s saved\n", key, value)
	if len(warnings) > 0 {
		fmt.Println("(value was clamped — see warnings above)")
	}
	return nil
}
