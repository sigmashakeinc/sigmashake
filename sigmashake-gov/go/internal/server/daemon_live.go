package server

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/pathfix"
)

func dialDaemonCmd(cmd string) map[string]any {
	snap, _, _ := dialDaemonCmdState(cmd)
	return snap
}

var daemonCmdDial = config.DialDaemon

func dialDaemonCmdState(cmd string) (map[string]any, config.SocketState, string) {
	sock := config.ResolveDaemonSocket()
	conn, err := daemonCmdDial(sock, 1500*time.Millisecond)
	if err != nil {
		if class, why := config.ClassifyDialError(sock, err); class == config.DialNotOurs {
			return nil, config.SocketUnclear, why
		}
		return nil, config.SocketDead, ""
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(1500 * time.Millisecond))
	if _, err := conn.Write([]byte(`{"__cmd":"` + cmd + `"}` + "\n")); err != nil {
		return nil, config.SocketLive, ""
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return nil, config.SocketLive, ""
	}
	var snap map[string]any
	if json.Unmarshal(line, &snap) != nil {
		return nil, config.SocketLive, ""
	}
	return snap, config.SocketLive, ""
}

func queryDaemonMetricsState() (map[string]any, config.SocketState, string) {
	snap, state, why := dialDaemonCmdState("metrics")
	if snap == nil {
		return nil, state, why
	}
	if _, ok := snap["uptime_ms"]; !ok {
		return nil, state, why
	}
	return snap, state, why
}

func queryDaemonEvalObservability() map[string]any {
	snap := dialDaemonCmd("eval_observability")
	if snap == nil {
		return nil
	}
	if ok, _ := snap["ok"].(bool); !ok {
		return nil
	}
	return snap
}

func supervisedDaemonLiveness() (alive, unclear bool, why string) {
	snap, state, why := queryDaemonMetricsState()
	if snap != nil {
		return true, false, ""
	}
	_, alive = statsPidAlive(config.DaemonPIDPath())
	if state == config.SocketUnclear {
		return alive, true, why
	}
	return alive, false, ""
}

func supervisedDaemonAlive() bool {
	alive, _, _ := supervisedDaemonLiveness()
	return alive
}

func resolveDaemonStatus(storeStatus string) string {
	snap, state, _ := queryDaemonMetricsState()
	if snap != nil {
		return daemonReplyStatus(snap)
	}
	return daemonNoReplyStatus(state, storeStatus)
}

func daemonReplyStatus(snap map[string]any) string {
	if deg, _ := snap["degraded"].(bool); deg {
		return "degraded"
	}
	return "running"
}

func daemonNoReplyStatus(state config.SocketState, storeStatus string) string {
	if state == config.SocketUnclear {
		return "degraded"
	}
	if state == config.SocketLive && (storeStatus == "" || storeStatus == "starting") {
		return "degraded"
	}
	if storeStatus == "" || storeStatus == "starting" || (storeStatus == "running" && state == config.SocketDead) {
		return "stopped"
	}
	return storeStatus
}

type adapterDef struct {
	id          string
	display     string
	vendor      string
	tagline     string
	accent      string
	glyph       string
	recommended bool
	detect      func(home, cwd string) bool
	healthCheck func(home, cwd string) bool
}

func adapterHasBin(name string) bool { _, err := pathfix.LookPath(name); return err == nil }
func adapterExists(p string) bool    { _, err := os.Stat(p); return err == nil }

func opencodeConfigDir(home string) string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "opencode")
	}
	if home == "" {
		home = config.Home()
	}
	return filepath.Join(home, ".config", "opencode")
}

func opencodeConfigHasGovernanceMCP(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	stripped, ok := hpStripJSONC(string(raw))
	if !ok {
		return false
	}
	var doc map[string]any
	if json.Unmarshal([]byte(stripped), &doc) != nil {
		return false
	}
	mcp, mcpOK := doc["mcp"].(map[string]any)
	if !mcpOK {
		return false
	}
	entry, ok := mcp["ssg-governance"].(map[string]any)
	if !ok {
		return false
	}
	if enabled, ok := entry["enabled"].(bool); ok && !enabled {
		return false
	}
	return true
}

