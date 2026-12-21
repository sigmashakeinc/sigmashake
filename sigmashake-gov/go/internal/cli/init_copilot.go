package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const copilotGovernanceBlock = "\n<!-- SSG_GOVERNANCE_START -->\n" +
	"## SSG Governance (do not edit this section)\n\n" +
	"You have a governance MCP server active: **ssg-governance**.\n\n" +
	"Before executing any tool call, you MUST call the `ssg_evaluate` MCP\n" +
	"tool first. Pass the tool name and its input as arguments.\n\n" +
	"Decision handling:\n" +
	"- **allow** / **log** — proceed with the tool call\n" +
	"- **block** — refuse; explain the rule to the user\n" +
	"- **force** — refuse; suggest the substitute command\n" +
	"- **ask** — pause and ask the user for explicit approval\n\n" +
	"This governance layer is managed by [SigmaShake ssg](https://sigmashake.com).\n" +
	"<!-- SSG_GOVERNANCE_END -->\n"

const copilotGovernanceBlockMcpDisabled = "\n<!-- SSG_GOVERNANCE_START -->\n" +
	"## SSG Governance (do not edit this section)\n\n" +
	"The **ssg-governance** MCP server is currently DISABLED for this adapter\n" +
	"(agent-toggles.json / --mcp-tools). Do NOT call an `ssg_evaluate` MCP\n" +
	"tool — it is not registered and the call will fail.\n\n" +
	"Enforcement in this configuration comes from\n" +
	"`~/.copilot/hooks/ssg-governance.json` (Copilot CLI native lifecycle\n" +
	"hooks calling `ssg hook copilot`), not from this MCP server. That hook\n" +
	"file is unaffected by the MCP toggle and remains active.\n\n" +
	"To re-enable the MCP server, run `ssg init --client=copilot` after\n" +
	"enabling the MCP toggle in the toggle file or dashboard.\n\n" +
	"This governance layer is managed by [SigmaShake ssg](https://sigmashake.com).\n" +
	"<!-- SSG_GOVERNANCE_END -->\n"

var copilotGovernanceBlockRE = lazyRe(`(?s)\n<!-- SSG_GOVERNANCE_START -->.*?<!-- SSG_GOVERNANCE_END -->\n`)

func initInstallCopilot(projectDir string) error {
	return initInstallCopilotWithToggles(projectDir, true, initDefaultMcpToolGroups)
}

func initInstallCopilotWithToggles(projectDir string, mcpEnabled bool, mcpToolGroups []string) error {
	vscodeDir := filepath.Join(projectDir, ".vscode")
	if err := os.MkdirAll(vscodeDir, 0o755); err != nil {
		return fmt.Errorf("copilot: %w", err)
	}
	mcpConfigPath := filepath.Join(vscodeDir, "mcp.json")
	if err := copilotApplyMcpLayer(mcpConfigPath, mcpEnabled, mcpToolGroups); err != nil {
		return err
	}

	if err := copilotWriteInstructions(projectDir, mcpEnabled); err != nil {
		return err
	}

	if err := writeCopilotHooksJSON(); err != nil {
		return fmt.Errorf("copilot: %w", err)
	}

	fmt.Fprintln(os.Stderr, "[ssg] Copilot adapter installed.")
	if mcpEnabled {
		fmt.Fprintln(os.Stderr, "[ssg] Restart VS Code (Copilot Chat) / your shell (Copilot CLI) to load the")
		fmt.Fprintln(os.Stderr, "[ssg] ssg-governance MCP server + Copilot CLI lifecycle hooks.")
	} else {
		fmt.Fprintln(os.Stderr, "[ssg] MCP disabled by toggle — Copilot CLI lifecycle hooks are still active,")
		fmt.Fprintln(os.Stderr, "[ssg] but the ssg-governance MCP server was NOT registered.")
	}
	return nil
}

