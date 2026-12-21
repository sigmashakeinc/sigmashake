package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/sigmashakeinc/ssg-go/internal/server"
	"github.com/spf13/cobra"
)

func newHubPruneCmd() *cobra.Command {
	var (
		apply   bool
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:   "prune",
		Short: "Remove hub installs whose recorded path no longer exists (local, auth-exempt)",
		Long: `Find hub-pins.json install entries whose recorded install path does not
exist on disk at all, and (with --yes/--apply) remove them.

An unreadable/permission-denied path or an existing-but-empty directory is
real drift, not a stale entry, and is deliberately left alone — only a
definite "no such file or directory" is pruned.

By default this only reports what would be removed; pass --yes (or --apply)
to actually mutate hub-pins.json.`,
		RunE: func(_ *cobra.Command, _ []string) error {
			return hubRunPrune(apply, jsonOut)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&apply, "yes", false, "actually remove the selected entries (default: dry-run report)")
	f.BoolVar(&apply, "apply", false, "alias for --yes")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output: [{id, path, reason}]")
	return cmd
}

func hubRunPrune(apply, jsonOut bool) error {
	candidates := server.HubPruneCandidates()

	if jsonOut {
		out := candidates
		if out == nil {
			out = []server.HubPruneCandidate{}
		}
		b, err := json.MarshalIndent(map[string]any{
			"ok":      true,
			"applied": apply,
			"pruned":  out,
		}, "", "  ")
		if err != nil {
			return fmt.Errorf("hub prune: %w", err)
		}
		fmt.Println(string(b))
		if apply && len(candidates) > 0 {
			server.HubPruneApply(candidates)
		}
		return nil
	}

	if len(candidates) == 0 {
		fmt.Println("Nothing to prune — every hub install's recorded path exists.")
		return nil
	}

	verb := "Would remove"
	if apply {
		verb = "Removing"
	}
	fmt.Printf("%s %d stale hub install(s):\n\n", verb, len(candidates))
	for _, c := range candidates {
		fmt.Printf("  %s  %s  (%s)\n", c.ID, c.Path, c.Reason)
	}

	if !apply {
		fmt.Println("\nRun 'ssg hub prune --yes' to remove these entries.")
		return nil
	}

	server.HubPruneApply(candidates)
	fmt.Fprintf(os.Stdout, "\nPruned %d stale hub install(s).\n", len(candidates))
	return nil
}
