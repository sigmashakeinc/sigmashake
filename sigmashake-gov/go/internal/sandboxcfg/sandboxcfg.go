package sandboxcfg

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var (
	HomeDirFunc  = os.UserHomeDir
	LookPathFunc = exec.LookPath
	CwdFunc      = os.Getwd
)

type Provider struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	Installed bool     `json:"installed"`
	Status    string   `json:"status"`
	Mechanism string   `json:"mechanism"`
	Path      string   `json:"path"`
	Key       string   `json:"key"`
	Detail    string   `json:"detail"`
	HowTo     []string `json:"how_to"`
	OSSupport string   `json:"os_support"`
	DocsURL   string   `json:"docs_url"`
}

type Master struct {
	Enabled   bool   `json:"enabled"`
	UpdatedAt string `json:"updated_at"`
	Applied   int    `json:"applied"`
	Total     int    `json:"total"`
}

type Result struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Status string `json:"status"`
	Path   string `json:"path"`
	Detail string `json:"detail"`
}

type format int

const (
	formatNone format = iota
	formatJSON
	formatTOML
)

type providerDef struct {
	id                  string
	label               string
	mechanism           string
	fileBased           bool
	format              format
	keyPath             []string
	tomlValue           string
	configPath          func(home string) string
	detect              func(home string) bool
	osSupport           string
	docsURL             string
	howTo               []string
	notInstalledDetail  string
	notConfiguredDetail string
	configuredDetail    func(path string) string
	unknownDetail       string
}

