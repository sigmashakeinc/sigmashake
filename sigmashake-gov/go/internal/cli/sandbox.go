package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/sigmashakeinc/ssg-go/internal/sandboxcfg"
	"github.com/spf13/cobra"
)

type sandboxFlags struct {
	provider string
	json     bool
}

func newSandboxCmd() *cobra.Command {
	flags := &sandboxFlags{}
	cmd := &cobra.Command{
		Use:   "sandbox",
		Short: "Toggle each AI client's own sandbox — status, enable, disable",
		Long: "Turns on (or precisely reverts) each installed AI client's own native\n" +
			"sandboxing setting. SSG itself does not sandbox tool calls; it toggles the\n" +
			"client's own mechanism. Providers: claude-code, codex, antigravity, cursor,\n" +
			"copilot — the value is applied to that provider's own config file (Cursor\n" +
			"is GUI-only and GitHub Copilot is vendor-managed, so both always report\n" +
			"\"unsupported\"). Every write records the prior value first, so disable\n" +
			"reverts precisely — no --yes confirmation is required. It needs no license.",
	}
	cmd.PersistentFlags().StringVar(&flags.provider, "provider", "",
		"Limit to one provider id (claude-code, codex, antigravity, cursor, copilot); omit for every provider")
	cmd.PersistentFlags().BoolVar(&flags.json, "json", false, "Machine-readable JSON output")

	cmd.AddCommand(newSandboxStatusCmd(flags))
	cmd.AddCommand(newSandboxEnableCmd(flags))
	cmd.AddCommand(newSandboxDisableCmd(flags))
	return cmd
}

func newSandboxStatusCmd(flags *sandboxFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the sandbox posture of every known AI client (or one, with --provider)",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			master, providers := sandboxcfg.Report()
			if flags.provider != "" {
				p, ok := findSandboxProvider(providers, flags.provider)
				if !ok {
					return excFail(fmt.Sprintf("unknown provider id: %s", flags.provider), flags.json)
				}
				providers = []sandboxcfg.Provider{p}
			}
			if flags.json {
				return sandboxPrintJSON(map[string]any{"master": master, "providers": providers})
			}
			sandboxPrintMasterLine(master)
			sandboxPrintProviderRows(providers)
			return nil
		},
	}
}

func newSandboxEnableCmd(flags *sandboxFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "enable",
		Short: "Turn sandbox on for every installed provider (or one, with --provider)",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runSandboxApply(flags, true)
		},
	}
}

func newSandboxDisableCmd(flags *sandboxFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "disable",
		Short: "Revert sandbox to its prior value for every provider (or one, with --provider)",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runSandboxApply(flags, false)
		},
	}
}

func runSandboxApply(flags *sandboxFlags, enabled bool) error {
	if flags.provider != "" {
		return runSandboxApplyOne(flags, enabled)
	}

	master, results := sandboxcfg.Apply(enabled)
	if flags.json {
		if err := sandboxPrintJSON(map[string]any{"master": master, "results": results}); err != nil {
			return err
		}
	} else {
		sandboxPrintMasterLine(master)
		sandboxPrintResultRows(results)
	}
	for _, r := range results {
		if r.Status == "error" {
			return sandboxFailAfterPrint(flags.json, fmt.Sprintf("sandbox %s: one or more providers failed to apply (see output above)", sandboxVerb(enabled)))
		}
	}
	return nil
}

func runSandboxApplyOne(flags *sandboxFlags, enabled bool) error {
	master, res := sandboxcfg.ApplyProvider(flags.provider, enabled)
	if flags.json {
		if err := sandboxPrintJSON(map[string]any{"master": master, "result": res}); err != nil {
			return err
		}
	} else {
		sandboxPrintMasterLine(master)
		sandboxPrintResultRows([]sandboxcfg.Result{res})
	}
	if res.Status == "error" {
		return sandboxFailAfterPrint(flags.json, fmt.Sprintf("sandbox %s --provider=%s: %s", sandboxVerb(enabled), res.ID, res.Detail))
	}
	return nil
}

func sandboxVerb(enabled bool) string {
	if enabled {
		return "enable"
	}
	return "disable"
}

func sandboxFailAfterPrint(jsonMode bool, msg string) error {
	if jsonMode {
		return excSilentErr{}
	}
	return fmt.Errorf("%s", msg)
}

func findSandboxProvider(providers []sandboxcfg.Provider, id string) (sandboxcfg.Provider, bool) {
	for _, p := range providers {
		if p.ID == id {
			return p, true
		}
	}
	return sandboxcfg.Provider{}, false
}

func sandboxPrintJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func sandboxPrintMasterLine(m sandboxcfg.Master) {
	state := "disabled"
	if m.Enabled {
		state = "enabled"
	}
	fmt.Printf("master: %s (%d/%d providers configured)\n\n", state, m.Applied, m.Total)
}

func sandboxPrintProviderRows(providers []sandboxcfg.Provider) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tLABEL\tINSTALLED\tSTATUS\tPATH")
	for _, p := range providers {
		path := p.Path
		if path == "" {
			path = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%v\t%s\t%s\n", p.ID, p.Label, p.Installed, p.Status, path)
	}
	_ = w.Flush()
}

func sandboxPrintResultRows(results []sandboxcfg.Result) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tLABEL\tSTATUS\tPATH\tDETAIL")
	for _, r := range results {
		path := r.Path
		if path == "" {
			path = "-"
		}
		detail := r.Detail
		if detail == "" {
			detail = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.ID, r.Label, r.Status, path, detail)
	}
	_ = w.Flush()
}
