package configguard

import (
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

type Harness string

const (
	HarnessClaude Harness = "claude"
	HarnessCodex  Harness = "codex"
	HarnessCursor Harness = "cursor"
	HarnessVSCode Harness = "vscode"
)

type Kind string

const (
	KindSettings        Kind = "settings"
	KindMCP             Kind = "mcp"
	KindHooks           Kind = "hooks"
	KindKeybindings     Kind = "keybindings"
	KindSettingsRuntime Kind = "settings-runtime"
	KindMemory          Kind = "memory"
)

type ProtectedPath struct {
	AbsPath string  `json:"absPath"`
	Harness Harness `json:"harness"`
	Kind    Kind    `json:"kind"`
}

func ConfigPaths(projectRoot, home string) []ProtectedPath {
	join := filepath.Join
	catalog := []ProtectedPath{
		{join(projectRoot, ".claude", "settings.json"), HarnessClaude, KindSettings},
		{join(projectRoot, ".claude", "settings.local.json"), HarnessClaude, KindSettings},
		{join(projectRoot, ".claude", "keybindings.json"), HarnessClaude, KindKeybindings},
		{join(projectRoot, ".mcp.json"), HarnessClaude, KindMCP},
		{join(projectRoot, ".cursor", "mcp.json"), HarnessCursor, KindMCP},
		{join(projectRoot, ".vscode", "mcp.json"), HarnessVSCode, KindMCP},
		{join(projectRoot, ".codex", "config.toml"), HarnessCodex, KindSettings},
		{join(home, ".claude.json"), HarnessClaude, KindSettingsRuntime},
		{join(home, ".claude", "settings.json"), HarnessClaude, KindSettings},
		{join(home, ".codex", "config.toml"), HarnessCodex, KindSettings},
	}

	for _, hookDir := range []string{
		join(projectRoot, ".claude", "hooks"),
		join(home, ".claude", "hooks"),
	} {
		for _, f := range listHookFiles(hookDir) {
			catalog = append(catalog, ProtectedPath{AbsPath: f, Harness: HarnessClaude, Kind: KindHooks})
		}
	}

	return dedupePaths(catalog)
}

func LiveConfigPaths() []ProtectedPath {
	return dropMASContainerPaths(ConfigPaths(config.ProjectRoot(), config.Home()))
}

func dropMASContainerPaths(in []ProtectedPath) []ProtectedPath {
	if !config.IsMAS() {
		return in
	}
	container := config.Home()
	if container == "" {
		return in
	}
	prefix := container + string(filepath.Separator)
	out := make([]ProtectedPath, 0, len(in))
	for _, p := range in {
		if p.AbsPath == container || strings.HasPrefix(p.AbsPath, prefix) {
			continue
		}
		out = append(out, p)
	}
	return out
}

func dedupePaths(in []ProtectedPath) []ProtectedPath {
	seen := make(map[string]struct{}, len(in))
	out := make([]ProtectedPath, 0, len(in))
	for _, p := range in {
		if _, dup := seen[p.AbsPath]; dup {
			continue
		}
		seen[p.AbsPath] = struct{}{}
		out = append(out, p)
	}
	return out
}