func hasBin(name string) bool {
	_, err := LookPathFunc(name)
	return err == nil
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

func homeDir() string {
	if h, err := HomeDirFunc(); err == nil && h != "" {
		return h
	}
	return ""
}

var providerDefs = []providerDef{
	{
		id:         "claude-code",
		label:      "Claude Code",
		mechanism:  "claude-settings",
		fileBased:  true,
		format:     formatJSON,
		keyPath:    []string{"sandbox", "enabled"},
		configPath: func(home string) string { return filepath.Join(home, ".claude", "settings.json") },
		detect: func(home string) bool {
			return hasBin("claude") || dirExists(filepath.Join(home, ".claude"))
		},
		osSupport: "macOS (Seatbelt), Linux/WSL2 (bubblewrap + socat); native Windows unsupported",
		docsURL:   "https://code.claude.com/docs/en/sandboxing",
		howTo: []string{
			"Open ~/.claude/settings.json (create it if it doesn't exist)",
			`Add or set: {"sandbox": {"enabled": true}}`,
			"On Linux/WSL2, install bubblewrap and socat first (e.g. apt install bubblewrap socat)",
			"Restart Claude Code for the change to take effect",
		},
		notInstalledDetail:  "Claude Code is not installed on this host (no `claude` on PATH and no ~/.claude directory).",
		notConfiguredDetail: "Claude Code is installed but sandbox.enabled is not set in ~/.claude/settings.json — tool calls run unsandboxed.",
		configuredDetail: func(path string) string {
			return "sandbox.enabled=true is set in " + path + " — Claude Code's own sandbox (Seatbelt on macOS, bubblewrap+socat on Linux/WSL2) is active for tool calls."
		},
		unknownDetail: "~/.claude/settings.json is present but not valid JSON — could not read its sandbox setting.",
	},
	{
		id:         "codex",
		label:      "Codex",
		mechanism:  "codex-config",
		fileBased:  true,
		format:     formatTOML,
		keyPath:    []string{"sandbox_mode"},
		tomlValue:  "workspace-write",
		configPath: func(home string) string { return filepath.Join(home, ".codex", "config.toml") },
		detect: func(home string) bool {
			return hasBin("codex") || dirExists(filepath.Join(home, ".codex"))
		},
		osSupport: "macOS, Linux (native); Windows via WSL2",
		docsURL:   "https://learn.chatgpt.com/docs/config-file/config-reference",
		howTo: []string{
			"Open ~/.codex/config.toml (create it if it doesn't exist)",
			`Set: sandbox_mode = "workspace-write"`,
			"Optionally add [sandbox_workspace_write] with network_access = false to also block egress",
			"Restart the Codex session for the change to take effect",
		},
		notInstalledDetail:  "Codex is not installed on this host (no `codex` on PATH and no ~/.codex directory).",
		notConfiguredDetail: "Codex is installed but sandbox_mode is not set in ~/.codex/config.toml.",
		configuredDetail: func(path string) string {
			return `sandbox_mode = "workspace-write" is set in ` + path + " — file writes are confined to the workspace."
		},
		unknownDetail: "~/.codex/config.toml is present but sandbox_mode could not be read.",
	},
	{
		id:        "antigravity",
		label:     "Antigravity",
		mechanism: "agy-settings",
		fileBased: true,
		format:    formatJSON,
		keyPath:   []string{"enableTerminalSandbox"},
		configPath: func(home string) string {
			return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
		},
		detect: func(home string) bool {
			if hasBin("agy") {
				return true
			}
			if fileExists(filepath.Join(home, ".local", "bin", "agy")) {
				return true
			}
			if dirExists(filepath.Join(home, ".gemini", "antigravity-cli")) {
				return true
			}
			if dirExists(filepath.Join(home, ".gemini", "antigravity")) {
				return true
			}
			if ad := os.Getenv("APPDATA"); ad != "" && dirExists(filepath.Join(ad, "Google", "Antigravity")) {
				return true
			}
			if ld := os.Getenv("LOCALAPPDATA"); ld != "" && dirExists(filepath.Join(ld, "Google", "Antigravity")) {
				return true
			}
			return false
		},
		osSupport: "Linux (nsjail), macOS (sandbox-exec), Windows (AppContainer)",
		docsURL:   "https://antigravity.google/docs/cli/sandbox/",
		howTo: []string{
			"Open ~/.gemini/antigravity-cli/settings.json (create it if it doesn't exist)",
			`Add or set: {"enableTerminalSandbox": true}`,
			"Restart the Antigravity CLI (agy) session for the change to take effect",
		},
		notInstalledDetail:  "Antigravity CLI (agy) is not installed on this host (no `agy` on PATH and no ~/.gemini/antigravity-cli directory).",
		notConfiguredDetail: "Antigravity is installed but enableTerminalSandbox is not set in ~/.gemini/antigravity-cli/settings.json — terminal commands run unsandboxed.",
		configuredDetail: func(path string) string {
			return "enableTerminalSandbox=true is set in " + path + " — Antigravity's own sandbox (nsjail on Linux, sandbox-exec on macOS, AppContainer on Windows) is active."
		},
		unknownDetail: "~/.gemini/antigravity-cli/settings.json is present but not valid JSON — could not read its sandbox setting.",
	},
	{
		id:        "cursor",
		label:     "Cursor",
		mechanism: "cursor-gui",
		fileBased: false,
		detect: func(home string) bool {
			return hasBin("cursor") || hasBin("cursor-agent") || dirExists(filepath.Join(home, ".cursor"))
		},
		osSupport: "macOS, Windows, Linux (Cursor's own sandbox; GUI-managed only, no CLI/file toggle)",
		docsURL:   "https://cursor.com/docs",
		howTo: []string{
			"Open Cursor",
			"Go to Cursor Settings → Agent → Sandbox",
			"Toggle Sandbox on (GUI-only setting — SSG can read .cursor/sandbox.json but cannot write it for you)",
		},
	},
	{
		id:        "copilot",
		label:     "GitHub Copilot",
		mechanism: "vendor-managed",
		fileBased: false,
		detect: func(home string) bool {
			return hasBin("copilot") || hasBin("gh")
		},
		osSupport: "N/A — enforced server-side on GitHub-hosted infrastructure",
		docsURL:   "https://docs.github.com/copilot",
		howTo: []string{
			"GitHub Copilot's coding-agent sandbox and firewall allowlist are configured in your repository or organization's Copilot settings on github.com, not locally.",
		},
	},
}

func Report() (Master, []Provider) {
	home := homeDir()
	state := loadState()

	providers := make([]Provider, 0, len(providerDefs))
	fileBasedTotal := 0
	configuredCount := 0

	for _, d := range providerDefs {
		p := reportOne(d, home)
		providers = append(providers, p)
		if d.fileBased {
			fileBasedTotal++
			if p.Status == "configured" {
				configuredCount++
			}
		}
	}

	master := Master{
		Enabled:   state.Enabled,
		UpdatedAt: state.UpdatedAt,
		Applied:   configuredCount,
		Total:     fileBasedTotal,
	}
	return master, providers
}

func reportOne(d providerDef, home string) Provider {
	installed := home != "" && d.detect(home)
	p := Provider{
		ID:        d.id,
		Label:     d.label,
		Installed: installed,
		Mechanism: d.mechanism,
		Key:       strings.Join(d.keyPath, "."),
		HowTo:     d.howTo,
		OSSupport: d.osSupport,
		DocsURL:   d.docsURL,
	}

	switch d.id {
	case "cursor":
		return reportCursor(p, home)
	case "copilot":
		p.Status = "unsupported"
		p.Detail = "GitHub Copilot's coding-agent sandboxing/egress allowlist is enforced server-side by GitHub — there is no local config file for SSG to read or write."
		return p
	}

	if !installed {
		p.Status = "not-installed"
		p.Detail = d.notInstalledDetail
		return p
	}
	path := d.configPath(home)
	p.Path = path

	raw, err := os.ReadFile(path)
	if err != nil {
		return reportReadError(p, d, path, err)
	}

	switch d.format {
	case formatJSON:
		return reportJSONContent(p, d, path, raw)
	case formatTOML:
		return reportTOMLContent(p, d, path, raw)
	}

	p.Status = "unknown"
	return p
}

func reportReadError(p Provider, d providerDef, path string, err error) Provider {
	if os.IsNotExist(err) {
		p.Status = "not-configured"
		p.Detail = d.notConfiguredDetail
		return p
	}
	p.Status = "error"
	p.Detail = "could not read " + path + ": " + err.Error()
	return p
}

func reportJSONContent(p Provider, d providerDef, path string, raw []byte) Provider {
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		p.Status = "unknown"
		p.Detail = d.unknownDetail
		return p
	}
	val, ok := getNested(doc, d.keyPath)
	if b, isBool := val.(bool); ok && isBool && b {
		p.Status = "configured"
		p.Detail = d.configuredDetail(path)
		return p
	}
	p.Status = "not-configured"
	p.Detail = d.notConfiguredDetail
	return p
}

