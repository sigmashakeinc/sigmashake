//go:build linux

package terminal

import (
	"os"
	"path/filepath"
	"strconv"
)

const acceptProbeImplemented = true

func probeAcceptClaudePid(s *Session, root, _ string) int {
	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	p, ok := pty.(pidder)
	if !ok || p.Pid() <= 0 {
		return 0
	}
	shell := p.Pid()
	if _, err := os.Stat(procPathAt(root, shell, "stat")); err != nil {
		return 0
	}
	children, comm := procTreeAccessorsAt(root)
	_, cpid := liveAgentPidFromTree(shell, children, comm, claudeCommOnly)
	return cpid
}

func probeAcceptSession(s *Session, root, home string) acceptProbe {
	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	p, ok := pty.(pidder)
	if !ok {
		return acceptProbe{}
	}
	shell := p.Pid()
	if shell <= 0 {
		return acceptProbe{}
	}
	if _, err := os.Stat(procPathAt(root, shell, "stat")); err != nil {
		return acceptProbe{}
	}
	if _, err := os.ReadDir(procPathAt(root, shell, "task")); err != nil {
		return acceptProbe{}
	}
	children, comm := procTreeAccessorsAt(root)
	_, cpid := liveAgentPidFromTree(shell, children, comm, claudeCommOnly)
	if cpid == 0 {
		return acceptProbe{}
	}
	cp := readClaudeProcess(root, home, cpid)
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
