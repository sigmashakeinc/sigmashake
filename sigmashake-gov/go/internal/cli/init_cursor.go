package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/server"
)

const cursorGovernanceRuleMdc = `---
description: SSG Governance integration — evaluate tool calls before execution
globs:
alwaysApply: true
---

## SSG Governance (do not edit this section)

You have a governance MCP server active: **ssg-governance**.

Before executing any tool call (run_terminal_command, edit_file, create_file,
read_file, codebase_search, grep_search, file_search, list_dir, web_search),
you MUST call the ` + "`ssg_evaluate`" + ` MCP tool first. Pass the tool name and
its input as arguments:

` + "```json" + `
{
  "tool": "<tool_name>",
  "input": { <tool_input_fields> }
}
` + "```" + `

Decision handling:
- **allow** / **log** — proceed with the tool call
- **block** — refuse the action; explain the rule ID and message to the user
- **force** — refuse the action; suggest the substitute command from the rule
- **ask** — pause and ask the user for explicit approval before proceeding

This governance layer is managed by [SigmaShake ssg](https://sigmashake.com).
Run ` + "`ssg init --client=cursor`" + ` to refresh these instructions.
`

const cursorGovernanceRuleMdcMcpDisabled = `---
description: SSG Governance integration — evaluate tool calls before execution
globs:
alwaysApply: true
---

## SSG Governance (do not edit this section)

The ` + "`ssg-governance`" + ` MCP server is currently DISABLED for this adapter
(agent-toggles.json / --mcp-tools). Do NOT call an ` + "`ssg_evaluate`" + ` MCP tool —
it is not registered and the call will fail.

Enforcement for Cursor in this configuration comes from
` + "`.cursor/hooks.json`" + ` (native lifecycle hooks), not from this MCP server.

To re-enable the MCP server, run ` + "`ssg init --client=cursor`" + ` after enabling
it in the toggle file or dashboard.

This governance layer is managed by [SigmaShake ssg](https://sigmashake.com).
`

func initInstallCursor(projectDir string) error {
	return initInstallCursorWithToggles(projectDir, true, initDefaultMcpToolGroups)
}

func initInstallCursorWithToggles(projectDir string, mcpEnabled bool, mcpToolGroups []string) error {
	cursorDir := filepath.Join(projectDir, ".cursor")
	if err := os.MkdirAll(cursorDir, 0o755); err != nil {
		return fmt.Errorf("cursor: %w", err)
	}

	mcpConfigPath := filepath.Join(cursorDir, "mcp.json")
	if err := cursorWriteMCPJSON(mcpConfigPath, mcpEnabled, mcpToolGroups); err != nil {
		return err
	}

	userCursorDir := filepath.Join(config.Home(), ".cursor")
	if err := os.MkdirAll(userCursorDir, 0o755); err != nil {
		return fmt.Errorf("cursor: %w", err)
	}
	userMcpConfigPath := filepath.Join(userCursorDir, "mcp.json")
	if err := cursorWriteMCPJSON(userMcpConfigPath, mcpEnabled, mcpToolGroups); err != nil {
		return err
	}

	rulesDir := filepath.Join(cursorDir, "rules")
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		return fmt.Errorf("cursor: %w", err)
	}
	ruleFile := filepath.Join(rulesDir, "ssg-governance.mdc")
	mdcContent := cursorGovernanceRuleMdc
	if !mcpEnabled {
		mdcContent = cursorGovernanceRuleMdcMcpDisabled
	}
	if wErr := atomicWrite(ruleFile, mdcContent); wErr != nil {
		return fmt.Errorf("cursor: %w", wErr)
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", ruleFile)

	if err := cursorWriteHooksJSON(cursorDir); err != nil {
		return fmt.Errorf("cursor: %w", err)
	}

	if err := cursorApplyNetworkEgressSandbox(cursorDir); err != nil {
		return fmt.Errorf("cursor: %w", err)
	}

	fmt.Fprintln(os.Stderr, "[ssg] Cursor adapter installed.")
	fmt.Fprintln(os.Stderr, "[ssg] Restart Cursor to load the ssg-governance MCP server + lifecycle hooks.")
	fmt.Fprintln(os.Stderr, "[ssg] Lifecycle hooks require Cursor 1.7+ (.cursor/hooks.json). On older")
	fmt.Fprintln(os.Stderr, "[ssg] builds the hooks file is ignored and the MCP + .mdc path still applies.")
	return nil
}

var cursorPortableMcpCommands = []string{"${userHome}/.local/bin/ssg", "${userHome}/.sigmashake/bin/ssg"}

func cursorIsExecutableFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}