func reportTOMLContent(p Provider, d providerDef, path string, raw []byte) Provider {
	val, ok := readTOMLTopLevelString(string(raw), d.keyPath[0])
	if ok && val == d.tomlValue {
		p.Status = "configured"
		p.Detail = d.configuredDetail(path)
		return p
	}
	p.Status = "not-configured"
	p.Detail = d.notConfiguredDetail
	return p
}

func reportCursor(p Provider, home string) Provider {
	candidates := []string{}
	if cwd, err := CwdFunc(); err == nil && cwd != "" {
		candidates = append(candidates, filepath.Join(cwd, ".cursor", "sandbox.json"))
	}
	if home != "" {
		candidates = append(candidates, filepath.Join(home, ".cursor", "sandbox.json"))
	}
	for _, cand := range candidates {
		raw, err := os.ReadFile(cand)
		if err != nil {
			continue
		}
		var parsed map[string]any
		if json.Unmarshal(raw, &parsed) != nil {
			p.Status = "unknown"
			p.Path = cand
			p.Detail = "sandbox.json is present but not valid JSON"
			return p
		}
		p.Status = "configured"
		p.Path = cand
		p.Detail = "sandbox.json present"
		if np, ok := parsed["networkPolicy"].(map[string]any); ok {
			if def, ok := np["default"].(string); ok && def != "" {
				p.Detail = "sandbox.json present; networkPolicy.default=" + def
			}
		}
		return p
	}
	p.Status = "not-installed"
	p.Detail = "no .cursor/sandbox.json found in the project or the user's home directory"
	return p
}

func getNested(doc map[string]any, path []string) (any, bool) {
	cur := any(doc)
	for i, key := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		v, ok := m[key]
		if !ok {
			return nil, false
		}
		if i == len(path)-1 {
			return v, true
		}
		cur = v
	}
	return nil, false
}
