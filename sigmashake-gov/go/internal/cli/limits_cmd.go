package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"

	"github.com/sigmashakeinc/ssg-go/internal/resourcelimit"
	"github.com/spf13/cobra"
)

func newLimitsCmd() *cobra.Command {
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "limits",
		Short: "Show or set process resource limits (memory, CPU parallelism)",
		Long: "Show or set the ssg process resource limits.\n\n" +
			"  ssg limits                      show current config + applied values\n" +
			"  ssg limits set --memory-mb N    set soft GC memory target (MB; 0=unlimited)\n" +
			"  ssg limits set --cpu-percent P  set CPU parallelism cap (%; 0=unlimited)\n\n" +
			"Limits are a SOFT GC memory target (runtime/debug.SetMemoryLimit) and a\n" +
			"GOMAXPROCS cap. They apply only to the ssg process, not the OS or child\n" +
			"processes. Changes take effect on the next daemon/serve restart.",
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return limitsRunShow(jsonOut)
		},
	}
	cmd.PersistentFlags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")

	setCmd := &cobra.Command{
		Use:   "set",
		Short: "Save new resource limits (restart ssg daemon/serve to apply)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			memMB, _ := cmd.Flags().GetInt("memory-mb")
			cpuPct, _ := cmd.Flags().GetInt("cpu-percent")
			return limitsRunSet(memMB, cpuPct, jsonOut)
		},
	}
	setCmd.Flags().Int("memory-mb", -1, "soft GC memory target in MB (0 = unlimited; omit to keep current)")
	setCmd.Flags().Int("cpu-percent", -1, "CPU parallelism percent 1–100 (0 = unlimited; omit to keep current)")
	cmd.AddCommand(setCmd)

	return cmd
}

func limitsRunShow(jsonOut bool) error {
	cfg, _ := resourcelimit.Load()
	applied := resourcelimit.Apply(cfg)
	numCPU := runtime.NumCPU()

	if jsonOut {
		b, _ := json.Marshal(map[string]any{
			"config":  cfg,
			"applied": applied,
			"numCPU":  numCPU,
		})
		fmt.Println(string(b))
		return nil
	}

	unlimitedMem := "(unlimited)"
	if cfg.MemoryLimitMB > 0 {
		unlimitedMem = fmt.Sprintf("%d MB (soft GC target)", cfg.MemoryLimitMB)
	}
	unlimitedCPU := "(unlimited)"
	if cfg.CPUPercent > 0 {
		unlimitedCPU = fmt.Sprintf("%d%% → GOMAXPROCS %d/%d", cfg.CPUPercent,
			applied.EffectiveGOMAXPROCS, numCPU)
	}

	fmt.Print("SSG Resource Limits\n" +
		fmt.Sprintf("  Memory limit:  %s\n", unlimitedMem) +
		fmt.Sprintf("  CPU percent:   %s\n", unlimitedCPU) +
		fmt.Sprintf("  numCPU:        %d\n", numCPU) +
		fmt.Sprintf("  Config file:   %s\n\n", resourcelimit.Path()) +
		"Note: limits are applied at daemon/serve startup.\n" +
		"Run 'ssg limits set --help' to change.\n")
	return nil
}

func limitsRunSet(memMB, cpuPct int, jsonOut bool) error {
	current, _ := resourcelimit.Load()

	next := current
	if memMB >= 0 {
		next.MemoryLimitMB = memMB
	}
	if cpuPct >= 0 {
		next.CPUPercent = cpuPct
	}

	sanitized, warnings := resourcelimit.Sanitize(next)

	if err := resourcelimit.Save(sanitized); err != nil {
		fmt.Fprintf(os.Stderr, "ssg limits set: %v\n", err)
		osExit(1)
		return nil
	}

	applied := resourcelimit.Apply(sanitized)

	if jsonOut {
		warningsOut := warnings
		if warningsOut == nil {
			warningsOut = []string{}
		}
		b, _ := json.Marshal(map[string]any{
			"config":                   sanitized,
			"applied":                  applied,
			"warnings":                 warningsOut,
			"restartRequiredForDaemon": true,
		})
		fmt.Println(string(b))
		return nil
	}

	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}

	memStr := "unlimited"
	if sanitized.MemoryLimitMB > 0 {
		memStr = fmt.Sprintf("%d MB (soft GC target)", sanitized.MemoryLimitMB)
	}
	cpuStr := "unlimited"
	if sanitized.CPUPercent > 0 {
		cpuStr = fmt.Sprintf("%d%% → GOMAXPROCS %d/%d",
			sanitized.CPUPercent, applied.EffectiveGOMAXPROCS, applied.NumCPU)
	}
	fmt.Printf("Resource limits saved.\n  Memory: %s\n  CPU:    %s\n\n"+
		"Restart `ssg daemon` (or `ssg serve`) to apply the new limits.\n",
		memStr, cpuStr)
	return nil
}
