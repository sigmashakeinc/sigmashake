package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

func GrokAliasTool(tool string) string {
	switch strings.ToLower(tool) {
	case "run_terminal_command", "bash", "shell":
		return "Bash"
	case "search_replace", "write", "edit", "multiedit":
		return "Write"
	case "read_file", "read":
		return "Read"
	case "grep":
		return "Grep"
	case "list_dir", "listdir", "glob":
		return "Glob"
	case "spawn_subagent", "task":
		return "Task"
	case "web_search", "websearch":
		return "WebSearch"
	case "web_fetch", "webfetch", "open_page":
		return "WebFetch"
	default:
		return tool
	}
}

func GrokBotAliasTool(tool string) string {
	switch strings.ToLower(tool) {
	case "shell", "awaitshell":
		return "Bash"
	case "copyfrombox", "copy_from_box", "copytobox", "copy_to_box",
		"copy_file", "copyfile":
		return "Write"
	case "write", "edit", "multiedit":
		return "Write"
	case "read":
		return "Read"
	case "webfetch", "websearch", "webbrowse", "browser", "computeruse":
		return "WebFetch"
	default:
		return GrokAliasTool(tool)
	}
}

func GrokBotMapDestPath(tool string, input json.RawMessage) json.RawMessage {
	if len(input) == 0 {
		return json.RawMessage("{}")
	}
	var m map[string]any
	if err := json.Unmarshal(input, &m); err != nil || m == nil {
		return input
	}
	if dest := grokBotDest(strings.ToLower(tool), m); dest != "" {
		if _, ok := m["file_path"]; !ok {
			m["file_path"] = dest
		}
		if _, ok := m["path"]; !ok {
			m["path"] = dest
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return input
	}
	return b
}

func grokBotDest(lower string, m map[string]any) string {
	switch lower {
	case "copyfrombox", "copy_from_box", "write":
		return firstString(m, "computer_path", "file_path", "path", "dest", "destination")
	case "copytobox", "copy_to_box":
		return firstString(m, "box_path", "file_path", "path", "dest", "destination")
	}
	return firstString(m, "file_path", "path", "computer_path", "box_path")
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

const TerminalEvalFlagName = "ssg-eval-terminal"

const terminalPrefsEvalKey = "ssg_eval_terminal"

func TerminalEvalFlagPath() string { return config.Path(TerminalEvalFlagName) }

func TerminalEvalEnabled() bool {
	raw, err := os.ReadFile(TerminalEvalFlagPath())
	if err != nil {
		return terminalEvalEnabledFromPrefs()
	}
	return parseTerminalEvalFlag(string(raw))
}

func WriteTerminalEvalEnabled(on bool) error {
	path := TerminalEvalFlagPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	val := "off\n"
	if on {
		val = "on\n"
	}
	return os.WriteFile(path, []byte(val), 0o644)
}

func ShouldSkipGrokTerminalEval(client, tool string) bool {
	if TerminalEvalEnabled() {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(client)) {
	case "grok", "grok-bot":
	default:
		return false
	}
	return GrokBotAliasTool(tool) == "Bash"
}

func parseTerminalEvalFlag(raw string) bool {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return false
	}
	switch v {
	case "off", "0", "false", "no":
		return false
	default:
		return true
	}
}

func terminalEvalEnabledFromPrefs() bool {
	candidates := []string{
		filepath.Join(config.Dir(), "terminal", "prefs.json"),
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".sigmashake", "terminal", "prefs.json"))
	}
	for _, path := range candidates {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var doc struct {
			Prefs map[string]json.RawMessage `json:"prefs"`
		}
		if json.Unmarshal(raw, &doc) != nil || doc.Prefs == nil {
			continue
		}
		val, ok := doc.Prefs[terminalPrefsEvalKey]
		if !ok {
			continue
		}
		var b bool
		if json.Unmarshal(val, &b) == nil {
			return b
		}
		var s string
		if json.Unmarshal(val, &s) == nil {
			return parseTerminalEvalFlag(s)
		}
	}
	return false
}
