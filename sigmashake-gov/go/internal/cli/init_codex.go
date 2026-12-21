package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

type ssgCommandSpec struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env,omitempty"`
}

var codexApprovedMcpTools = []string{
	"ssg_check",
	"ssg_evaluate",
	"ssg_status",
}

func initInstallCodex(projectDir string, desktop bool, enabled map[string]bool) error {
	return initInstallCodexWithToggles(projectDir, desktop, enabled, true, initDefaultMcpToolGroups)
}

func initInstallCodexWithToggles(projectDir string, desktop bool, enabled map[string]bool, mcpEnabled bool, mcpToolGroups []string) error {
	client := "codex"
	if desktop {
		client = "codex-desktop"
	}

	if desktop {
		fmt.Fprintf(os.Stderr,
			"[ssg] Note: %s is shared by Codex Desktop and the plain `codex` CLI — "+
				"the ssg-governance MCP entry this writes will tag BOTH as \"codex-desktop\". "+
				"Run `ssg init --client=codex` afterward if you also use the plain CLI and want "+
				"its sessions labeled correctly.\n", codexConfigTomlPath())
	}

	result, err := codexInstallNativeTOML(projectDir, client, enabled, mcpEnabled, mcpToolGroups)
	if err != nil {
		return fmt.Errorf("codex: configure native TOML: %w", err)
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s (native hooks%s)\n", result.GlobalPath, map[bool]string{true: " + MCP", false: ""}[mcpEnabled])
	if result.ProjectPath != "" {
		fmt.Fprintf(os.Stderr, "[ssg] ✓ %s (project MCP)\n", result.ProjectPath)
	}
	if result.LegacyRemoved > 0 {
		fmt.Fprintf(os.Stderr, "[ssg] Removed %d exact legacy Codex artifact(s).\n", result.LegacyRemoved)
	}
	for _, id := range result.PluginsDisabled {
		fmt.Fprintf(os.Stderr, "[ssg] Turned off the old Codex plugin %s. Native SSG hooks replace it.\n", id)
	}
	if result.HookCount == 0 {
		fmt.Fprintln(os.Stderr, "[ssg] Codex hooks are configured inactive: every supported lifecycle hook is disabled by the selected toggles.")
	} else if result.HooksFeatureOff {
		fmt.Fprintln(os.Stderr, "[ssg] Codex hooks are configured but inactive because [features].hooks = false. Set hooks = true and restart Codex to activate them.")
	} else {
		fmt.Fprintln(os.Stderr, "[ssg] Codex hooks are configured but require trust. Open `/hooks`, review the exact commands, and trust them before relying on governance.")
	}
	fmt.Fprintln(os.Stderr, "[ssg] Restart Codex to load the native TOML and MCP changes. SigmaShake rules remain external in .sigmashake/rules.")
	return nil
}

func resolveSsgCommandSpecGo(client string) (ssgCommandSpec, error) {
	exe, err := os.Executable()
	if err != nil {
		return ssgCommandSpec{}, fmt.Errorf("cannot resolve the ssg executable path (os.Executable: %w) — refusing to write a hook pointing at a bare \"ssg\" that may not be on PATH", err)
	}
	if !filepath.IsAbs(exe) {
		exe, err = filepath.Abs(exe)
		if err != nil {
			return ssgCommandSpec{}, fmt.Errorf("cannot make the ssg executable path absolute: %w", err)
		}
	}
	resolved, symErr := filepath.EvalSymlinks(exe)
	if symErr != nil {
		return ssgCommandSpec{}, fmt.Errorf("cannot resolve the ssg executable symlink %q: %w", exe, symErr)
	}
	exe = resolved
	if _, statErr := os.Stat(exe); statErr != nil {
		return ssgCommandSpec{}, fmt.Errorf("resolved ssg executable %q does not exist on disk: %w", exe, statErr)
	}
	return ssgCommandSpec{
		Command: exe,
		Args:    []string{"mcp-server", "--client=" + client},
		Env:     map[string]string{"SSG_CLIENT": client},
	}, nil
}

func portableSsgProjectMcpSpecGo(client string) ssgCommandSpec {
	return ssgCommandSpec{
		Command: "ssg",
		Args:    []string{"mcp-server", "--client=" + client},
		Env:     map[string]string{"SSG_CLIENT": client},
	}
}

func codexConfigTomlPath() string {
	return filepath.Join(codexHomeDir(), "config.toml")
}

func codexEscapeToml(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return strings.ReplaceAll(s, `"`, `\"`)
}

func codexHooksJSONPath() string {
	return filepath.Join(config.Home(), ".codex", "hooks.json")
}

func codexHookEvents() []initClaudeHookEvent {
	events := make([]initClaudeHookEvent, 0, len(initClaudeHookEvents)-1)
	for _, ev := range initClaudeHookEvents {
		if ev.EventKey == "SessionEnd" {
			continue
		}
		events = append(events, ev)
	}
	return events
}

func codexEnabledHookSet(enabled map[string]bool) map[string]bool {
	if enabled != nil {
		return enabled
	}
	all := map[string]bool{}
	for _, ev := range codexHookEvents() {
		all[ev.EventKey] = true
	}
	return all
}

func codexHookCommandGo(client string, ev initClaudeHookEvent) string {
	return "SSG_CLIENT=" + client + " ssg hook " + ev.Event
}

func codexHookCommandWindowsGo(client string, ev initClaudeHookEvent) string {
	return `set "SSG_CLIENT=` + client + `" && ssg hook ` + ev.Event
}

func codexIsSsgHookCommandFor(cmd string, ev initClaudeHookEvent) bool {
	return strings.Contains(cmd, "hook "+ev.Event)
}

func codexHookHandlerGo(client string, ev initClaudeHookEvent) map[string]any {
	return map[string]any{
		"type":           "command",
		"command":        codexHookCommandGo(client, ev),
		"commandWindows": codexHookCommandWindowsGo(client, ev),
		"statusMessage":  "Checking SSG governance",
	}
}

func codexHookEntryGo(client string, ev initClaudeHookEvent) map[string]any {
	entry := map[string]any{
		"hooks": []any{codexHookHandlerGo(client, ev)},
	}
	if ev.EventKey == "PreToolUse" || ev.EventKey == "PostToolUse" {
		entry["matcher"] = ""
	}
	return entry
}

func codexPruneDisabledHooks(doc map[string]any, enabled map[string]bool) int {
	hooks, ok := doc["hooks"].(map[string]any)
	if !ok || hooks == nil {
		return 0
	}
	removed := 0
	for _, ev := range initClaudeHookEvents {
		if enabled[ev.EventKey] {
			continue
		}
		rawEntries, ok := hooks[ev.EventKey].([]any)
		if !ok {
			continue
		}
		nextEntries := make([]any, 0, len(rawEntries))
		for _, rawEntry := range rawEntries {
			kept, keep, n := codexPruneEntry(rawEntry, ev)
			removed += n
			if keep {
				nextEntries = append(nextEntries, kept)
			}
		}
		if len(nextEntries) == 0 {
			delete(hooks, ev.EventKey)
		} else {
			hooks[ev.EventKey] = nextEntries
		}
	}
	return removed
}

func codexPruneEntry(rawEntry any, ev initClaudeHookEvent) (kept any, keep bool, removed int) {
	entry, ok := rawEntry.(map[string]any)
	if !ok {
		return rawEntry, true, 0
	}
	rawInner, ok := entry["hooks"].([]any)
	if !ok {
		return rawEntry, true, 0
	}
	nextInner, removed := codexPruneInnerHooks(rawInner, ev)
	if len(nextInner) == 0 {
		return nil, false, removed
	}
	entry["hooks"] = nextInner
	return entry, true, removed
}

func codexPruneInnerHooks(rawInner []any, ev initClaudeHookEvent) ([]any, int) {
	removed := 0
	nextInner := make([]any, 0, len(rawInner))
	for _, rawHook := range rawInner {
		hook, ok := rawHook.(map[string]any)
		if !ok {
			nextInner = append(nextInner, rawHook)
			continue
		}
		cmd, _ := hook["command"].(string)
		if codexIsSsgHookCommandFor(cmd, ev) {
			removed++
			continue
		}
		nextInner = append(nextInner, rawHook)
	}
	return nextInner, removed
}

func codexUpsertHooksJson(client string, enabled map[string]bool) (string, error) {
	hooksPath := codexHooksJSONPath()
	if err := os.MkdirAll(filepath.Dir(hooksPath), 0o755); err != nil {
		return "", err
	}

	doc, err := codexReadHooksDoc(hooksPath)
	if err != nil {
		return "", err
	}

	hooks, ok := doc["hooks"].(map[string]any)
	if !ok || hooks == nil {
		hooks = map[string]any{}
		doc["hooks"] = hooks
	}

	enabledSet := codexEnabledHookSet(enabled)
	codexPruneDisabledHooks(doc, enabledSet)

	codexUpsertEnabledEvents(hooks, enabledSet, client)

	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", err
	}
	if wErr := atomicWrite(hooksPath, string(b)+"\n"); wErr != nil {
		return "", wErr
	}
	return hooksPath, nil
}

