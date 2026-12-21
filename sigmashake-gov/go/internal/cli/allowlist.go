package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/synchash"
	"github.com/spf13/cobra"
)

func newAllowlistCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "allowlist",
		Short: "Inspect and manage the domain/package allowlist",
		Long:  `ssg allowlist — inspect and manage domain/package allow rules.`,
		RunE:  unknownSubcommandRunE,
	}
	cmd.AddCommand(newAllowlistHashCmd())
	return cmd
}

func newAllowlistHashCmd() *cobra.Command {
	var scope string
	cmd := &cobra.Command{
		Use:   "hash",
		Short: "Print a stable SHA-256 of the effective rule set for cross-OS parity",
		Long: `ssg allowlist hash — print a stable, order-independent SHA-256 of every
rule in the DB (id, decision, priority, enabled).

Designed for mission-control / orch parity checks: shell out to this command
on two boxes and compare the output. A matching hash means the effective
governance rule set is identical regardless of file layout or home directory.

The hash covers ALL rules (not just allowlist entries), sorted by ID, so it
captures the full governance posture. Absolute paths (source_file) are
excluded so boxes with different home directories produce the same hash for
the same logical rule set.

Output format:
  sha256:<64-hex-chars>

Example (orch parity check):
  HASH_A=$(ssh box-a ssg allowlist hash)
  HASH_B=$(ssh box-b ssg allowlist hash)
  [ "$HASH_A" = "$HASH_B" ] && echo "parity OK" || echo "drift detected"`,
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			switch scope {
			case "", "effective":
				return runAllowlistHash()
			case "sync":
				cwd, err := os.Getwd()
				if err != nil {
					fmt.Fprintln(c.ErrOrStderr(), synchash.Marker(&synchash.Error{
						Code: synchash.CodeRepositoryUnavailable, Detail: "current repository path is unavailable",
					}))
					return syncHashReportedError{}
				}
				digest, err := synchash.Compute(c.Context(), cwd)
				if err != nil {
					fmt.Fprintln(c.ErrOrStderr(), synchash.Marker(err))
					return syncHashReportedError{}
				}
				fmt.Fprintln(c.OutOrStdout(), digest)
				return nil
			default:
				return fmt.Errorf("invalid --scope %q (expected effective or sync)", scope)
			}
		},
	}
	cmd.Flags().StringVar(&scope, "scope", "", "hash scope: effective (legacy) or sync (committed source)")
	return cmd
}

type syncHashReportedError struct{}

func (syncHashReportedError) Error() string { return "" }

func runAllowlistHash() error {
	database, err := db.Open(config.DBPath())
	if err == nil {
		defer func() { _ = database.Close() }()
		rules, lerr := database.ListRules(context.Background())
		if lerr == nil && len(rules) > 0 {
			fmt.Printf("sha256:%s\n", computeRulesHash(rules))
			return nil
		}
	}
	rules := loadGatingDBRules(defaultRulesDir(), false)
	fmt.Printf("sha256:%s\n", computeRulesHash(rules))
	return nil
}

func computeRulesHash(rules []db.Rule) string {
	sorted := make([]db.Rule, len(rules))
	copy(sorted, rules)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].ID < sorted[j].ID
	})

	var b strings.Builder
	for _, r := range sorted {
		fmt.Fprintf(&b, "%s|%s|%d|%d\n", r.ID, r.Decision, r.Priority, r.Enabled)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}
