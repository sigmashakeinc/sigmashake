package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/sigmashakeinc/ssg-go/internal/monorepo"
	"github.com/spf13/cobra"
)

var Version = "0.0.0-dev"

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "ssg",
		Short: "SigmaShake Governance — guardrails for AI coding agents",
		Long: `SigmaShake Governance (ssg) enforces .rules governance files for AI coding agents.

Run with no arguments on an initialized project to see the posture card.
Run 'ssg --help' for the full command list.`,
		Version:           Version,
		SilenceUsage:      true,
		SilenceErrors:     true,
		PersistentPreRunE: rootPersistentPreRunE,
		Run:               runRoot,
	}

	root.SetVersionTemplate("{{" + strconv.Quote(Version) + "}}\n")

	registerCommands(root)
	failUnknownSubcommands(root)
	return root
}

func registerCommands(root *cobra.Command) {
	root.AddCommand(newHookCmd())
	root.AddCommand(newDaemonCmd())

	root.AddCommand(newLintCmd())
	root.AddCommand(newFormatCmd())
	root.AddCommand(newNewCmd())
	root.AddCommand(newManCmd())
	root.AddCommand(newRecallCmd())
	root.AddCommand(newListCmd())
	root.AddCommand(newStatusCmd())
	root.AddCommand(newFlightCmd())
	root.AddCommand(newWhatchangedCmd())
	root.AddCommand(newChangelogCmd())
	root.AddCommand(newDistillCmd())

	root.AddCommand(newInitCmd())
	root.AddCommand(newConfigureCmd())
	root.AddCommand(newSetupCmd())
	root.AddCommand(newInstallCmd())
	root.AddCommand(newUninstallCmd())
	root.AddCommand(newEvalCmd())
	root.AddCommand(newCheckCmd())
	root.AddCommand(newServeCmd())
	root.AddCommand(newDashboardCmd())
	root.AddCommand(newDesktopCmd())
	root.AddCommand(newWatchCmd())
	root.AddCommand(newAuthCmd())
	root.AddCommand(newHubCmd())
	root.AddCommand(newProbeCmd())
	root.AddCommand(newAttestCmd())
	root.AddCommand(newMcpServerCmd())
	root.AddCommand(newModeCmd())
	root.AddCommand(newOnCmd())
	root.AddCommand(newOffCmd())
	root.AddCommand(newSoftCmd())
	root.AddCommand(newAuditModeCmd())
	root.AddCommand(newBannerCmd())
	root.AddCommand(newLevelCmd())
	root.AddCommand(newUpdateCmd())
	root.AddCommand(newRollbackCmd())
	root.AddCommand(newChannelCmd())
	root.AddCommand(newAutostartCmd())
	root.AddCommand(newServeServiceCmd())
	root.AddCommand(newAllowCmd())
	root.AddCommand(newOperatorCmd())
	root.AddCommand(newAllowlistCmd())
	root.AddCommand(newVoiceCmd())
	root.AddCommand(newTerminalCmd())
	root.AddCommand(newAgentThreadsCmd())
	root.AddCommand(newChatbridgeCmd())
	root.AddCommand(newAgentOSCmd())
	root.AddCommand(newDevkitCmd())

	root.AddCommand(newAuditCmd())
	root.AddCommand(newAuditSyncCmd())
	root.AddCommand(newAuditForwardCmd())
	root.AddCommand(newBlockedCmd())
	root.AddCommand(newCostCmd())
	root.AddCommand(newExceptionsCmd())
	root.AddCommand(newWorkflowCmd())
	root.AddCommand(newPluginsCmd())
	root.AddCommand(newKeysCmd())
	root.AddCommand(newPolicyCmd())
	root.AddCommand(newDebugCmd())
	root.AddCommand(newFleetCmd())
	root.AddCommand(newInsightsCmd())
	root.AddCommand(newMemoryCmd())
	root.AddCommand(newProductivityCmd())
	root.AddCommand(newAdminCmd())
	root.AddCommand(newCertifyCmd())
	root.AddCommand(newDoctorCmd())
	root.AddCommand(newDemoCmd())
	root.AddCommand(newExportCmd())
	root.AddCommand(newImportCmd())
	root.AddCommand(newMetricsCmd())
	root.AddCommand(newProfileCmd())
	root.AddCommand(newSupportCmd())
	root.AddCommand(newSyncCmd())
	root.AddCommand(newTrustCmd())
	root.AddCommand(newTuneCmd())
	root.AddCommand(newLimitsCmd())
	root.AddCommand(newResourceCmd())
	root.AddCommand(newFirewallCmd())
	root.AddCommand(newSandboxCmd())
	root.AddCommand(newRemoteCmd())

	root.AddCommand(newAgentCmd())
	root.AddCommand(newTelemetryCmd())
	root.AddCommand(newUsageCmd())
	root.AddCommand(newTestRuleCmd())
	root.AddCommand(newTestExhaustiveCmd())
	root.AddCommand(newAutopilotCmd())
	root.AddCommand(newPushCmd())
	root.AddCommand(newOrgsCmd())
	root.AddCommand(newRulesCmd())
	root.AddCommand(newScanCmd())
	root.AddCommand(newDiskCmd())

	monoCmd := monorepo.NewCmd(monorepo.Deps{RunInit: monoRunInit, PluginInit: monoPluginInit})
	monoCmd.AddCommand(newMonoProgressCmd())
	monoCmd.AddCommand(newMonoCleanupRunCmd())
	root.AddCommand(monoCmd)

	registerRulesExt(root)

	root.AddCommand(newCompletionCmd(root))
}

