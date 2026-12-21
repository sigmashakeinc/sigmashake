package cli

import (
	"fmt"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/spf13/cobra"
)

func newTelemetryCmd() *cobra.Command {
	var enable bool
	var disable bool

	cmd := &cobra.Command{
		Use:   "telemetry",
		Short: "Show or change anonymous usage telemetry opt-in status",
		Long: `Show the current ssg telemetry opt-in state, or change it.

  ssg telemetry             Show current status
  ssg telemetry --enable    Enable telemetry
  ssg telemetry --disable   Disable telemetry`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runTelemetry(enable, disable)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&enable, "enable", false, "enable telemetry")
	f.BoolVar(&disable, "disable", false, "disable telemetry")
	return cmd
}

func runTelemetry(enable, disable bool) error {
	existing := config.LoadTelemetryState()

	if enable || disable {
		optedIn := enable
		state := config.TelemetryState{}
		if existing != nil {
			state = *existing
		} else {
			state.InstallID = config.NewTelemetryInstallID()
			state.PromptedAt = time.Now().UnixMilli()
		}
		state.OptedIn = optedIn
		if err := config.SaveTelemetryState(state); err != nil {
			return fmt.Errorf("telemetry: %w", err)
		}
		if optedIn {
			fmt.Println("Telemetry enabled. Thank you for helping improve ssg.")
		} else {
			fmt.Println("Telemetry disabled. No usage data will be sent.")
		}
		return nil
	}

	printTelemetryStatus(existing)
	return nil
}

func printTelemetryStatus(existing *config.TelemetryState) {
	fmt.Println()
	fmt.Println("ssg Telemetry")
	fmt.Println()
	if existing == nil {
		fmt.Println("  Status:     Not yet configured (will prompt on first eval)")
		fmt.Printf("  State file: %s\n", config.TelemetryStatePath())
	} else {
		status := "Disabled"
		if existing.OptedIn {
			status = "Enabled"
		}
		fmt.Printf("  Status:     %s\n", status)
		fmt.Printf("  Install ID: %s  (anonymous, not linked to any account)\n", existing.InstallID)
		if existing.PromptedAt > 0 {
			d := time.UnixMilli(existing.PromptedAt).UTC().Format("2006-01-02")
			fmt.Printf("  Configured: %s\n", d)
		}
		fmt.Printf("  State file: %s\n", config.TelemetryStatePath())
	}

	fmt.Println()
	fmt.Println("  What is sent (when enabled):")
	fmt.Println("    cli.command   — command name, duration, exit code, ssg version, OS/arch")
	fmt.Println("    cli.eval      — allow/block/force/ask decision + tool capability type")
	fmt.Println("    cli.rule_match — rule ID, decision, tool type  (no input content)")
	fmt.Println("    cli.crash     — error message, ssg version  (no stack trace or paths)")
	fmt.Println()
	fmt.Println("  What is NEVER sent:")
	fmt.Println("    Tool input content, file paths, rule conditions, user identity")
	fmt.Println()
	fmt.Println("  Commands:")
	fmt.Println("    ssg telemetry --enable    Enable telemetry")
	fmt.Println("    ssg telemetry --disable   Disable telemetry")
	fmt.Println()
}
