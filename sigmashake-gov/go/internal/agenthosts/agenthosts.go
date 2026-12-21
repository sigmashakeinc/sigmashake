package agenthosts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const Version = 1

type Host struct {
	ID    string `json:"id"`
	Wired bool   `json:"wired"`
}

type Doc struct {
	Version   int    `json:"version"`
	WrittenAt string `json:"written_at"`
	Hosts     []Host `json:"hosts"`
}

func FilePath() string { return config.Path("agent-hosts.json") }

func ReadFile() (hosts []Host, exists bool) { return ReadFileAt(FilePath()) }

func ReadHosts() []Host {
	hosts, _ := ReadFile()
	return hosts
}

type Marker struct {
	Path   string
	Needle string
}

func pathMarkers(paths ...string) []Marker {
	markers := make([]Marker, 0, len(paths))
	for _, p := range paths {
		markers = append(markers, Marker{Path: p})
	}
	return markers
}

type Roots struct {
	Home        string
	Cwd         string
	HooksDir    string
	OpenCodeDir string
}

func DefaultRoots(cwd string) Roots {
	return Roots{Home: config.Home(), Cwd: cwd, HooksDir: HooksDir(), OpenCodeDir: OpenCodeConfigDir()}
}

func ScratchRoots(home, cwd string) Roots {
	return Roots{
		Home:        home,
		Cwd:         cwd,
		HooksDir:    filepath.Join(home, ".sigmashake", "hooks"),
		OpenCodeDir: filepath.Join(home, ".config", "opencode"),
	}
}

func WrapperFileName(goos string) string {
	if goos == "windows" {
		return "bash.cmd"
	}
	return "bash"
}

func HooksDir() string {
	if d := os.Getenv("SSG_HOOKS_DIR"); d != "" {
		return d
	}
	return filepath.Join(config.Home(), ".sigmashake", "hooks")
}

var hostGOOS = runtime.GOOS

func SharedWrapperPath() string { return sharedWrapperPath(DefaultRoots("")) }

func sharedWrapperPath(r Roots) string {
	return filepath.Join(r.HooksDir, "bin", WrapperFileName(hostGOOS))
}

func PiMcpConfigPath() string { return piMcpConfigPath(DefaultRoots("")) }

func piMcpConfigPath(r Roots) string {
	return filepath.Join(r.Home, ".pi", "mcp.json")
}

func PiAgentMcpConfigPath() string { return piAgentMcpConfigPath(DefaultRoots("")) }

func piAgentMcpConfigPath(r Roots) string {
	return filepath.Join(r.Home, ".pi", "agent", "mcp.json")
}

func AntigravityUnifiedMcpConfigPath() string {
	return antigravityUnifiedMcpConfigPath(DefaultRoots(""))
}

func antigravityUnifiedMcpConfigPath(r Roots) string {
	return filepath.Join(r.Home, ".gemini", "config", "mcp_config.json")
}

func AntigravityHooksJSONPath(projectDir string) string {
	return filepath.Join(projectDir, ".agents", "hooks.json")
}

const OpenCodePluginFileName = "ssg-governance.js"

const (
	openCodeConfigFile      = "opencode.jsonc"
	openCodePluginDirName   = "plugins"
	openCodePluginDirLegacy = "plugin"
)

func OpenCodeConfigDir() string {
	xdg := os.Getenv("XDG_CONFIG_HOME")
	if xdg == "" {
		if runtime.GOOS == "windows" {
			up := os.Getenv("USERPROFILE")
			if up == "" {
				up = config.Home()
			}
			if h := config.Home(); h != "" {
				up = h
			}
			return filepath.Join(up, ".config", "opencode")
		}
		return filepath.Join(config.Home(), ".config", "opencode")
	}
	return filepath.Join(xdg, "opencode")
}

func OpenCodeConfigPath() string {
	return filepath.Join(OpenCodeConfigDir(), openCodeConfigFile)
}

func OpenCodePluginDir() string {
	return filepath.Join(OpenCodeConfigDir(), openCodePluginDirName)
}

func OpenCodePluginDirLegacy() string {
	return filepath.Join(OpenCodeConfigDir(), openCodePluginDirLegacy)
}

func TouchedPaths(name, cwd string) []string { return TouchedPathsIn(name, DefaultRoots(cwd)) }