func cursorPortableMcpUsable(cmd string) bool {
	if runtime.GOOS == "windows" {
		return false
	}
	for _, p := range cursorPortableMcpCommands {
		if cmd == p {
			return cursorIsExecutableFile(filepath.Join(config.Home(), filepath.FromSlash(strings.TrimPrefix(p, "${userHome}/"))))
		}
	}
	return false
}

func cursorPortableMcpCommandFor(servers map[string]any, key string) string {
	for _, k := range []string{key, "ssg-governance"} {
		if m, ok := servers[k].(map[string]any); ok {
			if cmd, _ := m["command"].(string); cursorPortableMcpUsable(cmd) {
				return cmd
			}
		}
	}
	return ""
}

func cursorSetMcpEntry(servers map[string]any, key string, fresh ssgCommandSpec) {
	cmd := cursorPortableMcpCommandFor(servers, key)
	if cmd == "" {
		servers[key] = fresh
		return
	}
	entry, ok := servers[key].(map[string]any)
	if !ok {
		entry = map[string]any{}
	}
	entry["command"] = cmd
	cursorRefreshMcpEntry(entry, fresh)
	servers[key] = entry
}

func cursorRefreshMcpEntry(entry map[string]any, fresh ssgCommandSpec) {
	raw, err := json.Marshal(fresh)
	if err != nil {
		return
	}
	var generic map[string]any
	if json.Unmarshal(raw, &generic) != nil {
		return
	}
	for _, k := range []string{"args", "env"} {
		if v, ok := generic[k]; ok {
			entry[k] = v
		} else {
			delete(entry, k)
		}
	}
}

func cursorWriteMCPJSON(mcpConfigPath string, mcpEnabled bool, mcpToolGroups []string) error {
	if mcpEnabled {
		return cursorRegisterMCP(mcpConfigPath, mcpToolGroups)
	}
	if rErr := initRemoveJSONMcpEntry(mcpConfigPath, "mcpServers"); rErr != nil {
		return fmt.Errorf("cursor: %w", rErr)
	}
	fmt.Fprintf(os.Stderr, "[ssg] MCP disabled by toggle — skipped %s registration.\n", mcpConfigPath)
	return nil
}

