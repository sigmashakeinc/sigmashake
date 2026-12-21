//go:build linux

package terminal

import (
	"os"
	"strconv"
	"strings"
)

func platformPurgeClaudeProcs(root string) ([]purgeProc, bool) {
	if root == "" {
		root = "/proc"
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, false
	}
	var procs []purgeProc
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		raw, err := readCapped(procPathAt(root, pid, "cmdline"))
		if err != nil || len(raw) == 0 {
			continue
		}
		cl := string(raw)
		if claudeCmdlineIsClaude(cl) || claudeCommMatches(readProcCommAt(root, pid)) {
			procs = append(procs, purgeProc{pid: pid, argv: strings.Split(strings.TrimRight(cl, "\x00"), "\x00")})
		}
	}
	return procs, true
}
