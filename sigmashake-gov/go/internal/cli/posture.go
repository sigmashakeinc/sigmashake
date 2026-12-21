package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

func showPostureCard(_ *cobra.Command, _ []string) {
	cwd, _ := os.Getwd()
	rulesDir := findRulesDir(cwd)
	initialized := rulesDir != ""

	if !initialized {
		fmt.Fprintln(os.Stderr, "ssg: not initialized in this project")
		fmt.Fprintln(os.Stderr, "Run: ssg init")
		osExit(1)
	}

	mode := readModeState()
	modeLabel := map[string]string{
		"on":    "ON",
		"soft":  "SOFT",
		"audit": "AUDIT",
		"off":   "OFF",
	}[mode]
	if modeLabel == "" {
		modeLabel = "ON"
	}

	ruleCount, _ := countRules(cwd)

	daemonState, _ := probeDaemonTri(false)
	daemonStr := "stopped"
	switch daemonState {
	case daemonProbeUp:
		daemonStr = "running"
	case daemonProbeUnclear:
		daemonStr = "not reachable"
	}

	fmt.Fprintf(os.Stdout, "ssg  mode:%s  rules:%d  daemon:%s\n", modeLabel, ruleCount, daemonStr)
	fmt.Fprintln(os.Stdout, "Run `ssg status` for full details, `ssg --help` for commands.")
}