func TouchedPathsIn(name string, r Roots) []string {
	switch name {
	case "claude-code":
		return []string{filepath.Join(r.Home, ".claude", "settings.json")}
	case "codex", "codex-desktop":
		return []string{
			filepath.Join(r.Home, ".codex", "config.toml"),
			filepath.Join(r.Cwd, ".codex", "mcp.json"),
		}
	case "opencode":
		return []string{
			filepath.Join(r.OpenCodeDir, openCodeConfigFile),
			filepath.Join(r.OpenCodeDir, openCodePluginDirName, OpenCodePluginFileName),
			filepath.Join(r.OpenCodeDir, openCodePluginDirLegacy, OpenCodePluginFileName),
			filepath.Join(r.Cwd, "AGENTS.md"),
		}
	case "grok":
		return []string{
			filepath.Join(r.Cwd, ".grok", "hooks", "ssg-governance.json"),
			filepath.Join(r.Cwd, ".grok", "config.toml"),
			filepath.Join(r.Home, ".grok", "hooks", "ssg-governance.json"),
			filepath.Join(r.Home, ".grok", "config.toml"),
		}
	case "grok-bot":
		return []string{
			filepath.Join(r.Cwd, ".cursor", "hooks.json"),
			filepath.Join(r.Cwd, ".cursor", "mcp.json"),
			filepath.Join(r.Cwd, ".cursor", "rules", "ssg-grok-bot.mdc"),
			filepath.Join(r.Cwd, "AGENTS.md"),
			filepath.Join(r.Home, ".cursor", "mcp.json"),
		}
	}
	return nil
}

var markerTable = map[string]func(r Roots) []Marker{
	"cursor": func(r Roots) []Marker {
		return pathMarkers(
			filepath.Join(r.Cwd, ".cursor", "hooks.json"),
			filepath.Join(r.Cwd, ".cursor", "rules", "ssg-governance.mdc"),
		)
	},
	"copilot": func(r Roots) []Marker {
		return pathMarkers(filepath.Join(r.Home, ".copilot", "hooks", "ssg-governance.json"))
	},
	"antigravity": func(r Roots) []Marker {
		return pathMarkers(AntigravityHooksJSONPath(r.Cwd), antigravityUnifiedMcpConfigPath(r))
	},
	"pi": func(r Roots) []Marker {
		return pathMarkers(piMcpConfigPath(r), piAgentMcpConfigPath(r))
	},
	"aider": func(r Roots) []Marker {
		return pathMarkers(filepath.Join(r.Cwd, ".aider.conf.yml"))
	},
	"replit": func(r Roots) []Marker {
		return []Marker{{
			Path:   filepath.Join(r.Cwd, ".sigmashake", "replit-install.url"),
			Needle: "replit.com/integrations",
		}}
	},
	"generic": func(r Roots) []Marker {
		if hostGOOS == "windows" {
			return []Marker{{Path: sharedWrapperPath(r), Needle: "bash.ps1"}}
		}
		return pathMarkers(sharedWrapperPath(r))
	},
}

func Markers(name, cwd string) []Marker { return MarkersIn(name, DefaultRoots(cwd)) }

func MarkersIn(name string, r Roots) []Marker {
	if marker, ok := markerTable[name]; ok {
		return marker(r)
	}
	return pathMarkers(TouchedPathsIn(name, r)...)
}

func MarkersWired(markers []Marker) bool {
	for _, m := range markers {
		raw, err := os.ReadFile(m.Path)
		if err != nil {
			continue
		}
		lower := strings.ToLower(string(raw))
		if m.Needle != "" {
			if strings.Contains(lower, m.Needle) {
				return true
			}
			continue
		}
		if strings.Contains(lower, "ssg") || strings.Contains(lower, "sigmashake") {
			return true
		}
	}
	return false
}

func Wired(name, cwd string) bool {
	if name == "claude-code" {
		hw := config.CheckHookWiring(cwd)
		return hw.Global || hw.Project || hw.ProjectLocal
	}
	return MarkersWired(Markers(name, cwd))
}

func WiredIn(name string, r Roots) bool {
	return MarkersWired(MarkersIn(name, r))
}

func ReadFileAt(path string) (hosts []Host, exists bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var doc Doc
	if json.Unmarshal(raw, &doc) != nil {
		return nil, true
	}
	out := make([]Host, 0, len(doc.Hosts))
	for _, h := range doc.Hosts {
		if h.ID != "" {
			out = append(out, h)
		}
	}
	if len(out) == 0 {
		return nil, true
	}
	return out, true
}
