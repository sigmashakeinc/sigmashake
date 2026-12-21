package cli

import "github.com/spf13/cobra"

func registerRulesExt(root *cobra.Command) {
	root.AddCommand(newRuleCmd())
	root.AddCommand(newDedupeCmd())
	root.AddCommand(newCoverageCmd())
}