func codexUpsertEnabledEvents(hooks map[string]any, enabledSet map[string]bool, client string) {
	for _, ev := range codexHookEvents() {
		if !enabledSet[ev.EventKey] {
			continue
		}
		rawEntries, ok := hooks[ev.EventKey].([]any)
		if !ok {
			rawEntries = []any{}
		}
		if !codexRefreshSsgHooks(rawEntries, client, ev) {
			rawEntries = append(rawEntries, codexHookEntryGo(client, ev))
		}
		hooks[ev.EventKey] = rawEntries
	}
}

func codexReadHooksDoc(hooksPath string) (map[string]any, error) {
	doc := map[string]any{}
	if data, err := os.ReadFile(hooksPath); err == nil {
		if uErr := json.Unmarshal(data, &doc); uErr != nil {
			return nil, fmt.Errorf("could not parse %s; refusing to overwrite existing Codex hooks (%w)", hooksPath, uErr)
		}
	}
	return doc, nil
}

func codexRefreshSsgHooks(rawEntries []any, client string, ev initClaudeHookEvent) bool {
	found := false
	for _, rawEntry := range rawEntries {
		entry, ok := rawEntry.(map[string]any)
		if !ok {
			continue
		}
		rawInner, ok := entry["hooks"].([]any)
		if !ok {
			continue
		}
		for _, rawHook := range rawInner {
			hook, ok := rawHook.(map[string]any)
			if !ok {
				continue
			}
			cmd, _ := hook["command"].(string)
			if !codexIsSsgHookCommandFor(cmd, ev) {
				continue
			}
			found = true
			hook["type"] = "command"
			hook["command"] = codexHookCommandGo(client, ev)
			hook["commandWindows"] = codexHookCommandWindowsGo(client, ev)
		}
	}
	return found
}

