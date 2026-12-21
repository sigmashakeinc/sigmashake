package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/sigmashakeinc/ssg-go/internal/firewall"
	"github.com/spf13/cobra"
)

type firewallFlags struct {
	port    int
	proto   string
	from    string
	comment string
	yes     bool
	json    bool
}

var firewallController = firewall.New

func newFirewallCmd() *cobra.Command {
	flags := &firewallFlags{}
	cmd := &cobra.Command{
		Use:   "firewall",
		Short: "Print suggested host-firewall commands (status is an optional honest read)",
		Long: "SSG does not apply host firewall rules. `ssg firewall status` is an optional\n" +
			"honest read of live state. enable/disable/allow/deny/delete print a suggested\n" +
			"command for this OS that you run yourself in the governed terminal.\n" +
			"It needs no license and no sign-in.",
	}
	cmd.PersistentFlags().IntVar(&flags.port, "port", 0, "Port number (1-65535), required for allow/deny/delete")
	cmd.PersistentFlags().StringVar(&flags.proto, "proto", "tcp", "Protocol: tcp or udp")
	cmd.PersistentFlags().StringVar(&flags.from, "from", "", "Optional source CIDR to scope the rule (e.g. 10.0.0.0/24)")
	cmd.PersistentFlags().StringVar(&flags.comment, "comment", "", "Optional rule comment (allowed charset: A-Za-z0-9 _.-, max 64 chars)")
	cmd.PersistentFlags().BoolVar(&flags.yes, "yes", false, "Confirm a destructive operation (enable/disable/deny/delete)")
	cmd.PersistentFlags().BoolVar(&flags.json, "json", false, "Machine-readable JSON output")

	cmd.AddCommand(newFirewallStatusCmd(flags))
	cmd.AddCommand(newFirewallEnableCmd(flags))
	cmd.AddCommand(newFirewallDisableCmd(flags))
	cmd.AddCommand(newFirewallAllowCmd(flags))
	cmd.AddCommand(newFirewallDenyCmd(flags))
	cmd.AddCommand(newFirewallDeleteCmd(flags))
	return cmd
}

func firewallRule(flags *firewallFlags) firewall.Rule {
	return firewall.Rule{
		Port:    flags.port,
		Proto:   firewall.Proto(flags.proto),
		From:    flags.from,
		Comment: flags.comment,
	}
}

func firewallRefuseWithoutYes(cmdLine string) error {
	fmt.Fprintf(os.Stderr, "ssg firewall: this changes live firewall rules — refusing without confirmation.\nRe-run with --yes: %s\n", cmdLine)
	return fmt.Errorf("firewall: destructive operation requires --yes")
}

func firewallRetryCmdLine(sub string, flags *firewallFlags) string {
	line := fmt.Sprintf("ssg firewall %s --port=%d --proto=%s", sub, flags.port, flags.proto)
	if flags.from != "" {
		line += " --from=" + flags.from
	}
	if flags.comment != "" {
		line += fmt.Sprintf(" --comment=%q", flags.comment)
	}
	return line + " --yes"
}

func firewallPrintSuggested(flags *firewallFlags, verb string) error {
	cmd, err := firewall.FormatHostCommand(runtime.GOOS, "", verb, firewallRule(flags))
	if err != nil {
		return err
	}
	if flags.json {
		return firewallPrintJSON(map[string]any{
			"ok":      true,
			"applied": false,
			"command": cmd,
			"note":    firewall.CommandNote,
		})
	}
	fmt.Printf("%s\n\n  %s\n", firewall.CommandNote, cmd)
	return nil
}

func firewallPrintJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func firewallStatusNeedsRootErr(cause error) error {
	fmt.Fprintf(os.Stderr,
		"ssg firewall status: could not read the live ufw ruleset without root, and no non-root fallback "+
			"(/etc/ufw/ufw.conf) produced a usable answer.\n"+
			"Re-run with elevation: sudo ssg firewall status\n"+
			"That will read: `ufw status verbose` — the live enabled/disabled state plus the full numbered "+
			"rule list.\n")
	return fmt.Errorf("firewall status: %w", cause)
}

func newFirewallStatusCmd(flags *firewallFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show firewall backend, enabled state, and a summary",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			res, err := firewallController().Status(context.Background())
			if err != nil {
				if errors.Is(err, firewall.ErrNeedsRoot) {
					return firewallStatusNeedsRootErr(err)
				}
				return err
			}
			if flags.json {
				return firewallPrintJSON(res)
			}
			state := "disabled"
			if res.Enabled {
				state = "enabled"
			}
			fmt.Printf("backend: %s\nstate:   %s\n\n%s\n", res.Backend, state, res.Summary)
			if res.FallbackSource != "" {
				fmt.Printf(
					"\nnote: read via non-root fallback (%s), not a live `%s status verbose` — "+
						"re-run with `sudo ssg firewall status` for the fully live, rule-by-rule view.\n",
					res.FallbackSource, res.Backend)
			}
			return nil
		},
	}
}

func newFirewallEnableCmd(flags *firewallFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "enable",
		Short: "Print the suggested enable command (does not apply it)",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return firewallPrintSuggested(flags, "enable")
		},
	}
}

func newFirewallDisableCmd(flags *firewallFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "disable",
		Short: "Print the suggested disable command (does not apply it)",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return firewallPrintSuggested(flags, "disable")
		},
	}
}

func newFirewallAllowCmd(flags *firewallFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "allow",
		Short: "Print a suggested allow-rule command (does not apply it)",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return firewallPrintSuggested(flags, "allow")
		},
	}
}

func newFirewallDenyCmd(flags *firewallFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "deny",
		Short: "Print a suggested deny-rule command (does not apply it)",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return firewallPrintSuggested(flags, "deny")
		},
	}
}

func newFirewallDeleteCmd(flags *firewallFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "delete",
		Short: "Print a suggested delete-rule command (does not apply it)",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return firewallPrintSuggested(flags, "delete")
		},
	}
}
