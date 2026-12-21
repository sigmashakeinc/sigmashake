package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/server"
)

const grokBotGovernanceMdc = `---
description: SSG Governance for Grok Bot — evaluate EVERY tool call before it runs
globs:
alwaysApply: true
---

## SSG Governance — Grok Bot (do not edit this section)

You are a Grok Bot / unhooked agent. Claude Code PreToolUse hooks do NOT see
your tools. You MUST evaluate every tool call against SigmaShake SSG BEFORE it
runs. This includes Shell, CopyFromBox, CopyToBox, Write, Read, WebFetch,
WebSearch, and browser/computer-use tools.

### Required pre-tool gate

1. Call the ` + "`ssg_evaluate`" + ` MCP tool on server **ssg-governance-grok-bot**, OR
2. Pipe JSON to ` + "`ssg hook grok-bot`" + `:

` + "```bash" + `
printf '%s' '{"tool":"<ToolName>","input":{...}}' | ssg hook grok-bot
` + "```" + `

### Tool mapping (dest path is a WRITE)

- **Shell / AwaitShell** → execution (command string). Not "a human".
- **CopyFromBox** → write; dest is ` + "`computer_path`" + ` (the Mac/checkout path).
- **CopyToBox** → write; dest is ` + "`box_path`" + `.
- **Write / Edit** → write; dest is ` + "`path`" + `.
- **WebFetch / WebSearch / browser** → network.

If the destination is under ` + "`.sigmashake/rules/`" + `, the gate DENYs. Do not
run ` + "`ssg rule sync`" + `, ` + "`ssg rule install`" + `, ` + "`ssg hub pull`" + `, or ` + "`ssg_write_rule`" + `.
Those are human-only.

Decision handling:
- **allow** / **log** — proceed with the tool call
- **block** / **deny** — refuse; explain the rule ID and message
- **ask** — pause and wait for a human (dashboard or TTY)

This layer is managed by [SigmaShake ssg](https://sigmashake.com).
Run ` + "`ssg init --client=grok-bot`" + ` to refresh these instructions.
`

const grokBotAgentsBlock = `<!-- SSG_GROK_BOT_BEGIN -->
## SSG Governance — Grok Bot (do not edit this section)

Before every Shell, CopyFromBox, CopyToBox, Write, or browser tool call, eval:

` + "```bash" + `
printf '%s' '{"tool":"Shell","input":{"command":"<cmd>"}}' | ssg hook grok-bot
printf '%s' '{"tool":"CopyFromBox","input":{"computer_path":"<dest>"}}' | ssg hook grok-bot
` + "```" + `

CopyFromBox dest (` + "`computer_path`" + `) is a **write**. Drops into
` + "`.sigmashake/rules/`" + ` are DENY. ` + "`ssg rule sync`" + ` from this agent is DENY.
A human in a real TTY can still change rules.

Refresh: ` + "`ssg init --client=grok-bot`" + `
<!-- SSG_GROK_BOT_END -->
`

func initInstallGrokBot(projectDir string) error {
	return initInstallGrokBotWithToggles(projectDir, true, initDefaultMcpToolGroups)
}

func grokBotHookCommand() string {
	if bin := config.SSGBinary(); bin != "" && bin != "ssg" {
		return initQuoteShellPath(bin) + " hook grok-bot"
	}
	return "ssg hook grok-bot"
}

func initInstallGrokBotWithToggles(projectDir string, mcpEnabled bool, mcpToolGroups []string) error {
	cursorDir := filepath.Join(projectDir, ".cursor")
	if err := os.MkdirAll(cursorDir, 0o755); err != nil {
		return fmt.Errorf("grok-bot: %w", err)
	}

	if err := grokBotWriteCursorHooksJSON(cursorDir); err != nil {
		return err
	}

	if err := grokBotWriteMCPJSON(filepath.Join(cursorDir, "mcp.json"), mcpEnabled, mcpToolGroups); err != nil {
		return err
	}
	userCursorDir := filepath.Join(config.Home(), ".cursor")
	if err := os.MkdirAll(userCursorDir, 0o755); err != nil {
		return fmt.Errorf("grok-bot: %w", err)
	}
	if err := grokBotWriteMCPJSON(filepath.Join(userCursorDir, "mcp.json"), mcpEnabled, mcpToolGroups); err != nil {
		return err
	}

	rulesDir := filepath.Join(cursorDir, "rules")
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		return fmt.Errorf("grok-bot: %w", err)
	}
	ruleFile := filepath.Join(rulesDir, "ssg-grok-bot.mdc")
	if err := atomicWrite(ruleFile, grokBotGovernanceMdc); err != nil {
		return fmt.Errorf("grok-bot: %w", err)
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", ruleFile)

	if err := grokBotWriteAgentsBlock(filepath.Join(projectDir, "AGENTS.md")); err != nil {
		return err
	}

	fmt.Fprintln(os.Stderr, "[ssg] Grok Bot adapter installed.")
	fmt.Fprintln(os.Stderr, "[ssg] Hook-up: ssg hook grok-bot  +  MCP ssg-governance-grok-bot  +  .cursor/hooks.json (failClosed).")
	fmt.Fprintln(os.Stderr, "[ssg] Restart Cursor/Grok Bot so the MCP server and lifecycle hooks load.")
	return nil
}