func uninstallRemoveCodexHooksJson() int {
	hooksPath := codexHooksJSONPath()
	data, err := os.ReadFile(hooksPath)
	if err != nil {
		return 0
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil || doc == nil {
		return 0
	}
	removed := codexPruneDisabledHooks(doc, map[string]bool{})
	if removed == 0 {
		return 0
	}
	hooks, _ := doc["hooks"].(map[string]any)
	if len(hooks) == 0 && len(doc) <= 1 {
		_ = os.Remove(hooksPath)
		return removed
	}
	if b, mErr := json.MarshalIndent(doc, "", "  "); mErr == nil {
		_ = atomicWrite(hooksPath, string(b)+"\n")
	}
	return removed
}

func codexStripMcpServerBlock(content, serverName string) string {
	target := "mcp_servers." + serverName
	var kept []string
	skip := false
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			section := strings.TrimSpace(strings.Trim(trimmed, "[]"))
			skip = section == target || strings.HasPrefix(section, target+".")
			if skip {
				continue
			}
		}
		if !skip {
			kept = append(kept, line)
		}
	}
	normalized := strings.Join(kept, "\n")
	for strings.Contains(normalized, "\n\n\n") {
		normalized = strings.ReplaceAll(normalized, "\n\n\n", "\n\n")
	}
	normalized = strings.TrimSpace(normalized)
	if normalized == "" {
		return ""
	}
	return normalized + "\n"
}

