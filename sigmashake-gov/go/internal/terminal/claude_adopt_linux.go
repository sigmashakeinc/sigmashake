//go:build linux

package terminal

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func probeClaudeSession(s *Session, root, home string) claudeProbe {
	shell := s.ptyPid()
	if shell <= 0 {
		return claudeProbe{}
	}
	if _, err := os.Stat(procPathAt(root, shell, "stat")); err != nil {
		return claudeProbe{}
	}
	if _, err := os.ReadDir(procPathAt(root, shell, "task")); err != nil {
		return claudeProbe{}
	}
	children, comm := procTreeAccessorsAt(root)
	_, cpid := liveAgentPidFromTree(shell, children, comm, claudeCommOnly)
	if cpid == 0 {
		return claudeProbe{status: claudeProbeAbsent}
	}
	return readClaudeProcess(root, home, cpid)
}

func readClaudeProcess(root, home string, pid int) claudeProbe {
	stat, err := readCapped(procPathAt(root, pid, "stat"))
	if err != nil {
		return claudeProbe{}
	}
	start, ok := parseStatStartTime(string(stat))
	if !ok {
		return claudeProbe{}
	}

	args, ok := readClaudeProcessArgs(root, pid)
	if !ok {
		return claudeProbe{}
	}

	environ, err := readCapped(procPathAt(root, pid, "environ"))
	if err != nil {
		return claudeProbe{}
	}
	defaultDir := filepath.Join(home, ".claude")
	cfg, ok := claudeProcessConfigDir(environ, defaultDir)
	if !ok {
		return claudeProbe{}
	}

	sid, state, ok := readClaudeSessionFile(filepath.Join(cfg, "sessions", strconv.Itoa(pid)+".json"), pid, start)
	if !ok {
		return claudeProbe{}
	}
	out := claudeProbe{status: claudeProbeFound, sessionID: sid, busy: state == "busy", state: state, args: args, pid: pid}
	if cfg != defaultDir {
		out.configDir = cfg
	}
	return out
}

func readClaudeProcessArgs(root string, pid int) (args []string, ok bool) {
	cmdline, err := readCapped(procPathAt(root, pid, "cmdline"))
	if err != nil {
		return nil, false
	}
	argv := strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")
	if len(argv) > 0 {
		argv = argv[1:]
	}
	args, interactive := sanitizeClaudeArgs(argv)
	if !interactive {
		return nil, false
	}
	return args, true
}

func claudeProcessConfigDir(environ []byte, defaultDir string) (cfg string, ok bool) {
	if v, set := lookupEnviron(environ, "CLAUDE_CONFIG_DIR"); set && v != "" {
		if !validClaudeConfigDir(v) {
			return "", false
		}
		return v, true
	}
	return defaultDir, true
}

func parseStatStartTime(stat string) (string, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 || i+2 >= len(stat) {
		return "", false
	}
	fields := strings.Fields(stat[i+2:])
	const startIdx = 22 - 3
	if len(fields) <= startIdx {
		return "", false
	}
	return fields[startIdx], true
}
