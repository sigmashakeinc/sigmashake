package configguard

import (
	"path/filepath"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

func MemoryPaths(projectRoot, home string) []ProtectedPath {
	join := filepath.Join
	catalog := []ProtectedPath{
		{join(home, ".claude", "CLAUDE.md"), HarnessClaude, KindMemory},
		{join(projectRoot, "CLAUDE.md"), HarnessClaude, KindMemory},
		{join(projectRoot, "AGENTS.md"), HarnessCodex, KindMemory},
		{join(home, ".codex", "AGENTS.md"), HarnessCodex, KindMemory},
		{join(home, ".codex", "instructions.md"), HarnessCodex, KindMemory},
	}

	memDir := join(home, ".claude", "projects", projectMemorySlug(projectRoot), "memory")
	for _, f := range listMarkdownFiles(memDir) {
		catalog = append(catalog, ProtectedPath{AbsPath: f, Harness: HarnessClaude, Kind: KindMemory})
	}

	return dedupePaths(catalog)
}

func LiveMemoryPaths() []ProtectedPath {
	return dropMASContainerPaths(MemoryPaths(config.ProjectRoot(), config.Home()))
}

func projectMemorySlug(projectRoot string) string {
	return config.ClaudeProjectSlug(projectRoot)
}