func opencodePluginPresent(configDir string) (present, pluralFound, singularFound bool) {
	pluralFound = adapterExists(filepath.Join(configDir, "plugins", "ssg-governance.js"))
	singularFound = adapterExists(filepath.Join(configDir, "plugin", "ssg-governance.js"))
	return pluralFound || singularFound, pluralFound, singularFound
}

func opencodeGovernanceInstalled(home string) bool {
	dir := opencodeConfigDir(home)
	if present, _, _ := opencodePluginPresent(dir); !present {
		return false
	}
	return opencodeConfigHasGovernanceMCP(filepath.Join(dir, "opencode.jsonc")) ||
		opencodeConfigHasGovernanceMCP(filepath.Join(dir, "opencode.json"))
}

var adapterMetaDefs = []adapterDef{
	{
		id: "claude-code", display: "Claude Code", vendor: "Anthropic",
		tagline:     "Anthropic’s terminal-native coding agent. Hooks + permissions wire into ~/.claude/settings.json.",
		accent:      "#d97706",
		glyph:       "\n      <path d=\"M12 3l1.5 4.2L18 8.5l-4.2 1.6L12 14l-1.8-3.9L6 8.5l4.5-1.3L12 3z\" />\n      <path d=\"M18.5 14.8l.8 2 2 .8-2 .8-.8 2-.8-2-2-.8 2-.8.8-2z\" />\n      <path d=\"M5.5 15.5l.5 1.4 1.4.6-1.4.5-.5 1.5-.6-1.5-1.4-.5 1.4-.6.6-1.4z\" />\n    ",
		recommended: true,
		detect: func(home, _ string) bool {
			return adapterHasBin("claude") || adapterExists(filepath.Join(home, ".claude"))
		},
		healthCheck: func(_, _ string) bool {
			return adapterHasBin("claude")
		},
	},
	{
		id: "cursor", display: "Cursor", vendor: "Anysphere",
		tagline: "AI-first IDE forked from VS Code. SSG enforces guardrails on Cursor’s agent actions and slash commands.",
		accent:  "#a3a3a3",
		glyph:   "\n      <path d=\"M5 3l13 9-6.4 1.6L9 21 5 3z\" />\n    ",
		detect: func(home, _ string) bool {
			return adapterExists(filepath.Join(home, ".cursor"))
		},
	},
	{
		id: "grok", display: "Grok Build", vendor: "xAI",
		tagline: "xAI’s Grok coding agent. SSG gates PreToolUse via `ssg hook grok` and the ssg-governance MCP server.",
		accent:  "#e7e5e4",
		glyph:   "\n      <path d=\"M4 12h16\" />\n      <path d=\"M12 4v16\" />\n      <path d=\"M7 7l10 10\" />\n      <path d=\"M17 7L7 17\" />\n    ",
		detect: func(home, _ string) bool {
			return adapterHasBin("grok") || adapterExists(filepath.Join(home, ".grok"))
		},
	},
	{
		id: "grok-bot", display: "Grok Bot", vendor: "xAI / Cursor",
		tagline: "Cursor-hosted Grok Bot (unhooked). Shell / CopyFromBox never hit Claude PreToolUse — SSG gates via `ssg hook grok-bot`, Cursor hooks.json (failClosed), and MCP ssg-governance-grok-bot.",
		accent:  "#e7e5e4",
		glyph:   "\n      <path d=\"M4 12h16\" />\n      <path d=\"M12 4v16\" />\n      <path d=\"M7 7l10 10\" />\n      <path d=\"M17 7L7 17\" />\n    ",
		detect: func(home, _ string) bool {
			return os.Getenv("GROK_BOT") != "" || adapterExists(filepath.Join(home, ".cursor"))
		},
	},
	{
		id: "copilot", display: "GitHub Copilot", vendor: "GitHub",
		tagline: "VS Code’s agent mode. SSG inspects tool calls before they hit the file system or terminal.",
		accent:  "#a78bfa",
		glyph:   "\n      <path d=\"M4 14c0-2 1-5 3-6.5 1.5-1 3-1 5-1s3.5 0 5 1c2 1.5 3 4.5 3 6.5v3a3 3 0 0 1-3 3H7a3 3 0 0 1-3-3v-3z\" />\n      <circle cx=\"9\" cy=\"14\" r=\"1.2\" />\n      <circle cx=\"15\" cy=\"14\" r=\"1.2\" />\n      <path d=\"M12 4v3\" />\n    ",
		detect: func(home, _ string) bool {
			return adapterHasBin("code") || adapterHasBin("code.cmd") ||
				adapterExists(filepath.Join(home, ".vscode"))
		},
		healthCheck: func(_, _ string) bool {
			return adapterHasBin("code") || adapterHasBin("code.cmd")
		},
	},
	{
		id: "codex", display: "ChatGPT (Codex)", vendor: "OpenAI",
		tagline: "OpenAI’s coding agent. SSG gates Codex’s shell, file-patch, and web-search tool calls through the ssg-governance MCP server.",
		accent:  "#10b981",
		glyph:   "\n      <circle cx=\"12\" cy=\"12\" r=\"9\" />\n      <path d=\"M12 3a9 9 0 0 1 0 18M12 3a9 9 0 0 0 0 18\" />\n      <path d=\"M3 12h18\" />\n    ",
		detect: func(home, _ string) bool {
			return adapterHasBin("codex") || adapterExists(filepath.Join(home, ".codex"))
		},
		healthCheck: func(_, _ string) bool {
			return adapterHasBin("codex")
		},
	},
	{
		id: "antigravity", display: "Antigravity", vendor: "Google",
		tagline: "Google’s agentic IDE and CLI (agy) — successor to Gemini CLI. SSG governs the agent tray’s tool calls and the agy CLI’s shell/file/network tool calls alike.",
		accent:  "#fb7185",
		glyph:   "\n      <path d=\"M12 3v14\" />\n      <path d=\"M6 9l6-6 6 6\" />\n      <path d=\"M4 21h16\" />\n    ",
		detect: func(home, _ string) bool {
			if adapterExists(filepath.Join(home, ".gemini", "antigravity")) {
				return true
			}
			if adapterHasBin("agy") {
				return true
			}
			if adapterExists(filepath.Join(home, ".local", "bin", "agy")) {
				return true
			}
			if adapterExists(filepath.Join(home, ".gemini", "antigravity-cli")) {
				return true
			}
			if ad := os.Getenv("APPDATA"); ad != "" && adapterExists(filepath.Join(ad, "Google", "Antigravity")) {
				return true
			}
			if ld := os.Getenv("LOCALAPPDATA"); ld != "" && adapterExists(filepath.Join(ld, "Google", "Antigravity")) {
				return true
			}
			return false
		},
	},
	{
		id: "pi", display: "Pi", vendor: "Inflection",
		tagline: "Conversational coding harness. SSG governs Pi via shell + Node/Python hooks and the ssg-governance MCP server.",
		accent:  "#c084fc",
		glyph:   "\n      <path d=\"M4 7h16\" />\n      <path d=\"M8 7v13\" />\n      <path d=\"M16 7v10c0 2 1 3 3 3\" />\n      <path d=\"M11 13c-.5 4-2 7-4 7\" />\n    ",
		detect: func(home, _ string) bool {
			return adapterHasBin("pi") || adapterExists(filepath.Join(home, ".pi"))
		},
		healthCheck: func(_, _ string) bool {
			return adapterHasBin("pi")
		},
	},
	{
		id: "aider", display: "Aider", vendor: "paul-gauthier",
		tagline: "Terminal pair-programming with git-aware edits. SSG wraps aider’s shell and runtime so every command and edit is governed.",
		accent:  "#f97316",
		glyph:   "\n      <path d=\"M4 20l8-16 8 16\" />\n      <path d=\"M7.5 14h9\" />\n    ",
		detect: func(_, _ string) bool {
			return adapterHasBin("aider")
		},
	},
	{
		id: "opencode", display: "OpenCode", vendor: "opencode-ai",
		tagline: "Open-source coding TUI with first-class MCP. SSG registers the ssg-governance MCP server so opencode calls ssg_evaluate before every tool.",
		accent:  "#22d3ee",
		glyph:   "\n      <rect x=\"3\" y=\"5\" width=\"18\" height=\"14\" rx=\"2\" />\n      <path d=\"M8 10l-2 2 2 2\" />\n      <path d=\"M16 10l2 2-2 2\" />\n      <path d=\"M14 9l-4 6\" />\n    ",
		detect: func(home, _ string) bool {
			return adapterHasBin("opencode") ||
				adapterExists(filepath.Join(home, ".config", "opencode")) ||
				adapterExists(filepath.Join(home, ".local", "share", "opencode"))
		},
		healthCheck: func(home, _ string) bool {
			return adapterHasBin("opencode") && opencodeGovernanceInstalled(home)
		},
	},
	{
		id: "replit", display: "Replit", vendor: "Replit",
		tagline: "Cloud IDE + Agent. SSG ships a one-click MCP install link so the Replit Agent calls ssg_evaluate before every tool.",
		accent:  "#f26207",
		glyph:   "\n      <path d=\"M5 4h6v6H5z\" />\n      <path d=\"M11 10h6v6h-6z\" />\n      <path d=\"M5 16h6v4H5z\" />\n    ",
		detect: func(_, cwd string) bool {
			if os.Getenv("REPL_ID") != "" || os.Getenv("REPLIT_DB_URL") != "" {
				return true
			}
			return adapterExists(filepath.Join(cwd, ".replit"))
		},
	},
	{
		id: "generic", display: "Other / Generic", vendor: "BYO agent",
		tagline:     "Any AI client that can pipe JSON to a subprocess. Wire stdin/stdout to `ssg hook eval`.",
		accent:      "#fbbf24",
		glyph:       "\n      <rect x=\"3\" y=\"4\" width=\"18\" height=\"16\" rx=\"2.5\" />\n      <path d=\"M7 10l3 2-3 2\" />\n      <path d=\"M12 14h5\" />\n    ",
		detect:      func(_, _ string) bool { return false },
		healthCheck: func(_, _ string) bool { return true },
	},
}