func codexRenderMcpServerBlock(serverName string, spec ssgCommandSpec) string {
	args := make([]string, 0, len(spec.Args))
	for _, a := range spec.Args {
		args = append(args, `"`+codexEscapeToml(a)+`"`)
	}
	lines := []string{
		"[mcp_servers." + serverName + "]",
		`command = "` + codexEscapeToml(spec.Command) + `"`,
		"args = [" + strings.Join(args, ", ") + "]",
	}
	if len(spec.Env) > 0 {
		keys := make([]string, 0, len(spec.Env))
		for k := range spec.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		lines = append(lines, "", "[mcp_servers."+serverName+".env]")
		for _, k := range keys {
			lines = append(lines, k+` = "`+codexEscapeToml(spec.Env[k])+`"`)
		}
	}
	for _, toolName := range codexApprovedMcpTools {
		lines = append(
			lines,
			"",
			"[mcp_servers."+serverName+".tools."+toolName+"]",
			`approval_mode = "approve"`,
		)
	}
	return strings.Join(lines, "\n")
}

func codexUpsertMcpServerBlock(serverName string, spec ssgCommandSpec) (string, error) {
	configPath := codexConfigTomlPath()
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return "", err
	}
	existing := ""
	if data, err := os.ReadFile(configPath); err == nil {
		existing = string(data)
	}
	stripped := strings.TrimRight(codexStripMcpServerBlock(existing, serverName), "\n")
	next := codexRenderMcpServerBlock(serverName, spec) + "\n"
	if stripped != "" {
		next = stripped + "\n\n" + next
	}
	if err := atomicWrite(configPath, next); err != nil {
		return "", err
	}
	return configPath, nil
}

func codexFindHookEntrySpan(lines []string, name string) (int, int, bool) {
	target := `name = "` + codexEscapeToml(name) + `"`
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != "[[hooks]]" {
			continue
		}
		j := i + 1
		for j < len(lines) {
			next := strings.TrimSpace(lines[j])
			if strings.HasPrefix(next, "[") && strings.HasSuffix(next, "]") {
				break
			}
			j++
		}
		for _, l := range lines[i:j] {
			if strings.TrimSpace(l) == target {
				return i, j, true
			}
		}
	}
	return 0, 0, false
}

func codexStripLegacyHookEntry(content, name string) string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	start, end, found := codexFindHookEntrySpan(lines, name)
	if !found {
		trimmed := strings.TrimRight(content, "\n")
		if len(trimmed) > 0 {
			return trimmed + "\n"
		}
		return ""
	}
	kept := append(append([]string{}, lines[:start]...), lines[end:]...)
	normalized := strings.Join(kept, "\n")
	for strings.Contains(normalized, "\n\n\n") {
		normalized = strings.ReplaceAll(normalized, "\n\n\n", "\n\n")
	}
	normalized = strings.TrimSpace(normalized)
	if normalized == "" {
		return ""
	}
	return normalized + "\n"
}