func cursorRegisterMCP(mcpConfigPath string, mcpToolGroups []string) error {
	existing := initReadJSONObjectOrEmpty(mcpConfigPath)
	mcpServers, ok := existing["mcpServers"].(map[string]any)
	if !ok || mcpServers == nil {
		mcpServers = map[string]any{}
	}
	spec, specErr := resolveSsgCommandSpecGo("cursor")
	if specErr != nil {
		return fmt.Errorf("cursor: %w", specErr)
	}
	cursorNoteMcpReplaced(mcpConfigPath, mcpServers, "ssg-governance")
	cursorSetMcpEntry(mcpServers, "ssg-governance", initApplyMcpToolGroups(spec, mcpToolGroups))
	existing["mcpServers"] = mcpServers
	b, mErr := json.MarshalIndent(existing, "", "  ")
	if mErr != nil {
		return fmt.Errorf("cursor: %w", mErr)
	}
	if wErr := atomicWrite(mcpConfigPath, string(b)+"\n"); wErr != nil {
		return fmt.Errorf("cursor: %w", wErr)
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", mcpConfigPath)
	return nil
}

func cursorHookCommand() string {
	if bin := config.SSGBinary(); bin != "" && bin != "ssg" {
		return initQuoteShellPath(bin) + " hook cursor"
	}
	return "ssg hook cursor"
}

func cursorIsSsgHookEntry(h any) bool {
	m, ok := h.(map[string]any)
	if !ok {
		return false
	}
	cmd, ok := m["command"].(string)
	if !ok {
		return false
	}
	return strings.HasSuffix(strings.TrimSpace(cmd), "hook cursor")
}

const cursorPortableHookPrefix = ".cursor/hooks/ssg-hook.sh hook "

func cursorIsPortableHookEntry(h any, sub string) bool {
	m, ok := h.(map[string]any)
	if !ok {
		return false
	}
	cmd, ok := m["command"].(string)
	return ok && strings.TrimSpace(cmd) == cursorPortableHookPrefix+sub
}

func cursorHasPortableHook(list any, sub string) bool {
	arr, _ := list.([]any)
	for _, h := range arr {
		if cursorIsPortableHookEntry(h, sub) {
			return true
		}
	}
	return false
}

func cursorWrapperUsable(cursorDir string) bool {
	return cursorWrapperUnusableReason(cursorDir) == ""
}

func cursorWrapperUnusableReason(cursorDir string) string {
	if runtime.GOOS == "windows" {
		return "this OS does not run shell scripts"
	}
	wrapper := filepath.Join(cursorDir, "hooks", "ssg-hook.sh")
	switch {
	case !cursorIsExecutableFile(wrapper):
		return ".cursor/hooks/ssg-hook.sh is not an executable file"
	case !server.CursorWrapperIsCanonical(wrapper):
		return ".cursor/hooks/ssg-hook.sh is not the pinned wrapper"
	case !cursorHomeSsgUsable():
		return "there is no executable ssg in ~/.local/bin or ~/.sigmashake/bin"
	}
	return ""
}

func cursorNoteHostPinned(path, what, reason string) {
	fmt.Fprintf(os.Stderr, "[ssg] note: %s: replaced the committed portable %s with a host-pinned path, because %s. Check the diff before you commit this file.\n", path, what, reason)
}

func cursorHomeUnusableReason(rel string) string {
	if runtime.GOOS == "windows" {
		return "this OS does not run the portable form"
	}
	return "there is no executable ssg at ~/" + rel
}

func cursorNoteMcpReplaced(path string, servers map[string]any, key string) {
	if cursorPortableMcpCommandFor(servers, key) != "" {
		return
	}
	for _, k := range []string{key, "ssg-governance"} {
		m, _ := servers[k].(map[string]any)
		cmd, _ := m["command"].(string)
		for _, p := range cursorPortableMcpCommands {
			if cmd == p {
				cursorNoteHostPinned(path, "MCP entry "+k, cursorHomeUnusableReason(strings.TrimPrefix(p, "${userHome}/")))
				return
			}
		}
	}
}

func cursorHomeSsgUsable() bool {
	for _, p := range cursorPortableMcpCommands {
		if cursorIsExecutableFile(filepath.Join(config.Home(), filepath.FromSlash(strings.TrimPrefix(p, "${userHome}/")))) {
			return true
		}
	}
	return false
}

func cursorHookEndsWith(h any, suffix string) bool {
	m, ok := h.(map[string]any)
	if !ok {
		return false
	}
	cmd, ok := m["command"].(string)
	return ok && strings.HasSuffix(strings.TrimSpace(cmd), suffix)
}

func cursorUpsertHook(list any, entry map[string]any, sub string, portableOK bool) []any {
	arr, _ := list.([]any)
	inPlace := portableOK && cursorHasPortableHook(list, sub)
	if inPlace {
		entry["command"] = cursorPortableHookPrefix + sub
	}
	suffix := "hook " + sub
	var out []any
	placed := false
	for _, h := range arr {
		if !cursorHookEndsWith(h, suffix) {
			out = append(out, h)
			continue
		}
		if inPlace && !placed {
			out = append(out, entry)
			placed = true
		}
	}
	if !placed {
		out = append(out, entry)
	}
	return out
}

func cursorWriteHooksJSON(cursorDir string) error {
	hooksPath := filepath.Join(cursorDir, "hooks.json")
	command := cursorHookCommand()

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
		cursorNotePortableHooksReplaced(hooksPath, existingHooks, append(append([]string{}, blocking...), observational...), "cursor", reason)
	}
	cursorUpsertEventHooks(existingHooks, command, "cursor", portableOK, blocking, observational)

	merged := cursorMergedHooksDoc(existing, existingHooks)

	b, mErr := json.MarshalIndent(merged, "", "  ")
	if mErr != nil {
		return mErr
	}
	if wErr := atomicWrite(hooksPath, string(b)+"\n"); wErr != nil {
		return wErr
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", hooksPath)
	return nil
}

func cursorNotePortableHooksReplaced(hooksPath string, existingHooks map[string]any, events []string, sub, reason string) {
	for _, event := range events {
		if cursorHasPortableHook(existingHooks[event], sub) {
			cursorNoteHostPinned(hooksPath, "hook entries", reason)
			break
		}
	}
}

func cursorUpsertEventHooks(existingHooks map[string]any, command, sub string, portableOK bool, blocking, observational []string) {
	for _, event := range blocking {
		existingHooks[event] = cursorUpsertHook(existingHooks[event], map[string]any{"command": command, "timeout": 30, "failClosed": true}, sub, portableOK)
	}
	for _, event := range observational {
		existingHooks[event] = cursorUpsertHook(existingHooks[event], map[string]any{"command": command, "timeout": 30}, sub, portableOK)
	}
}

func cursorMergedHooksDoc(existing, existingHooks map[string]any) map[string]any {
	version := 1
	if v, ok := existing["version"].(float64); ok {
		version = int(v)
	}
	merged := map[string]any{}
	for k, v := range existing {
		merged[k] = v
	}
	merged["version"] = version
	merged["hooks"] = existingHooks
	return merged
}

func cursorApplyNetworkEgressSandbox(cursorDir string) error {
	if os.Getenv("SSG_CURSOR_NETWORK_SANDBOX") == "0" {
		return nil
	}
	sandboxPath := filepath.Join(cursorDir, "sandbox.json")

	existing := initReadJSONObjectOrEmpty(sandboxPath)

	priorPolicy := map[string]any{}
	if p, ok := existing["networkPolicy"].(map[string]any); ok && p != nil {
		priorPolicy = p
	}

	mergedAllow := cursorMergeNetworkAllow(cursorStringArray(priorPolicy["allow"]), cursorNetworkAllowFromEnv())
	nextDefault := cursorNextNetworkDefault(priorPolicy)

	networkPolicy := map[string]any{}
	for k, v := range priorPolicy {
		networkPolicy[k] = v
	}
	networkPolicy["default"] = nextDefault
	networkPolicy["allow"] = mergedAllow
	existing["networkPolicy"] = networkPolicy

	b, mErr := json.MarshalIndent(existing, "", "  ")
	if mErr != nil {
		return mErr
	}
	if wErr := atomicWrite(sandboxPath, string(b)+"\n"); wErr != nil {
		return wErr
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s (network egress: default=%s, %d allowed)\n", sandboxPath, nextDefault, len(mergedAllow))
	return nil
}

func cursorNetworkAllowFromEnv() []string {
	var allowFromEnv []string
	for _, value := range strings.Split(os.Getenv("SSG_CURSOR_NETWORK_ALLOW"), ",") {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			allowFromEnv = append(allowFromEnv, trimmed)
		}
	}
	return allowFromEnv
}

func cursorMergeNetworkAllow(priorAllow, allowFromEnv []string) []string {
	seen := map[string]bool{}
	mergedAllow := []string{}
	for _, value := range append(priorAllow, allowFromEnv...) {
		if !seen[value] {
			seen[value] = true
			mergedAllow = append(mergedAllow, value)
		}
	}
	return mergedAllow
}

func cursorNextNetworkDefault(priorPolicy map[string]any) string {
	if priorDefault, ok := priorPolicy["default"].(string); ok && (priorDefault == "allow" || priorDefault == "deny") {
		return priorDefault
	}
	return "deny"
}

func cursorStringArray(value any) []string {
	arr, ok := value.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func cursorRemoveMCPEntry(mcpConfigPath string) {
	data, err := os.ReadFile(mcpConfigPath)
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
	if _, has := servers["ssg-governance"]; !has {
		return
	}
	delete(servers, "ssg-governance")
	if b, mErr := json.MarshalIndent(cfg, "", "  "); mErr == nil {
		if wErr := atomicWrite(mcpConfigPath, string(b)+"\n"); wErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] Removed ssg-governance from %s\n", mcpConfigPath)
		}
	}
}

