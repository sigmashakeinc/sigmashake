//go:build darwin

package terminal

import (
	"os"
	"path/filepath"
	"strconv"
)

const acceptProbeImplemented = true

func probeAcceptClaudePid(s *Session, _, _ string) int {
	shell := s.ptyPid()
	if shell <= 0 {
		return 0
	}
	table, err := darwinProcTable()
	if err != nil {
		return 0
	}
	if _, ok := table[shell]; !ok {
		return 0
	}
	children, comm := darwinTreeAccessors(table)
	_, cpid := liveAgentPidFromTree(shell, children, comm, claudeCommOnly)
	return cpid
}

func probeAcceptSession(s *Session, _, home string) acceptProbe {
	shell := s.ptyPid()
	if shell <= 0 {
		return acceptProbe{}
	}
	table, err := darwinProcTable()
	if err != nil {
		return acceptProbe{}
	}
	if _, ok := table[shell]; !ok {
		return acceptProbe{}
	}
	children, comm := darwinTreeAccessors(table)
	_, cpid := liveAgentPidFromTree(shell, children, comm, claudeCommOnly)
	if cpid == 0 {
		return acceptProbe{}
	}
	proc, ok := table[cpid]
	if !ok {
		return acceptProbe{}
	}
	cp := readClaudeProcess(home, proc)
	if cp.status != claudeProbeFound {
		return acceptProbe{}
	}
	cfg := cp.configDir
	if cfg == "" {
		cfg = filepath.Join(home, ".claude")
	}
	fi, err := os.Stat(filepath.Join(cfg, "sessions", strconv.Itoa(cpid)+".json"))
	if err != nil {
		return acceptProbe{}
	}
	return acceptProbe{
		state:     cp.state,
		sessionID: cp.sessionID,
		key:       acceptProbeKey(cp.state, cp.sessionID, cpid, fi.ModTime().UnixNano()),
		configDir: cfg,
	}
}