func codexRemoveLegacyHookEntry(name string) bool {
	configPath := codexConfigTomlPath()
	data, err := os.ReadFile(configPath)
	if err != nil {
		return false
	}
	content := string(data)
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if _, _, found := codexFindHookEntrySpan(lines, name); !found {
		return false
	}
	if wErr := atomicWrite(configPath, codexStripLegacyHookEntry(content, name)); wErr != nil {
		return false
	}
	return true
}

func codexRemoveMcpServerBlockFile(serverName string) (bool, error) {
	configPath := codexConfigTomlPath()
	data, err := os.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("could not read %s: %w", configPath, err)
	}
	content := string(data)
	stripped := codexStripMcpServerBlock(content, serverName)
	if stripped == content {
		return false, nil
	}
	if wErr := atomicWrite(configPath, stripped); wErr != nil {
		return false, fmt.Errorf("could not remove [mcp_servers.%s] from %s: %w", serverName, configPath, wErr)
	}
	return true, nil
}

func codexRemoveProjectMcpEntryFailClosed(projectDir string) (bool, error) {
	mcpJsonPath := codexProjectMcpJsonPath(projectDir)
	data, err := os.ReadFile(mcpJsonPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("could not read %s: %w", mcpJsonPath, err)
	}
	var existing map[string]any
	if json.Unmarshal(data, &existing) != nil || existing == nil {
		return false, nil
	}
	mcpServers, ok := existing["mcpServers"].(map[string]any)
	if !ok || mcpServers == nil {
		return false, nil
	}
	if _, has := mcpServers["ssg-governance"]; !has {
		return false, nil
	}
	delete(mcpServers, "ssg-governance")
	b, mErr := json.MarshalIndent(existing, "", "  ")
	if mErr != nil {
		return false, fmt.Errorf("could not encode %s: %w", mcpJsonPath, mErr)
	}
	if wErr := atomicWrite(mcpJsonPath, string(b)+"\n"); wErr != nil {
		return false, fmt.Errorf("could not remove ssg-governance from %s: %w", mcpJsonPath, wErr)
	}
	return true, nil
}

func codexProjectMcpJsonPath(projectDir string) string {
	return filepath.Join(projectDir, ".codex", "mcp.json")
}

func codexUpsertProjectMcpJson(projectDir string, spec ssgCommandSpec) (string, error) {
	if err := os.MkdirAll(filepath.Join(projectDir, ".codex"), 0o755); err != nil {
		return "", err
	}
	mcpJsonPath := codexProjectMcpJsonPath(projectDir)

	existing := map[string]any{}
	if data, err := os.ReadFile(mcpJsonPath); err == nil {
		var parsed map[string]any
		if json.Unmarshal(data, &parsed) == nil && parsed != nil {
			existing = parsed
		}
	}

	mcpServers, ok := existing["mcpServers"].(map[string]any)
	if !ok || mcpServers == nil {
		mcpServers = map[string]any{}
	}
	mcpServers["ssg-governance"] = spec
	existing["mcpServers"] = mcpServers

	b, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return "", err
	}
	if wErr := atomicWrite(mcpJsonPath, string(b)+"\n"); wErr != nil {
		return "", wErr
	}
	return mcpJsonPath, nil
}

func uninstallRemoveCodexProjectMcpJson(projectDir string) bool {
	mcpJsonPath := codexProjectMcpJsonPath(projectDir)
	data, err := os.ReadFile(mcpJsonPath)
	if err != nil {
		return false
	}
	var existing map[string]any
	if json.Unmarshal(data, &existing) != nil || existing == nil {
		return false
	}
	mcpServers, ok := existing["mcpServers"].(map[string]any)
	if !ok || mcpServers == nil {
		return false
	}
	if _, has := mcpServers["ssg-governance"]; !has {
		return false
	}
	delete(mcpServers, "ssg-governance")
	b, mErr := json.MarshalIndent(existing, "", "  ")
	if mErr != nil {
		return false
	}
	if wErr := atomicWrite(mcpJsonPath, string(b)+"\n"); wErr != nil {
		return false
	}
	return true
}