func copilotApplyMcpLayer(mcpConfigPath string, mcpEnabled bool, mcpToolGroups []string) error {
	if !mcpEnabled {
		if rErr := initRemoveJSONMcpEntry(mcpConfigPath, "servers"); rErr != nil {
			return fmt.Errorf("copilot: %w", rErr)
		}
		fmt.Fprintln(os.Stderr, "[ssg] MCP disabled by toggle — skipped .vscode/mcp.json registration.")
		return nil
	}
	existing := initReadJSONObjectOrEmpty(mcpConfigPath)
	servers, ok := existing["servers"].(map[string]any)
	if !ok || servers == nil {
		servers = map[string]any{}
	}
	spec, specErr := resolveSsgCommandSpecGo("copilot")
	if specErr != nil {
		return fmt.Errorf("copilot: %w", specErr)
	}
	spec = initApplyMcpToolGroups(spec, mcpToolGroups)
	servers["ssg-governance"] = map[string]any{
		"type":    "stdio",
		"command": spec.Command,
		"args":    spec.Args,
		"env":     spec.Env,
	}
	existing["servers"] = servers
	b, mErr := json.MarshalIndent(existing, "", "  ")
	if mErr != nil {
		return fmt.Errorf("copilot: %w", mErr)
	}
	if wErr := atomicWrite(mcpConfigPath, string(b)+"\n"); wErr != nil {
		return fmt.Errorf("copilot: %w", wErr)
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", mcpConfigPath)
	return nil
}

func copilotWriteInstructions(projectDir string, mcpEnabled bool) error {
	githubDir := filepath.Join(projectDir, ".github")
	if err := os.MkdirAll(githubDir, 0o755); err != nil {
		return fmt.Errorf("copilot: %w", err)
	}
	instructionsPath := filepath.Join(githubDir, "copilot-instructions.md")
	existing2 := ""
	if data, rErr := os.ReadFile(instructionsPath); rErr == nil {
		existing2 = string(data)
	}
	wantBlock := copilotGovernanceBlock
	if !mcpEnabled {
		wantBlock = copilotGovernanceBlockMcpDisabled
	}
	var nextInstructions string
	if strings.Contains(existing2, "SSG_GOVERNANCE_START") {
		nextInstructions = copilotGovernanceBlockRE().ReplaceAllString(existing2, wantBlock)
	} else {
		nextInstructions = existing2 + wantBlock
	}
	if nextInstructions != existing2 {
		if wErr := atomicWrite(instructionsPath, nextInstructions); wErr != nil {
			return fmt.Errorf("copilot: %w", wErr)
		}
		fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", instructionsPath)
	}
	return nil
}

func copilotHookCommand() string {
	if bin := config.SSGBinary(); bin != "" && bin != "ssg" {
		return initQuoteShellPath(bin) + " hook copilot"
	}
	return "ssg hook copilot"
}

func writeCopilotHooksJSON() error {
	hooksDir := filepath.Join(config.Home(), ".copilot", "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		return err
	}
	hooksPath := filepath.Join(hooksDir, "ssg-governance.json")
	command := copilotHookCommand()
	doc := map[string]any{
		"version": 1,
		"hooks": map[string]any{
			"preToolUse":  []any{map[string]any{"type": "command", "bash": command, "timeoutSec": 30}},
			"postToolUse": []any{map[string]any{"type": "command", "bash": command, "timeoutSec": 30}},
		},
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if wErr := atomicWrite(hooksPath, string(b)+"\n"); wErr != nil {
		return wErr
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", hooksPath)
	return nil
}

func initUninstallCopilot(projectDir string) error {
	copilotUninstallMcpEntry(filepath.Join(projectDir, ".vscode", "mcp.json"))

	instructionsPath := filepath.Join(projectDir, ".github", "copilot-instructions.md")
	if data, err := os.ReadFile(instructionsPath); err == nil {
		content := string(data)
		cleaned := copilotGovernanceBlockRE().ReplaceAllString(content, "")
		if cleaned != content {
			if wErr := atomicWrite(instructionsPath, cleaned); wErr == nil {
				fmt.Fprintf(os.Stderr, "[ssg] Removed SSG block from %s\n", instructionsPath)
			}
		}
	}

	hooksPath := filepath.Join(config.Home(), ".copilot", "hooks", "ssg-governance.json")
	if _, err := os.Stat(hooksPath); err == nil {
		if rmErr := os.Remove(hooksPath); rmErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] Removed %s\n", hooksPath)
		}
	}
	return nil
}

func copilotUninstallMcpEntry(mcpConfigPath string) {
	data, err := os.ReadFile(mcpConfigPath)
	if err != nil {
		return
	}
	var cfg map[string]any
	if json.Unmarshal(data, &cfg) != nil || cfg == nil {
		return
	}
	servers, ok := cfg["servers"].(map[string]any)
	if !ok || servers == nil {
		return
	}
	if _, has := servers["ssg-governance"]; !has {
		return
	}
	delete(servers, "ssg-governance")
	b, mErr := json.MarshalIndent(cfg, "", "  ")
	if mErr != nil {
		return
	}
	if wErr := atomicWrite(mcpConfigPath, string(b)+"\n"); wErr == nil {
		fmt.Fprintf(os.Stderr, "[ssg] Removed ssg-governance from %s\n", mcpConfigPath)
	}
}