func grokBotWriteCursorHooksJSON(cursorDir string) error {
	hooksPath := filepath.Join(cursorDir, "hooks.json")
	command := grokBotHookCommand()

	existing := initReadJSONObjectOrEmpty(hooksPath)
	existingHooks, ok := existing["hooks"].(map[string]any)
	if !ok || existingHooks == nil {
		existingHooks = map[string]any{}
	}

	blocking := server.CursorBlockingHookEvents
	observational := []string{"postToolUse", "afterShellExecution", "afterMCPExecution"}

	reason := cursorWrapperUnusableReason(cursorDir)
	portableOK := reason == ""
	if !portableOK {
		cursorNotePortableHooksReplaced(hooksPath, existingHooks, append(append([]string{}, blocking...), observational...), "grok-bot", reason)
	}
	cursorUpsertEventHooks(existingHooks, command, "grok-bot", portableOK, blocking, observational)

	merged := cursorMergedHooksDoc(existing, existingHooks)
	b, mErr := json.MarshalIndent(merged, "", "  ")
	if mErr != nil {
		return mErr
	}
	if wErr := atomicWrite(hooksPath, string(b)+"\n"); wErr != nil {
		return fmt.Errorf("grok-bot: %w", wErr)
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", hooksPath)
	return nil
}

func grokBotWriteMCPJSON(mcpConfigPath string, mcpEnabled bool, mcpToolGroups []string) error {
	existing := initReadJSONObjectOrEmpty(mcpConfigPath)
	mcpServers, ok := existing["mcpServers"].(map[string]any)
	if !ok || mcpServers == nil {
		mcpServers = map[string]any{}
	}
	if !mcpEnabled {
		delete(mcpServers, "ssg-governance-grok-bot")
		return grokBotSaveMcpDoc(mcpConfigPath, existing, mcpServers)
	}
	spec, specErr := resolveSsgCommandSpecGo("grok-bot")
	if specErr != nil {
		return fmt.Errorf("grok-bot: %w", specErr)
	}
	cursorNoteMcpReplaced(mcpConfigPath, mcpServers, "ssg-governance-grok-bot")
	cursorSetMcpEntry(mcpServers, "ssg-governance-grok-bot", initApplyMcpToolGroups(spec, mcpToolGroups))
	if err := grokBotSaveMcpDoc(mcpConfigPath, existing, mcpServers); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s (ssg-governance-grok-bot)\n", mcpConfigPath)
	return nil
}

func grokBotSaveMcpDoc(mcpConfigPath string, existing, mcpServers map[string]any) error {
	existing["mcpServers"] = mcpServers
	b, mErr := json.MarshalIndent(existing, "", "  ")
	if mErr != nil {
		return fmt.Errorf("grok-bot: %w", mErr)
	}
	if wErr := atomicWrite(mcpConfigPath, string(b)+"\n"); wErr != nil {
		return fmt.Errorf("grok-bot: %w", wErr)
	}
	return nil
}

func grokBotWriteAgentsBlock(path string) error {
	existing := ""
	if data, err := os.ReadFile(path); err == nil {
		existing = string(data)
	}
	begin, end := "<!-- SSG_GROK_BOT_BEGIN -->", "<!-- SSG_GROK_BOT_END -->"
	if i := strings.Index(existing, begin); i >= 0 {
		if j := strings.Index(existing[i:], end); j >= 0 {
			j = i + j + len(end)
			existing = strings.TrimRight(existing[:i], "\n") + "\n" + existing[j:]
		}
	}
	next := strings.TrimRight(existing, "\n")
	if next != "" {
		next += "\n\n"
	}
	next += grokBotAgentsBlock
	if !strings.HasSuffix(next, "\n") {
		next += "\n"
	}
	if err := atomicWrite(path, next); err != nil {
		return fmt.Errorf("grok-bot: %w", err)
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", path)
	return nil
}

func initUninstallGrokBot(projectDir string) error {
	ruleFile := filepath.Join(projectDir, ".cursor", "rules", "ssg-grok-bot.mdc")
	if _, err := os.Stat(ruleFile); err == nil {
		if rmErr := os.Remove(ruleFile); rmErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] Removed %s\n", ruleFile)
		}
	}
	for _, mcpPath := range []string{
		filepath.Join(projectDir, ".cursor", "mcp.json"),
		filepath.Join(config.Home(), ".cursor", "mcp.json"),
	} {
		grokBotRemoveMcpEntry(mcpPath)
	}
	grokBotRemoveAgentsBlock(filepath.Join(projectDir, "AGENTS.md"))
	return nil
}

func grokBotRemoveMcpEntry(mcpPath string) {
	data, err := os.ReadFile(mcpPath)
	if err != nil {
		return
	}
	var cfg map[string]any
	if json.Unmarshal(data, &cfg) != nil || cfg == nil {
		return
	}
	servers, ok := cfg["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		return
	}
	if _, has := servers["ssg-governance-grok-bot"]; !has {
		return
	}
	delete(servers, "ssg-governance-grok-bot")
	if b, mErr := json.MarshalIndent(cfg, "", "  "); mErr == nil {
		if wErr := atomicWrite(mcpPath, string(b)+"\n"); wErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] Removed ssg-governance-grok-bot from %s\n", mcpPath)
		}
	}
}

func grokBotRemoveAgentsBlock(agents string) {
	data, err := os.ReadFile(agents)
	if err != nil {
		return
	}
	s := string(data)
	begin, end := "<!-- SSG_GROK_BOT_BEGIN -->", "<!-- SSG_GROK_BOT_END -->"
	i := strings.Index(s, begin)
	if i < 0 {
		return
	}
	j := strings.Index(s[i:], end)
	if j < 0 {
		return
	}
	j = i + j + len(end)
	next := strings.TrimSpace(s[:i] + s[j:])
	if next != "" {
		next += "\n"
	}
	_ = atomicWrite(agents, next)
	fmt.Fprintf(os.Stderr, "[ssg] Removed Grok Bot block from %s\n", agents)
}