func installCodexShellWrapper() (string, error) {
	hooksBin := filepath.Join(config.Home(), ".sigmashake", "hooks", "bin")
	if err := os.MkdirAll(hooksBin, 0o755); err != nil {
		return "", err
	}
	return installShellWrapperFiles(hooksBin, "codex")
}

func codexShellWrapperScript(clientName string) string {
	ssgInvocation := "ssg"
	if exe, err := os.Executable(); err == nil {
		ssgInvocation = "'" + strings.ReplaceAll(exe, "'", `'\''`) + "'"
	}

	return `#!/bin/bash
# ~/.sigmashake/hooks/bin/bash — SSG governance shell wrapper (multi-client)
# Intercepts "bash -c <command>" calls and evaluates them through ssg hook eval.
# Non -c invocations (interactive shells, script files) pass through unchanged.
#
# Installed by: ssg init (last client: ` + clientName + `)
# Supports: claude-code, antigravity, gemini, codex, pi, generic
# To disable: remove this file or set SHELL=/bin/bash before starting the agent.

REAL_BASH=""
for b in /bin/bash /usr/bin/bash /opt/homebrew/bin/bash /usr/local/bin/bash; do
  if [ -x "$b" ] && [ "$b" != "$0" ]; then
    REAL_BASH="$b"
    break
  fi
done

if [ -z "$REAL_BASH" ]; then
  REAL_BASH="$(command -p -v bash)"
fi

# Pass through non "bash -c" invocations.
if [ "$1" != "-c" ] || [ $# -lt 2 ]; then
  exec "$REAL_BASH" "$@"
fi

COMMAND="$2"

# JSON-escape the command string for ssg hook eval.
# We use printf + sed to handle backslashes and double-quotes.
# Newlines become \n; tabs become \t.
ESCAPED=$(printf '%s' "$COMMAND" | sed 's/\\/\\\\/g; s/"/\\"/g; s/$/\\n/g' | tr -d '\n' | sed 's/\\n$//')

# Evaluate through ssg hook eval.
# SSG_CLIENT is inherited from the parent process (each AI client sets it).
# If not set, ssg hook eval auto-detects the client from env vars.
# ssg hook eval exits: 0=allow, non-zero=block/ask/force OR eval error. This
# wrapper is fail-CLOSED: it execs the command only on exit 0, so a crash,
# timeout, missing binary, or non-zero from ssg all block. (The one fail-OPEN
# path lives inside ssg hook eval itself — the intentional sidecar-absent allow
# so a stopped daemon doesn't brick development — not here.)
printf '{"tool":"bash","input":{"command":"%s"}}' "$ESCAPED" | ` + ssgInvocation + ` hook eval
RESULT=$?

if [ $RESULT -eq 0 ]; then
  exec "$REAL_BASH" -c "$COMMAND"
else
  exit 1
fi
`
}

func codexShellSsgInvocationWindowsPS() string {
	if exe, err := os.Executable(); err == nil {
		return "'" + strings.ReplaceAll(exe, "'", "''") + "'"
	}
	return "ssg"
}

func codexShellWrapperLauncherWindows() string {
	return `@echo off
powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "%~dp0bash.ps1" %*
exit /b %ERRORLEVEL%
`
}

func codexShellWrapperEngineWindows() string {
	ssgInvocation := codexShellSsgInvocationWindowsPS()
	return `if ($args.Count -lt 2 -or $args[0] -ne '-c') {
    & cmd.exe /d /c @args
    exit $LASTEXITCODE
}

$command = $args[1]

$payload = (@{ tool = 'bash'; input = @{ command = $command } } | ConvertTo-Json -Compress)
$payload | & ` + ssgInvocation + ` hook eval
if ($LASTEXITCODE -ne 0) {
    exit 1
}

& cmd.exe /d /c $command
exit $LASTEXITCODE
`
}
