package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/autopilotstate"
	"github.com/spf13/cobra"
)

func newAutopilotCmd() *cobra.Command {
	var jsonOut bool
	var reason string
	var limitRaw string

	cmd := &cobra.Command{
		Use:   "autopilot",
		Short: "Show or control the autonomous governance mode (autopilot)",
		Long: "Show or control the autonomous governance mode.\n\n" +
			"  ssg autopilot status                 Show autopilot state + recent actions\n" +
			"  ssg autopilot pause [--reason=X]      Suspend autonomous actions\n" +
			"  ssg autopilot resume                  Re-enable autonomous actions\n" +
			"  ssg autopilot log [--limit=N]         Dump the action ledger\n" +
			"  ssg autopilot rollback <ruleset-id>   Show the command to restore a previous version",
		Args: cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			sub := "status"
			if len(args) > 0 {
				sub = args[0]
			}
			switch sub {
			case "status":
				return autopilotRunStatus(jsonOut)
			case "pause":
				return autopilotRunPause(reason)
			case "resume":
				return autopilotRunResume()
			case "log":
				return autopilotRunLog(jsonOut, autopilotParseLimit(limitRaw))
			case "rollback":
				rulesetID := ""
				if len(args) > 1 {
					rulesetID = args[1]
				}
				return autopilotRunRollback(rulesetID)
			default:
				fmt.Fprintf(os.Stderr, "ssg autopilot: unknown subcommand '%s'\n"+
					"Available subcommands:\n"+
					"  ssg autopilot status               Show autopilot state + recent actions\n"+
					"  ssg autopilot pause [--reason=X]   Suspend autonomous actions\n"+
					"  ssg autopilot resume               Re-enable autonomous actions\n"+
					"  ssg autopilot log [--limit=N]      Dump the action ledger\n"+
					"  ssg autopilot rollback <ruleset>   Show the command to restore a previous version\n",
					sub)
				osExit(1)
				return nil
			}
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output (status, log)")
	cmd.Flags().StringVar(&reason, "reason", "", "reason recorded alongside a pause")
	cmd.Flags().StringVar(&limitRaw, "limit", "50", "number of ledger entries to print (log)")

	return cmd
}

func autopilotHours(ms int64) int64 {
	return (ms + 1_800_000) / 3_600_000
}

func autopilotFmtTs(ms int64) string {
	t := time.UnixMilli(ms).UTC()
	return t.Format("2006-01-02 15:04:05")
}

func autopilotActionLine(a autopilotstate.Action, indent bool) string {
	versionRange := ""
	if a.FromVersion != nil && a.ToVersion != nil {
		versionRange = fmt.Sprintf(" v%d→v%d", *a.FromVersion, *a.ToVersion)
	}
	ruleset := ""
	if a.RulesetID != "" {
		ruleset = "  " + a.RulesetID
	}
	reason := ""
	if a.Reason != "" {
		reason = "  — " + a.Reason
	}
	prefix := ""
	if indent {
		prefix = "  "
	}
	return fmt.Sprintf("%s%s  %s%s%s%s", prefix, autopilotFmtTs(a.Ts), a.Type, ruleset, versionRange, reason)
}

func autopilotRunStatus(jsonOut bool) error {
	cfg := autopilotstate.ReadAutopilotConfig(autopilotstate.DefaultConfigPath())
	state := autopilotstate.ReadState()
	recent := autopilotstate.ReadLedger(5)

	if jsonOut {
		b, _ := json.MarshalIndent(map[string]any{
			"config": cfg,
			"state":  state,
			"recent": recent,
		}, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	active := cfg.Enabled && !state.Paused && cfg.TrustTier != autopilotstate.TrustOff
	fmt.Println("Autopilot status:")
	fmt.Printf("  Active:         %s\n", yesNo(active))
	fmt.Printf("  Enabled:        %s\n", yesNo(cfg.Enabled))
	fmt.Printf("  Trust tier:     %s\n", cfg.TrustTier)
	fmt.Printf("  Hub update:     every %dh\n", autopilotHours(cfg.HubUpdateIntervalMs))
	if cfg.InsightsEnabled {
		fmt.Printf("  Insights scan:  every %dh\n", autopilotHours(cfg.InsightsIntervalMs))
	} else {
		fmt.Println("  Insights scan:  disabled")
	}

	if state.Paused {
		when := "unknown"
		if state.PausedAt != nil {
			when = autopilotFmtTs(*state.PausedAt)
		}
		reasonSuffix := ""
		if state.PausedReason != "" {
			reasonSuffix = " — " + state.PausedReason
		}
		fmt.Printf("  Paused since:   %s%s\n", when, reasonSuffix)
	}

	if len(recent) == 0 {
		fmt.Println("\nNo recent autopilot actions.")
		return nil
	}
	fmt.Println("\nRecent actions:")
	for _, a := range recent {
		fmt.Println(autopilotActionLine(a, true))
	}
	return nil
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func autopilotRunPause(reason string) error {
	now := time.Now().UnixMilli()
	state := autopilotstate.State{Paused: true, PausedAt: &now}
	action := autopilotstate.Action{Ts: now, Type: autopilotstate.ActionPause}
	suffix := ""
	if reason != "" {
		state.PausedReason = reason
		action.Reason = reason
		suffix = fmt.Sprintf(" (%s)", reason)
	}
	autopilotstate.WriteState(state)
	autopilotstate.LogAction(action)
	fmt.Printf("Autopilot paused%s. Autonomous actions suspended.\n", suffix)
	fmt.Println("Resume with: ssg autopilot resume")
	return nil
}

func autopilotRunResume() error {
	autopilotstate.WriteState(autopilotstate.State{Paused: false})
	autopilotstate.LogAction(autopilotstate.Action{Ts: time.Now().UnixMilli(), Type: autopilotstate.ActionResume})
	fmt.Println("Autopilot resumed.")
	return nil
}

func autopilotRunLog(jsonOut bool, limit int) error {
	if limit <= 0 {
		limit = 50
	}
	ledger := autopilotstate.ReadLedger(limit)

	if jsonOut {
		if ledger == nil {
			ledger = []autopilotstate.Action{}
		}
		b, _ := json.MarshalIndent(ledger, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	if len(ledger) == 0 {
		fmt.Println("No autopilot actions recorded.")
		return nil
	}

	for _, a := range ledger {
		fmt.Println(autopilotActionLine(a, false))
	}
	return nil
}

func autopilotRunRollback(rulesetID string) error {
	if rulesetID == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg autopilot rollback <ruleset-id>")
		osExit(1)
		return nil
	}

	history := autopilotstate.ReadLedger(1000)
	var lastApply *autopilotstate.Action
	for i := range history {
		a := history[i]
		if a.Type == autopilotstate.ActionHubUpdateApply && a.RulesetID == rulesetID && a.FromVersion != nil {
			lastApply = &a
			break
		}
	}
	if lastApply == nil {
		fmt.Fprintf(os.Stderr, "No autopilot update found for %s. Nothing to roll back.\n", rulesetID)
		osExit(1)
		return nil
	}

	fmt.Printf("Last autopilot update: v%d → v%d\n", *lastApply.FromVersion, valueOrZero(lastApply.ToVersion))
	fmt.Printf("To restore v%d, run:\n"+
		"  ssg hub pull %s@v%d --force-reinstall\n\n"+
		"(Rollback is recorded in the ledger; actual reinstall must be confirmed by you.)\n",
		*lastApply.FromVersion, rulesetID, *lastApply.FromVersion)

	toVersion := *lastApply.FromVersion
	autopilotstate.LogAction(autopilotstate.Action{
		Ts:        time.Now().UnixMilli(),
		Type:      autopilotstate.ActionRollback,
		RulesetID: rulesetID,
		ToVersion: &toVersion,
		Reason:    "user invoked rollback",
	})
	return nil
}

func valueOrZero(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

func autopilotParseLimit(raw string) int {
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 50
	}
	return n
}