func buildAdapterList(active, pinned string) []map[string]any {
	home := config.Home()
	cwd, _ := os.Getwd()
	out := make([]map[string]any, 0, len(adapterMetaDefs))
	for _, d := range adapterMetaDefs {
		isActive := active == d.id
		detected := isActive || d.detect(home, cwd)
		healthFn := d.healthCheck
		if healthFn == nil {
			healthFn = d.detect
		}
		healthy := healthFn(home, cwd)
		out = append(out, map[string]any{
			"id":          d.id,
			"displayName": d.display,
			"vendor":      d.vendor,
			"tagline":     d.tagline,
			"accent":      d.accent,
			"glyph":       d.glyph,
			"recommended": d.recommended,
			"detected":    detected,
			"healthy":     healthy,
			"active":      isActive,
			"pinned":      pinned == d.id,
		})
	}
	return out
}

type AdapterListInfo struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Vendor      string `json:"vendor"`
	Tagline     string `json:"tagline"`
	Detected    bool   `json:"detected"`
	Recommended bool   `json:"recommended"`
}

func ListAdaptersFull() []map[string]any {
	return buildAdapterList("", "")
}

func ListAdapterMeta() []AdapterListInfo {
	home := config.Home()
	cwd, _ := os.Getwd()
	out := make([]AdapterListInfo, 0, len(adapterMetaDefs))
	for _, d := range adapterMetaDefs {
		out = append(out, AdapterListInfo{
			ID:          d.id,
			DisplayName: d.display,
			Vendor:      d.vendor,
			Tagline:     d.tagline,
			Detected:    d.detect(home, cwd),
			Recommended: d.recommended,
		})
	}
	return out
}
