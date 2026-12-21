package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sigmashakeinc/ssg-go/internal/agenthosts"
)

func piMcpConfigPath() string {
	return agenthosts.PiMcpConfigPath()
}

func piAgentMcpConfigPath() string {
	return agenthosts.PiAgentMcpConfigPath()
}

func initInstallPi(projectDir string) error {
	return initInstallPiWithToggles(projectDir, true, initDefaultMcpToolGroups)
}

func initInstallPiWithToggles(projectDir string, mcpEnabled bool, mcpToolGroups []string) error {
	wrapperPath, nodeHookPath, pythonHookPath, hErr := installMultiClientRuntimeHooks("pi")
	if hErr != nil {
		return fmt.Errorf("pi: install runtime hooks: %w", hErr)
	}
	rulesDir := filepath.Join(projectDir, ".sigmashake", "rules")
	if mkErr := os.MkdirAll(rulesDir, 0o755); mkErr != nil {
		return fmt.Errorf("pi: %w", mkErr)
	}

	fmt.Fprintf(os.Stderr, "[ssg] Created shell wrapper at %s\n", wrapperPath)
	fmt.Fprintf(os.Stderr, "[ssg] Created Node runtime hook at %s\n", nodeHookPath)
	fmt.Fprintf(os.Stderr, "[ssg] Created Python runtime hook at %s\n", pythonHookPath)

	mcpPaths := []string{piMcpConfigPath(), piAgentMcpConfigPath()}
	if mcpEnabled {
		if err := piRegisterMcp(mcpPaths, mcpToolGroups); err != nil {
			return err
		}
	} else {
		if err := piUnregisterMcp(mcpPaths); err != nil {
			return err
		}
	}

	fmt.Fprintln(os.Stderr, "[ssg] Pi Agent adapter installed.")
	fmt.Fprintln(os.Stderr, "[ssg] START PI AGENT WITH:")
	fmt.Fprintf(os.Stderr,
		"[ssg]   SSG_CLIENT=pi \\\n"+
			"[ssg]   NODE_OPTIONS=\"--require %s\" \\\n"+
			"[ssg]   PYTHONPATH=\"%s:${PYTHONPATH}\" \\\n"+
			"[ssg]   SHELL=%s \\\n"+
			"[ssg]   pi\n",
		nodeHookPath, filepath.Dir(pythonHookPath), wrapperPath)
	fmt.Fprintln(os.Stderr, "[ssg] Restart Pi to load the ssg-governance MCP server.")
	return nil
}

func piRegisterMcp(mcpPaths []string, mcpToolGroups []string) error {
	spec, specErr := resolveSsgCommandSpecGo("pi")
	if specErr != nil {
		return fmt.Errorf("pi: %w", specErr)
	}
	for _, mcpConfigPath := range mcpPaths {
		if err := piWriteMcpConfig(mcpConfigPath, spec, mcpToolGroups); err != nil {
			return err
		}
	}
	return nil
}

func piWriteMcpConfig(mcpConfigPath string, spec ssgCommandSpec, mcpToolGroups []string) error {
	if err := os.MkdirAll(filepath.Dir(mcpConfigPath), 0o755); err != nil {
		return fmt.Errorf("pi: %w", err)
	}
	existing := initReadJSONObjectOrEmpty(mcpConfigPath)
	mcpServers, ok := existing["mcpServers"].(map[string]any)
	if !ok || mcpServers == nil {
		mcpServers = map[string]any{}
	}
	mcpServers["ssg-governance"] = initApplyMcpToolGroups(spec, mcpToolGroups)
	existing["mcpServers"] = mcpServers

	b, mErr := json.MarshalIndent(existing, "", "  ")
	if mErr != nil {
		return fmt.Errorf("pi: %w", mErr)
	}
	if wErr := atomicWrite(mcpConfigPath, string(b)+"\n"); wErr != nil {
		return fmt.Errorf("pi: %w", wErr)
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", mcpConfigPath)
	return nil
}

func piUnregisterMcp(mcpPaths []string) error {
	for _, mcpConfigPath := range mcpPaths {
		if rErr := initRemoveJSONMcpEntry(mcpConfigPath, "mcpServers"); rErr != nil {
			return fmt.Errorf("pi: %w", rErr)
		}
	}
	fmt.Fprintln(os.Stderr, "[ssg] MCP disabled by toggle — skipped ~/.pi/mcp.json registration.")
	return nil
}

func initUninstallPi(projectDir string) error {
	removeMultiClientRuntimeHooks(projectDir)

	for _, mcpConfigPath := range []string{piMcpConfigPath(), piAgentMcpConfigPath()} {
		data, err := os.ReadFile(mcpConfigPath)
		if err != nil {
			continue
		}
		var cfg map[string]any
		if json.Unmarshal(data, &cfg) != nil || cfg == nil {
			continue
		}
		servers, ok := cfg["mcpServers"].(map[string]any)
		if !ok || servers == nil {
			continue
		}
		if _, has := servers["ssg-governance"]; !has {
			continue
		}
		delete(servers, "ssg-governance")
		b, mErr := json.MarshalIndent(cfg, "", "  ")
		if mErr != nil {
			continue
		}
		if wErr := atomicWrite(mcpConfigPath, string(b)+"\n"); wErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] Removed ssg-governance from %s\n", mcpConfigPath)
		}
	}
	return nil
}
