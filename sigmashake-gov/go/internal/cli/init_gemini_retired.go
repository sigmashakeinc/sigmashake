package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const geminiGovernanceMdStart = "<!-- SSG_GOVERNANCE_START -->"
const geminiGovernanceMdEnd = "<!-- SSG_GOVERNANCE_END -->"

const geminiRetiredClient = "gemini"

const geminiRetiredMessage = "Gemini CLI is no longer supported by ssg, so ssg will not install or refresh Gemini governance. " +
	"If you ran `ssg init --client=gemini` before, the ssg-governance MCP entry is still in your .gemini/settings.json and is no longer governed. " +
	"Run `ssg uninstall` to remove it (and the other ssg wiring), or delete the `ssg-governance` key under mcpServers in ~/.gemini/settings.json. " +
	"Antigravity is not affected: use `ssg init --client=antigravity`"

func initUninstallGemini(projectDir string) error {
	policyPath := filepath.Join(projectDir, ".gemini", "policies", "ssg-governance.toml")
	if _, err := os.Stat(policyPath); err == nil {
		if rmErr := os.Remove(policyPath); rmErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] Removed %s\n", policyPath)
		}
	}

	geminiRemoveSettingsEntry(filepath.Join(projectDir, ".gemini", "settings.json"))
	geminiRemoveMdSection(filepath.Join(projectDir, "GEMINI.md"))
	return nil
}

func geminiRemoveSettingsEntry(settingsPath string) {
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return
	}
	var settings map[string]any
	if json.Unmarshal(data, &settings) != nil || settings == nil {
		return
	}
	mcpServers, ok := settings["mcpServers"].(map[string]any)
	if !ok || mcpServers == nil {
		return
	}
	if _, has := mcpServers["ssg-governance"]; !has {
		return
	}
	delete(mcpServers, "ssg-governance")
	if len(mcpServers) == 0 {
		delete(settings, "mcpServers")
	}
	if b, mErr := json.MarshalIndent(settings, "", "  "); mErr == nil {
		if wErr := atomicWrite(settingsPath, string(b)+"\n"); wErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] Removed ssg-governance from %s\n", settingsPath)
		}
	}
}

func geminiRemoveMdSection(geminiMdPath string) {
	data, err := os.ReadFile(geminiMdPath)
	if err != nil {
		return
	}
	content := string(data)
	startIdx := strings.Index(content, geminiGovernanceMdStart)
	endIdx := strings.Index(content, geminiGovernanceMdEnd)
	if startIdx == -1 || endIdx == -1 {
		return
	}
	before := strings.TrimRight(content[:startIdx], " \t\r\n")
	after := strings.TrimLeft(content[endIdx+len(geminiGovernanceMdEnd):], "\n")
	updated := before
	if after != "" {
		updated += "\n\n" + after
	}
	updated = strings.TrimRight(updated, " \t\r\n")
	if updated != "" {
		_ = atomicWrite(geminiMdPath, updated+"\n")
	} else {
		_ = os.Remove(geminiMdPath)
	}
	fmt.Fprintf(os.Stderr, "[ssg] Removed SSG section from %s\n", geminiMdPath)
}
