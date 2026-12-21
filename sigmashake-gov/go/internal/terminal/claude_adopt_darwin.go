//go:build darwin

package terminal

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

var darwinProcArgs = func(pid int) ([]byte, error) { return unix.SysctlRaw("kern.procargs2", pid) }

const psStartLayout = "Mon Jan _2 15:04:05 2006"

func probeClaudeSession(s *Session, _, home string) claudeProbe {
	shell := s.ptyPid()
	if shell <= 0 {
		return claudeProbe{}
	}
	table, err := darwinProcTable()
	if err != nil {
		return claudeProbe{}
	}
	if _, ok := table[shell]; !ok {
		return claudeProbe{}
	}
	children, comm := darwinTreeAccessors(table)
	_, cpid := liveAgentPidFromTree(shell, children, comm, claudeCommOnly)
	if cpid == 0 {
		return claudeProbe{status: claudeProbeAbsent}
	}
	return readClaudeProcess(home, table[cpid])
}

func readClaudeProcess(home string, p darwinProc) claudeProbe {
	blob, err := darwinProcArgs(p.pid)
	if err != nil {
		return claudeProbe{}
	}
	argv, environ, ok := parseProcArgs2(blob)
	if !ok {
		return claudeProbe{}
	}
	args, interactive := sanitizeClaudeArgs(argv[1:])
	if !interactive {
		return claudeProbe{}
	}

	defaultDir := filepath.Join(home, ".claude")
	cfg := defaultDir
	if v, set := lookupEnviron(environ, "CLAUDE_CONFIG_DIR"); set && v != "" {
		if !validClaudeConfigDir(v) {
			return claudeProbe{}
		}
		cfg = v
	}

	sid, state, ok := readClaudeSessionFile(filepath.Join(cfg, "sessions", strconv.Itoa(p.pid)+".json"), p.pid,
		p.start.UTC().Format(psStartLayout), p.start.In(time.Local).Format(psStartLayout))
	if !ok {
		return claudeProbe{}
	}
	out := claudeProbe{status: claudeProbeFound, sessionID: sid, busy: state == "busy", state: state, args: args, pid: p.pid}
	if cfg != defaultDir {
		out.configDir = cfg
	}
	return out
}

func parseProcArgs2(b []byte) (argv []string, environ []byte, ok bool) {
	if len(b) < 4 {
		return nil, nil, false
	}
	argc := int(int32(binary.NativeEndian.Uint32(b)))
	rest := b[4:]
	if argc < 1 || argc > len(rest) {
		return nil, nil, false
	}
	i := 0
	for i < len(rest) && rest[i] != 0 {
		i++
	}
	for i < len(rest) && rest[i] == 0 {
		i++
	}
	rest = rest[i:]
	for n := 0; n < argc; n++ {
		end := bytes.IndexByte(rest, 0)
		if end < 0 {
			return nil, nil, false
		}
		argv = append(argv, string(rest[:end]))
		rest = rest[end+1:]
	}
	return argv, rest, true
}