func monoRunInit(dir string) error {
	prev, err := os.Getwd()
	if err != nil {
		return err
	}
	if err := os.Chdir(dir); err != nil {
		return err
	}
	defer func() { _ = os.Chdir(prev) }()
	f := &initFlags{projectOnly: true, yes: true, noAutostart: true, noSmart: true}
	detected := false
	for _, name := range initInstallableAdapters() {
		detected = detected || initDetectAdapter(name)
	}
	if !detected {
		f.client = "claude-code"
	}
	return runInit(nil, f)
}

func monoPluginInit(targetDir, name string) error {
	if filepath.Base(targetDir) != name {
		return fmt.Errorf("plugin directory %q does not match the plugin name %q", targetDir, name)
	}
	return pluginsRunInit(name, filepath.Dir(targetDir))
}

func rootPersistentPreRunE(cmd *cobra.Command, args []string) error {
	if !suppressUpdateNotice(cmd) {
		scheduleUpdateCheck()
		cmdKey := noticeCommandTreeKey(cmd)
		maybeSpawnAutoUpdate(cmdKey)
		printUpdateNotice(cmdKey)
	}
	return nil
}

func unknownSubcommandRunE(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return cmd.Help()
	}
	return fmt.Errorf("unknown subcommand %q for %q", args[0], cmd.CommandPath())
}

func failUnknownSubcommands(root *cobra.Command) {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, sub := range c.Commands() {
			if len(sub.Commands()) > 0 && sub.Run == nil && sub.RunE == nil {
				sub.RunE = unknownSubcommandRunE
			}
			walk(sub)
		}
	}
	walk(root)
}

func runRoot(cmd *cobra.Command, args []string) {
	showPostureCard(cmd, args)
}

func topLevelName(cmd *cobra.Command) string {
	name := cmd.Name()
	for c := cmd; c != nil && c.HasParent(); c = c.Parent() {
		if c.Parent() != nil && !c.Parent().HasParent() {
			name = c.Name()
			break
		}
	}
	return name
}

func isSyncSourceHashLeaf(cmd *cobra.Command) bool {
	if cmd == nil || cmd.Name() != "hash" || cmd.Parent() == nil || cmd.Parent().Name() != "allowlist" {
		return false
	}
	flag := cmd.Flags().Lookup("scope")
	return flag != nil && flag.Value.String() == "sync"
}

func suppressUpdateNotice(cmd *cobra.Command) bool {
	return isSyncSourceHashLeaf(cmd)
}

func Execute() int {
	root := newRootCmd()
	installAuditKeyLoader(root, os.Args[1:])
	if err := root.Execute(); err != nil {
		var reported syncHashReportedError
		if errors.As(err, &reported) {
			return 1
		}
		if err.Error() != "" {
			fmt.Fprintln(os.Stderr, "ssg:", err)
		}
		return executeExitCode(err)
	}
	return 0
}

func executeExitCode(err error) int {
	var coder interface{ SSGExitCode() int }
	if errors.As(err, &coder) {
		return coder.SSGExitCode()
	}
	return 1
}
