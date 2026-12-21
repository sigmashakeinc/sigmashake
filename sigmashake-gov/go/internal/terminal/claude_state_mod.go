package terminal

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	_ "embed"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const EnvClaudeStateMod = "SSG_CLAUDE_STATE_MOD"

const EnvTerminalSessionID = "SSG_TERMINAL_SESSION_ID"

const claudePluginDirFlag = "--plugin-dir"

const claudeModName = "ssg-terminal-state"

//go:embed claude_state_mod_assets/plugin.json
var claudeModPluginJSON []byte

//go:embed claude_state_mod_assets/hooks.json.tmpl
var claudeModHooksTmpl string

const claudeModBinPlaceholder = "__SSG_BIN__"

var claudeMod struct {
	mu  sync.RWMutex
	dir string
}

func ClaudeStateModEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvClaudeStateMod))) {
	case "0", "false", "off", "no":
		return false
	}
	return true
}

func ClaudeStateModDir() string {
	if !ClaudeStateModEnabled() {
		return ""
	}
	claudeMod.mu.RLock()
	defer claudeMod.mu.RUnlock()
	return claudeMod.dir
}

func setClaudeStateModDir(dir string) {
	claudeMod.mu.Lock()
	claudeMod.dir = dir
	claudeMod.mu.Unlock()
}

func renderClaudeStateHooks(ssgBin string) ([]byte, error) {
	q, err := json.Marshal(ssgBin)
	if err != nil {
		return nil, err
	}
	out := []byte(strings.ReplaceAll(claudeModHooksTmpl, claudeModBinPlaceholder, string(q)))
	var probe struct {
		Hooks map[string]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(out, &probe); err != nil || len(probe.Hooks) == 0 {
		return nil, fmt.Errorf("claude state mod: hooks template is not valid JSON: %v", err)
	}
	return out, nil
}

func writeFileIfChanged(path string, data []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmpName, 0o644)
	}
	if werr == nil {
		werr = os.Rename(tmpName, path)
	}
	if werr != nil {
		_ = os.Remove(tmpName)
		return werr
	}
	return nil
}

func InstallClaudeStateMod() (string, error) {
	setClaudeStateModDir("")
	if !ClaudeStateModEnabled() {
		return "", nil
	}
	dir, err := installClaudeStateMod()
	if err != nil {
		log.Printf("[terminal/claude-mod] not loaded: %v", err)
		return "", err
	}
	setClaudeStateModDir(dir)
	return dir, nil
}

func installClaudeStateMod() (string, error) {
	ssgBin, err := resolveSsgBin()
	if err != nil {
		return "", fmt.Errorf("resolve ssg binary: %w", err)
	}
	dir := claudeModDirFor(config.Dir(), ssgBin)
	if _, ok := claudeModDirArg(dir); !ok {
		return "", fmt.Errorf("plugin dir %q cannot be quoted for every shell", dir)
	}
	hooks, err := renderClaudeStateHooks(ssgBin)
	if err != nil {
		return "", err
	}
	werr := writeFileIfChanged(filepath.Join(dir, ".claude-plugin", "plugin.json"), claudeModPluginJSON)
	if werr != nil {
		werr = fmt.Errorf("write plugin.json: %w", werr)
	} else if werr = writeFileIfChanged(filepath.Join(dir, "hooks", "hooks.json"), hooks); werr != nil {
		werr = fmt.Errorf("write hooks.json: %w", werr)
	}
	if werr != nil {
		if claudeModDirUsable(dir) {
			log.Printf("[terminal/claude-mod] %v; keeping the existing %s", werr, dir)
			return dir, nil
		}
		return "", werr
	}
	return dir, nil
}

func claudeModDirFor(dataDir, ssgBin string) string {
	sum := sha256.Sum256([]byte(ssgBin))
	return filepath.Join(dataDir, "claude-mods", claudeModName+"-"+hex.EncodeToString(sum[:6]))
}

func claudeModDirUsable(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, ".claude-plugin", "plugin.json")); err != nil {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(dir, "hooks", "hooks.json"))
	if err != nil {
		return false
	}
	var h claudeModHooksFile
	if json.Unmarshal(raw, &h) != nil || len(h.Hooks) == 0 {
		return false
	}
	return claudeModHookCommandsExist(&h)
}

type claudeModHooksFile struct {
	Hooks map[string][]struct {
		Hooks []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	} `json:"hooks"`
}

func claudeModHookCommandsExist(h *claudeModHooksFile) bool {
	for _, groups := range h.Hooks {
		for _, g := range groups {
			for _, hk := range g.Hooks {
				if !claudeModCommandExists(hk.Command) {
					return false
				}
			}
		}
	}
	return true
}

func claudeModCommandExists(cmd string) bool {
	if cmd == "" {
		return false
	}
	_, err := os.Stat(cmd)
	return err == nil
}

func claudeModDirArg(dir string) (string, bool) { return claudeModDirArgFor(runtime.GOOS, dir) }

func claudeModDirArgFor(goos, dir string) (string, bool) {
	if dir == "" || len(dir) > 1024 {
		return "", false
	}
	if strings.Contains(dir, "  ") {
		return "", false
	}
	needs, ok := claudeModDirNeedsQuote(goos, dir)
	if !ok {
		return "", false
	}
	if !needs {
		return dir, true
	}
	return claudeModQuoteDir(goos, dir)
}

func claudeModDirNeedsQuote(goos, dir string) (needs, ok bool) {
	for _, r := range dir {
		if r < 0x20 || r == 0x7f {
			return false, false
		}
		if !claudeModPlainRune(r, goos) {
			needs = true
		}
	}
	return needs, true
}

func claudeModPlainRune(r rune, goos string) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
		r == '_', r == '.', r == '/', r == ':', r == '@', r == '+', r == '=', r == '-':
		return true
	case r == '\\' && goos == "windows":
		return true
	}
	return false
}

func claudeModQuoteDir(goos, dir string) (string, bool) {
	if goos == "windows" {
		if strings.ContainsAny(dir, "\"$%^&|<>()!`") {
			return "", false
		}
		return `"` + dir + `"`, true
	}
	if strings.Contains(dir, "'") {
		return "", false
	}
	return "'" + dir + "'", true
}

func claudeLaunchWithMod(launch string) string {
	dir := ClaudeStateModDir()
	if dir == "" || strings.Contains(launch, claudePluginDirFlag) {
		return launch
	}
	arg, ok := claudeModDirArg(filepath.Clean(dir) + "/")
	if !ok {
		return launch
	}
	prog, rest, found := strings.Cut(launch, " ")
	if !found {
		return prog + " " + claudePluginDirFlag + " " + arg
	}
	return prog + " " + claudePluginDirFlag + " " + arg + " " + rest
}
