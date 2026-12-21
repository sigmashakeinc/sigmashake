package terminal

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

var ErrCreateEnv = errors.New("terminal: invalid env")

var ErrCreateDir = errors.New("terminal: start directory is not a directory")

const (
	EnvSeatRole = "SSG_SEAT_ROLE"
	EnvSeatID   = "SSG_SEAT_ID"
	EnvTmpDir   = "TMPDIR"

	EnvBuildGateTestSlots    = "BUILD_GATE_TEST_SLOTS"
	EnvWorkflowMaxAgents     = claudeAgentBudgetEnv
	EnvMaxSubagentSpawnDepth = "CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH"
)

var createEnvCountMax = map[string]int{
	EnvBuildGateTestSlots:    16,
	EnvWorkflowMaxAgents:     16,
	EnvMaxSubagentSpawnDepth: 8,
}

func parseCreateEnvCount(val string, max int) (int, bool) {
	if len(val) == 0 || len(val) > 2 || val[0] < '1' || val[0] > '9' {
		return 0, false
	}
	n := int(val[0] - '0')
	if len(val) == 2 {
		if val[1] < '0' || val[1] > '9' {
			return 0, false
		}
		n = n*10 + int(val[1]-'0')
	}
	return n, n <= max
}

const maxSeatIDLen = 128

func validSeatIDChar(c rune) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' ||
		c == '@' || c == '.' || c == '_' || c == '-'
}

func validateCreateEnvCount(key, val string, max int) error {
	if _, ok := parseCreateEnvCount(val, max); !ok {
		return fmt.Errorf("%w: %s must be a whole number from 1 to %d with no sign, no leading zero and no space", ErrCreateEnv, key, max)
	}
	return nil
}

func validateCreateEnvValue(key, val string, checkDir bool) error {
	if max, ok := createEnvCountMax[key]; ok {
		return validateCreateEnvCount(key, val, max)
	}
	switch key {
	case EnvSeatRole:
		if val != "coder" && val != "manager" {
			return fmt.Errorf("%w: %s must be coder or manager", ErrCreateEnv, key)
		}
	case EnvSeatID:
		if len(val) == 0 || len(val) > maxSeatIDLen || strings.ContainsFunc(val, func(c rune) bool { return !validSeatIDChar(c) }) {
			return fmt.Errorf("%w: %s must be 1 to %d characters of A-Z a-z 0-9 @ . _ -", ErrCreateEnv, key, maxSeatIDLen)
		}
	case EnvTmpDir:
		return validateCreateTmpDir(val, checkDir)
	default:
		return fmt.Errorf("%w: key %q is not allowed", ErrCreateEnv, key)
	}
	return nil
}

func validateCreateTmpDir(val string, checkDir bool) error {
	if strings.ContainsFunc(val, unicode.IsControl) {
		return fmt.Errorf("%w: %s contains control characters", ErrCreateEnv, EnvTmpDir)
	}
	if !filepath.IsAbs(val) {
		return fmt.Errorf("%w: %s must be an absolute path", ErrCreateEnv, EnvTmpDir)
	}
	if createTmpDirHasDotDot(val) {
		return fmt.Errorf("%w: %s must not contain ..", ErrCreateEnv, EnvTmpDir)
	}
	if !checkDir {
		return nil
	}
	return checkCreateTmpDirNode(val)
}

func createTmpDirHasDotDot(val string) bool {
	for _, part := range strings.FieldsFunc(val, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return true
		}
	}
	return false
}

func checkCreateTmpDirNode(val string) error {
	fi, err := os.Lstat(val)
	if err != nil {
		return fmt.Errorf("%w: %s %q is not an existing directory", ErrCreateEnv, EnvTmpDir, val)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s %q is a symbolic link", ErrCreateEnv, EnvTmpDir, val)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%w: %s %q is not an existing directory", ErrCreateEnv, EnvTmpDir, val)
	}
	if !dirOwnedByDaemonUser(fi) {
		return fmt.Errorf("%w: %s %q is not owned by the daemon user", ErrCreateEnv, EnvTmpDir, val)
	}
	if dirWritableByOthers(fi) {
		return fmt.Errorf("%w: %s %q is writable by group or others", ErrCreateEnv, EnvTmpDir, val)
	}
	return nil
}

func ValidateCreateEnv(in map[string]string) (map[string]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if err := validateCreateEnvValue(k, v, true); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}

func overlayCreateEnv(env []string, m map[string]string, id string) []string {
	if len(m) == 0 {
		return env
	}
	keys := make([]string, 0, len(m))
	for k, v := range m {
		if err := validateCreateEnvValue(k, v, true); err != nil {
			log.Printf("[terminal/env] session %s: %s dropped: %v", id, k, err)
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(env)+len(keys))
next:
	for _, kv := range env {
		for _, k := range keys {
			if len(kv) > len(k) && kv[len(k)] == '=' && strings.EqualFold(kv[:len(k)], k) {
				continue next
			}
		}
		out = append(out, kv)
	}
	for _, k := range keys {
		out = append(out, k+"="+m[k])
	}
	return out
}

func (s *Session) CreateEnv() map[string]string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return copyCreateEnv(s.createEnv)
}

func (s *Session) WindowAgentBudget() int {
	s.snapshotMu.Lock()
	v, ok := s.createEnv[EnvWorkflowMaxAgents]
	s.snapshotMu.Unlock()
	if !ok {
		return 0
	}
	if n, ok := parseCreateEnvCount(v, createEnvCountMax[EnvWorkflowMaxAgents]); ok {
		return n
	}
	return 0
}

func (s *Session) WithWindowAgentBudget(f ShellFamily, cmd string) string {
	if s.AgentSnapshot() != claudeAgentID {
		return cmd
	}
	n := s.WindowAgentBudget()
	if n <= 0 {
		return cmd
	}
	return claudeAgentBudgetCommand(f, n, cmd)
}

func (s *Session) noteCreateEnv(m map[string]string) {
	s.createEnv = copyCreateEnv(m)
}

func (s *Session) loadCreateEnv(sr sessionRecord) {
	for k, v := range sr.Env {
		if validateCreateEnvValue(k, v, false) != nil {
			continue
		}
		if s.createEnv == nil {
			s.createEnv = make(map[string]string, len(sr.Env))
		}
		s.createEnv[k] = v
	}
}

func copyCreateEnv(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