func initUninstallCursor(projectDir string) error {
	cursorDir := filepath.Join(projectDir, ".cursor")

	cursorRemoveMCPEntry(filepath.Join(cursorDir, "mcp.json"))
	cursorRemoveMCPEntry(filepath.Join(config.Home(), ".cursor", "mcp.json"))

	ruleFile := filepath.Join(cursorDir, "rules", "ssg-governance.mdc")
	if _, err := os.Stat(ruleFile); err == nil {
		if rmErr := os.Remove(ruleFile); rmErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] Removed %s\n", ruleFile)
		}
	}

	cursorUninstallHooks(filepath.Join(cursorDir, "hooks.json"))
	return nil
}

func cursorUninstallHooks(hooksPath string) {
	data, err := os.ReadFile(hooksPath)
	if err != nil {
		return
	}
	var cfg map[string]any
	if json.Unmarshal(data, &cfg) != nil || cfg == nil {
		return
	}
	hooks, ok := cfg["hooks"].(map[string]any)
	if !ok || !cursorPruneSsgHooks(hooks) {
		return
	}
	if len(hooks) == 0 {
		if rmErr := os.Remove(hooksPath); rmErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] Removed %s\n", hooksPath)
		}
	} else if b, mErr := json.MarshalIndent(cfg, "", "  "); mErr == nil {
		if wErr := atomicWrite(hooksPath, string(b)+"\n"); wErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] Removed SSG hooks from %s\n", hooksPath)
		}
	}
}

func cursorPruneSsgHooks(hooks map[string]any) bool {
	changed := false
	for event, list := range hooks {
		arr, ok := list.([]any)
		if !ok {
			continue
		}
		var kept []any
		for _, h := range arr {
			if !cursorIsSsgHookEntry(h) {
				kept = append(kept, h)
			}
		}
		if len(kept) != len(arr) {
			changed = true
		}
		if len(kept) == 0 {
			delete(hooks, event)
		} else {
			hooks[event] = kept
		}
	}
	return changed
}
