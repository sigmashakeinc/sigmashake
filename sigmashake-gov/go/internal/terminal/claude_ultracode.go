package terminal

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const claudeSettingsFlag = "--settings"

const UltracodeSettingsName = "claude-ultracode.settings.json"

const ultracodeSettingsBody = `{"ultracode":true}` + "\n"

var UltracodeSettingsDir = func() string { return config.Path("terminal") }

func EnsureClaudeUltracodeSettings() (string, error) {
	dir := UltracodeSettingsDir()
	path := filepath.Join(dir, UltracodeSettingsName)
	if hasControlByte(path) {
		return "", errors.New("ultracode settings: the path has a control character")
	}
	if ultracodeSettingsOK(path) {
		return path, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("ultracode settings: %w", err)
	}
	tmp, err := os.CreateTemp(dir, UltracodeSettingsName+".*.tmp")
	if err != nil {
		return "", fmt.Errorf("ultracode settings: %w", err)
	}
	_, werr := tmp.WriteString(ultracodeSettingsBody)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return "", fmt.Errorf("ultracode settings: write failed: %w", firstErr(werr, cerr))
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		if ultracodeSettingsOK(path) {
			return path, nil
		}
		return "", fmt.Errorf("ultracode settings: %w", err)
	}
	return path, nil
}

func ultracodeSettingsOK(path string) bool {
	f, err := openSettingsFile(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return false
	}
	cur, err := io.ReadAll(io.LimitReader(f, int64(len(ultracodeSettingsBody))+1))
	return err == nil && bytes.Equal(cur, []byte(ultracodeSettingsBody))
}

func ultracodeSettingsPath() string {
	return filepath.Join(UltracodeSettingsDir(), UltracodeSettingsName)
}

func settingsPathEqual(goos, a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if goos == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func isServeSettingsPath(v string) bool {
	return v != "" && settingsPathEqual(runtime.GOOS, v, ultracodeSettingsPath())
}

func claudeArgsHaveServeSettings(args []string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == claudeSettingsFlag && isServeSettingsPath(args[i+1]) {
			return true
		}
	}
	return false
}

func claudeSettingsValue(argv []string, i int, val string, hasEq bool) (v string, used int) {
	if hasEq {
		return val, 0
	}
	if i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "-") {
		return argv[i+1], 1
	}
	return "", 0
}

func firstErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

func (a Agent) WithClaudeSettings(f ShellFamily, path string) Agent {
	if a.ID != claudeAgentID || path == "" {
		return a
	}
	flag := claudeSettingsFlag + " " + QuoteForShell(f, path)
	if strings.Contains(a.Launch, ClaudeRemoteControlFlag) {
		a.Launch = strings.Replace(a.Launch, ClaudeRemoteControlFlag, flag+" "+ClaudeRemoteControlFlag, 1)
	} else {
		a.Launch += " " + flag
	}
	a.serveSettings = true
	return a
}

func (a Agent) withDefaultUltracode(f ShellFamily) Agent {
	if a.ID != claudeAgentID || a.serveSettings {
		return a
	}
	path, err := EnsureClaudeUltracodeSettings()
	if err != nil {
		log.Printf("[terminal] new-session default: ultracode flag not typed: %v", err)
		return a
	}
	return a.WithClaudeSettings(f, path)
}

func (s *Session) NoteClaudeUltracode(on bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.Agent != claudeAgentID || s.agentUltracode == on {
		return
	}
	s.agentUltracode = on
	s.dirty = true
}

func (s *Session) ClaudeUltracodeSnapshot() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.agentUltracode
}

func (s *Session) loadClaudeUltracode(sr sessionRecord) {
	s.agentUltracode = sr.AgentUltracode && sr.Agent == claudeAgentID
}

func (s *Session) claudeAgentWithUltracode(ag Agent) Agent {
	s.snapshotMu.Lock()
	on, args, pref := s.agentUltracode, s.agentArgs, s.ShellPref
	s.snapshotMu.Unlock()
	if ag.ID != claudeAgentID || (!on && !claudeArgsHaveServeSettings(args)) {
		return ag
	}
	path, err := EnsureClaudeUltracodeSettings()
	if err != nil {
		log.Printf("[terminal] session %s: ultracode flag not typed: %v", s.ID, err)
		return ag
	}
	if claudeArgsHaveServeSettings(args) || !on {
		return ag
	}
	return ag.WithClaudeSettings(RunningShellFamily(pref, runtime.GOOS), path)
}

func hasControlByte(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func claudeArgsWithoutLaunchSettings(launchHasServe bool, args []string) []string {
	if !launchHasServe || !claudeArgsHaveServeSettings(args) {
		return args
	}
	return dropServeSettingsPair(args)
}

func dropServeSettingsPair(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		if args[i] == claudeSettingsFlag && i+1 < len(args) && isServeSettingsPath(args[i+1]) {
			i++
			continue
		}
		out = append(out, args[i])
	}
	return out
}

func (s *Session) claudeArgsEnsured(args []string) []string {
	if !claudeArgsHaveServeSettings(args) {
		return args
	}
	_, err := EnsureClaudeUltracodeSettings()
	if err == nil {
		return args
	}
	log.Printf("[terminal] session %s: adopted ultracode settings flag dropped: %v", s.ID, err)
	return dropServeSettingsPair(args)
}
