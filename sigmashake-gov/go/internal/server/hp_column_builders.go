package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

var hpColumnBuilders = map[string]func(*hpCtx, *hpColumn){
	"claude-code": hpBuildClaude,
	"codex":       hpBuildCodex,
	"cursor":      hpBuildCursor,
	"copilot":     hpBuildCopilot,
	"opencode":    hpBuildOpenCode,
	"antigravity": hpBuildAntigravity,
	"agy":         hpBuildAntigravity,
	"grok":        hpBuildGrok,
	"generic-mcp": hpBuildGenericMCP,
}

func hpBuildColumn(c *hpCtx, hid string) *hpColumn {
	det := c.Det[hid]
	col := newHPColumn(hid, det)
	if det.Loc.Kind == "cli" {
		col.version = hpBinVersionAt(det.Loc.Path)
	} else {
		col.version = hpLocVersion(det.Loc)
		col.detail = det.Loc.Reason + " (not run: a GUI app or editor extension is read, never started)"
	}
	if build := hpColumnBuilders[hid]; build != nil {
		build(c, col)
	}
	for _, fn := range hpColumnEnhancers[hid] {
		fn(c, col)
	}
	return col
}

func hpInfoFile(ok bool, okText, missText string) hpFactInfo {
	if ok {
		return hpFactInfo{OK: true, Text: okText}
	}
	return hpFactInfo{Text: missText}
}

type hpMcpSource struct {
	cmds []string
	from string
}

func hpFirstMcpSource(sources ...func() hpMcpSource) hpMcpSource {
	for _, get := range sources {
		if src := get(); len(src.cmds) > 0 {
			return src
		}
	}
	return hpMcpSource{}
}

func hpJSONFileMcp(body, from, container string) hpMcpSource {
	doc, ok := hpJSONObject(body)
	if !ok {
		return hpMcpSource{}
	}
	return hpMcpSource{cmds: hpMcpEntryCommands(doc, container), from: from}
}

type hpJSONFile struct {
	path string
	doc  map[string]any
}

type hpFileBody struct{ path, body string }

func hpParsedJSONFiles(files ...hpFileBody) []hpJSONFile {
	var out []hpJSONFile
	for _, f := range files {
		if doc, ok := hpJSONObject(f.body); ok {
			out = append(out, hpJSONFile{path: f.path, doc: doc})
		}
	}
	return out
}

func hpFirstFileCommands(files []hpJSONFile, get func(map[string]any) []string) ([]string, string) {
	for _, f := range files {
		if cmds := get(f.doc); len(cmds) > 0 {
			return cmds, f.path
		}
	}
	return nil, ""
}

func hpAllFileCommands(files []hpJSONFile, get func(map[string]any) []string, proves, names func(cmds []string) bool) ([]string, string) {
	var all []string
	var pick hpFilePick
	for _, f := range files {
		cmds := get(f.doc)
		if len(cmds) == 0 {
			continue
		}
		pick.note(f.path, cmds, proves, names)
		all = append(all, cmds...)
	}
	return all, pick.source()
}

type hpFilePick struct{ anyCmd, proven, named string }

func (p *hpFilePick) note(path string, cmds []string, proves, names func(cmds []string) bool) {
	if p.anyCmd == "" {
		p.anyCmd = path
	}
	if p.proven == "" && proves != nil && proves(cmds) {
		p.proven = path
	}
	if p.named == "" && names != nil && names(cmds) {
		p.named = path
	}
}

func (p hpFilePick) source() string {
	for _, from := range []string{p.proven, p.named, p.anyCmd} {
		if from != "" {
			return from
		}
	}
	return ""
}

func hpFilePaths(groups ...[]hpJSONFile) []string {
	n := 0
	for _, g := range groups {
		n += len(g)
	}
	paths := make([]string, 0, n)
	for _, g := range groups {
		for _, f := range g {
			paths = append(paths, f.path)
		}
	}
	return paths
}

type hpRuns struct {
	found, runnable bool
	first           string
}

func hpFindRuns(cmds []string, sub ...string) hpRuns {
	found, runnable, first := hpAnyCommandRunsSsg(cmds, sub...)
	return hpRuns{found: found, runnable: runnable, first: first}
}

func hpHookFact(r hpRuns, okText string, notRun func(first string) string, missing string) hpFactInfo {
	switch {
	case r.runnable:
		return hpFactInfo{OK: true, Text: okText}
	case r.found:
		return hpFactInfo{Text: notRun(hpShortCmd(r.first))}
	}
	return hpFactInfo{Text: missing}
}

func notWiredCmd(where string) func(string) string {
	return func(first string) string {
		return fmt.Sprintf("the SSG hook in %s does not run on this host: %s does not resolve to an executable (not wired)", where, first)
	}
}

func hpMcpWiring(who string, rawCmds []string, from, missing string) hpFactInfo {
	if len(rawCmds) == 0 {
		return hpFactInfo{Text: missing}
	}
	cmds := hpResolveUserPrograms(rawCmds, "")
	if ok, cmd := hpAnyProgramRunnable(cmds); ok {
		return hpFactInfo{OK: true, Ssg: hpAnySsgProgramRunnable(cmds), Text: fmt.Sprintf("the ssg-governance MCP entry in %s runs on this host (%s)", from, hpShortCmd(cmd))}
	}
	return hpFactInfo{Text: fmt.Sprintf("the ssg-governance MCP entry in %s does not run on this host: %s does not resolve to an executable (not wired)", from, hpShortCmd(rawCmds[0]))}
}

func hpShortCmd(cmd string) string {
	if len(cmd) > 100 {
		return cmd[:100] + "..."
	}
	return cmd
}

type hpClaudeCfg struct {
	body, label, home string
	doc               map[string]any
	valid             bool
}

func hpReadClaudeCfg(home string) hpClaudeCfg {
	path, label := hpClaudeSettingsPath(home)
	body := hpReadFile(path)
	doc, valid := hpJSONObject(body)
	return hpClaudeCfg{body: body, label: label, home: home, doc: doc, valid: valid}
}

func hpReadClaudeProjectCfg(c *hpCtx, col *hpColumn, home, file string) (hpClaudeCfg, bool) {
	body, path := c.projectFile(col, ".claude", file)
	if path == "" {
		return hpClaudeCfg{}, false
	}
	doc, valid := hpJSONObject(body)
	return hpClaudeCfg{body: body, label: path, home: home, doc: doc, valid: valid}, true
}

type hpClaudeCfgs []hpClaudeCfg

func hpReadClaudeCfgs(c *hpCtx, col *hpColumn) hpClaudeCfgs {
	cfgs := hpClaudeCfgs{hpReadClaudeCfg(c.Env.Home)}
	for _, file := range []string{"settings.json", "settings.local.json"} {
		if proj, ok := hpReadClaudeProjectCfg(c, col, c.Env.Home, file); ok {
			cfgs = append(cfgs, proj)
		}
	}
	return cfgs
}

func (cfg hpClaudeCfg) configFact() hpFactInfo {
	switch {
	case cfg.valid:
		return hpFactInfo{OK: true, Text: cfg.label + " exists and parses"}
	case cfg.body == "":
		return hpFactInfo{Text: cfg.label + " is missing"}
	}
	return hpFactInfo{Text: cfg.label + " is not valid JSON"}
}

func (cfgs hpClaudeCfgs) configFact() hpFactInfo {
	for _, cfg := range cfgs {
		if cfg.valid {
			return cfg.configFact()
		}
	}
	return cfgs[0].configFact()
}

func (cfg hpClaudeCfg) permissionsFact() hpFactInfo {
	if cfg.valid && hpMapAt(cfg.doc, "permissions") != nil {
		return hpFactInfo{OK: true, Text: cfg.label + " carries a permissions block (allow/deny path rules)"}
	}
	return hpFactInfo{Text: cfg.label + " has no permissions block to enumerate writable roots"}
}

func (cfgs hpClaudeCfgs) permissionsFact() hpFactInfo {
	for _, cfg := range cfgs {
		if f := cfg.permissionsFact(); f.OK {
			return f
		}
	}
	return cfgs[0].permissionsFact()
}

func (cfg hpClaudeCfg) hookCommands(event string) []string {
	if !cfg.valid {
		return nil
	}
	hooks, _ := cfg.doc["hooks"].(map[string]any)
	env := hpFormEnv{Home: cfg.home}
	cmds := hpCollectCommands(hooks[event])
	out := make([]string, len(cmds))
	for i, c := range cmds {
		out[i] = hpResolveCommandForms(c, env, false)
	}
	return out
}

func (cfg hpClaudeCfg) wiring(event, sub string) (info hpFactInfo, registered bool) {
	if !cfg.valid || !config.RegistersSsgHook(cfg.body, event, sub) {
		return hpFactInfo{Text: fmt.Sprintf("no SSG %s hook ('ssg hook %s') is registered in %s: run `ssg init`", event, sub, cfg.label)}, false
	}
	runs := hpFindRuns(cfg.hookCommands(event), "hook", sub)
	return hpHookFact(runs,
		fmt.Sprintf("the SSG %s hook ('ssg hook %s') is registered in %s and its command runs on this host", event, sub, cfg.label),
		func(first string) string {
			return fmt.Sprintf("the SSG %s hook is registered in %s but its command does not run on this host (%s)", event, cfg.label, first)
		},
		fmt.Sprintf("the SSG %s hook is registered in %s but its command form could not be checked", event, cfg.label)), true
}

func (cfgs hpClaudeCfgs) wiring(event, sub string) hpFactInfo {
	var firstRegistered *hpFactInfo
	for _, cfg := range cfgs {
		info, registered := cfg.wiring(event, sub)
		switch {
		case info.OK:
			return info
		case registered && firstRegistered == nil:
			i := info
			firstRegistered = &i
		}
	}
	if firstRegistered != nil {
		return *firstRegistered
	}
	info, _ := cfgs[0].wiring(event, sub)
	return info
}

func (cfg hpClaudeCfg) mcpSource(c *hpCtx, col *hpColumn) hpMcpSource {
	return hpFirstMcpSource(
		func() hpMcpSource {
			body, p := c.projectFile(col, ".mcp.json")
			return hpJSONFileMcp(body, p, "mcpServers")
		},
		func() hpMcpSource {
			if !cfg.valid {
				return hpMcpSource{}
			}
			return hpMcpSource{cmds: hpMcpEntryCommands(cfg.doc, "mcpServers"), from: cfg.label}
		},
		func() hpMcpSource {
			cj := filepath.Join(c.Env.Home, ".claude.json")
			if fi, err := os.Stat(cj); err != nil || fi.Size() >= hpClaudeJSONMaxBytes {
				return hpMcpSource{}
			}
			return hpJSONFileMcp(hpReadClaudeJSON(cj), "~/.claude.json", "mcpServers")
		})
}

func hpBuildClaude(c *hpCtx, col *hpColumn) {
	cfgs := hpReadClaudeCfgs(c, col)
	cfg := cfgs[0]
	col.baseC = cfgs.configFact()
	col.capC["writable-root-scoping"] = cfgs.permissionsFact()
	col.rHook = cfgs.wiring("PreToolUse", "eval")
	col.capR["post-tool-hook"] = cfgs.wiring("PostToolUse", "post-eval")
	src := cfg.mcpSource(c, col)
	col.rMCP = hpMcpWiring("Claude Code", src.cmds, src.from,
		"no ssg-governance MCP entry in a project .mcp.json, "+cfg.label+" or ~/.claude.json")
}

const hpCodexLabel = "~/.codex/config.toml"

func hpCodexHookFact(cmds []string, sub, what string) hpFactInfo {
	return hpHookFact(hpFindRuns(cmds, "hook", sub),
		fmt.Sprintf("the SSG %s hook span ('ssg hook %s') in %s runs on this host", what, sub, hpCodexLabel),
		func(first string) string {
			return fmt.Sprintf("the SSG %s hook span in %s does not run on this host (%s)", what, hpCodexLabel, first)
		},
		fmt.Sprintf("no SSG %s hook span ('ssg hook %s') in %s: run `ssg init --client=codex`", what, sub, hpCodexLabel))
}

func hpCodexConfigFacts(col *hpColumn, cfgPath, body string, tables []hpTomlTable) {
	label := hpCodexLabel
	has := func(key string) bool { return body != "" && hpTomlHasKey(tables, key) }
	col.baseC = hpInfoFile(body != "", label+" exists", label+" is missing")
	col.capC["approval-modes"] = hpInfoFile(has("approval_policy"), label+" sets approval_policy", label+" sets no approval_policy key")
	col.capC["filesystem-sandbox"] = hpInfoFile(has("sandbox_mode"), label+" sets sandbox_mode", label+" sets no sandbox_mode key")
	col.capC["writable-root-scoping"] = hpInfoFile(has("writable_roots"), label+" lists writable_roots", label+" lists no writable_roots")
	col.capC["network-egress-control"] = hpInfoFile(has("network_access") || has("sandbox_mode"),
		label+" sets network_access or sandbox_mode", label+" sets neither network_access nor sandbox_mode")
	col.capC["install-config-preserve-restore"] = hpInfoFile(hpFileExists(cfgPath+".ssg-bak"),
		"the preserve file ~/.codex/config.toml.ssg-bak exists next to the managed config", "no preserve file ~/.codex/config.toml.ssg-bak next to the config")
}

func hpBuildCodex(c *hpCtx, col *hpColumn) {
	cfgPath := filepath.Join(c.Env.Home, ".codex", "config.toml")
	body := hpReadFile(cfgPath)
	tables := hpTomlTables(body)
	hpCodexConfigFacts(col, cfgPath, body, tables)
	userCmds := func(prefix string) []string {
		return hpResolveUserHookCommands(hpTomlCommands(tables, prefix), c.Env.Home)
	}
	col.rHook = hpCodexHookFact(userCmds("[[hooks.PreToolUse"), "codex", "PreToolUse")
	col.capR["post-tool-hook"] = hpCodexHookFact(userCmds("[[hooks.PostToolUse"), "post-eval", "PostToolUse")
	col.rMCP = hpMcpWiring("Codex", hpTomlCommands(tables, "[mcp_servers.ssg-governance"), hpCodexLabel,
		"no [mcp_servers.ssg-governance] block in "+hpCodexLabel)
}

func hpCursorFiles(c *hpCtx, col *hpColumn) (hooks, mcps []hpJSONFile) {
	ph, php := c.projectFile(col, ".cursor", "hooks.json")
	pm, pmp := c.projectFile(col, ".cursor", "mcp.json")
	uh := filepath.Join(c.Env.Home, ".cursor", "hooks.json")
	um := filepath.Join(c.Env.Home, ".cursor", "mcp.json")
	hooks = hpParsedJSONFiles(hpFileBody{php, ph}, hpFileBody{uh, hpReadFile(uh)})
	mcps = hpParsedJSONFiles(hpFileBody{pmp, pm}, hpFileBody{um, hpReadFile(um)})
	for _, f := range hooks {
		env := hpFormEnv{Home: c.Env.Home}
		if f.path == php {
			env.Root = c.Root
		}
		hpResolveDocForms(f.doc, env, false)
	}
	for _, f := range mcps {
		hpResolveDocForms(f.doc, hpFormEnv{Home: c.Env.Home}, true)
	}
	return hooks, mcps
}

func hpCursorSandboxFacts(c *hpCtx, col *hpColumn) {
	sb, sp := c.projectFile(col, ".cursor", "sandbox.json")
	sandbox := hpCursorSandbox{}
	if sb != "" {
		sandbox = hpReadCursorSandbox(c.Root)
	}
	missing := ".cursor/sandbox.json is missing or unparseable at the project root"
	switch {
	case sandbox.Present && hpValidCursorSandboxType(sandbox.Type):
		col.capC["filesystem-sandbox"] = hpFactInfo{OK: true, Text: fmt.Sprintf("%s declares type=%s", sp, sandbox.Type)}
	case sandbox.Present:
		col.capC["filesystem-sandbox"] = hpFactInfo{Text: fmt.Sprintf("%s is present, but sandbox type %q is missing or unsupported", sp, sandbox.Type)}
	default:
		col.capC["filesystem-sandbox"] = hpFactInfo{Text: missing}
	}
	col.capC["writable-root-scoping"] = hpInfoFile(sandbox.Present,
		fmt.Sprintf("%s: additionalReadwritePaths=%d, additionalReadonlyPaths=%d", sp, len(sandbox.AdditionalReadwritePaths), len(sandbox.AdditionalReadonlyPaths)),
		missing)
	switch {
	case sandbox.NetworkDefault == "deny":
		col.capC["network-egress-control"] = hpFactInfo{OK: true,
			Text: fmt.Sprintf("%s networkPolicy: default=deny, allow=%d", sp, len(sandbox.NetworkAllow))}
	case sandbox.NetworkDefault != "" || len(sandbox.NetworkAllow) > 0:
		def := sandbox.NetworkDefault
		if def == "" {
			def = "<unset>"
		}
		col.capC["network-egress-control"] = hpFactInfo{
			Text: fmt.Sprintf("%s networkPolicy: default=%s, allow=%d. Only default=deny controls egress, so the fact is not credited", sp, def, len(sandbox.NetworkAllow))}
	default:
		col.capC["network-egress-control"] = hpFactInfo{Text: ".cursor/sandbox.json has no networkPolicy"}
	}
}

func hpFirstMcpEntry(files []hpJSONFile, container string) (cmds []string, from string, defined bool) {
	for _, f := range files {
		if hpMcpEntryDefined(f.doc, container) {
			return hpMcpEntryCommands(f.doc, container), f.path, true
		}
	}
	return nil, "", false
}

func hpBuildCursor(c *hpCtx, col *hpColumn) {
	hooks, mcps := hpCursorFiles(c, col)
	if seen := hpFilePaths(hooks, mcps); len(seen) > 0 {
		col.baseC = hpFactInfo{OK: true, Text: "Cursor config parses: " + strings.Join(seen, ", ")}
	} else {
		col.baseC = hpFactInfo{Text: "no .cursor/hooks.json or .cursor/mcp.json (project root or ~/.cursor) parses"}
	}
	hpCursorSandboxFacts(c, col)
	hookCmds, hookFrom := hpAllFileCommands(hooks, hpCollectBlockingCommands,
		func(cmds []string) bool { return hpFindRuns(cmds, "hook", "cursor").runnable },
		func(cmds []string) bool { return hpFindRuns(cmds, "hook", "cursor").found })
	col.rHook = hpHookFact(hpFindRuns(hookCmds, "hook", "cursor"),
		fmt.Sprintf("the SSG hook ('ssg hook cursor') in %s runs on this host", hookFrom),
		notWiredCmd(hookFrom),
		"no SSG hook ('ssg hook cursor') in .cursor/hooks.json (project root or ~/.cursor): run `ssg init --client=cursor`")
	mcpCmds, mcpFrom, mcpDefined := hpFirstMcpEntry(mcps, "mcpServers")
	if mcpDefined && len(mcpCmds) == 0 {
		col.rMCP = hpFactInfo{Text: fmt.Sprintf("the ssg-governance MCP entry in %s names no command (not wired)", mcpFrom)}
	} else {
		col.rMCP = hpMcpWiring("Cursor", mcpCmds, mcpFrom, "no ssg-governance MCP entry in .cursor/mcp.json (project root or ~/.cursor)")
	}
	if mdc, p := c.projectFile(col, ".cursor", "rules", "ssg-governance.mdc"); mdc != "" {
		col.extra["native-policy-file"] = "The rules file " + p + " is present."
		col.extra["rules-transpile"] = "The rules file " + p + " is present."
	}
}

func hpCopilotMcpFiles(c *hpCtx, col *hpColumn) []hpJSONFile {
	mb, mp := c.projectFile(col, ".vscode", "mcp.json")
	files := []hpFileBody{{mp, mb}}
	for _, up := range hpVSCodeUserMcpPaths(c.Env) {
		files = append(files, hpFileBody{up, hpReadFile(up)})
	}
	return hpParsedJSONFiles(files...)
}

func hpCopilotHookFiles(home string) []hpJSONFile {
	var files []hpFileBody
	for _, f := range hpGlobFiles(filepath.Join(home, ".copilot", "hooks", "*.json")) {
		files = append(files, hpFileBody{f, hpReadFile(f)})
	}
	return hpParsedJSONFiles(files...)
}

func hpCopilotHookFact(r hpRuns, from string, cliInstalled bool) hpFactInfo {
	if r.runnable && !cliInstalled {
		return hpFactInfo{Text: fmt.Sprintf("the hook file %s is present, but the Copilot CLI is not installed on this host (only the editor extension), so no consumer reads it (not wired)", from)}
	}
	return hpHookFact(r,
		fmt.Sprintf("the SSG hook ('ssg hook copilot') in %s runs, and the Copilot CLI is installed", from),
		notWiredCmd(from),
		"no SSG hook ('ssg hook copilot') in ~/.copilot/hooks: run `ssg init --client=copilot`")
}

func hpBuildCopilot(c *hpCtx, col *hpColumn) {
	mcpFiles := hpCopilotMcpFiles(c, col)
	hookFiles := hpCopilotHookFiles(c.Env.Home)
	seen := hpFilePaths(mcpFiles, hookFiles)
	if ib, ip := c.projectFile(col, ".github", "copilot-instructions.md"); strings.Contains(ib, "SSG") {
		seen = append(seen, ip)
	}
	if len(seen) > 0 {
		col.baseC = hpFactInfo{OK: true, Text: "Copilot config parses: " + strings.Join(seen, ", ")}
	} else {
		col.baseC = hpFactInfo{Text: "no .vscode/mcp.json, VS Code user mcp.json, .github/copilot-instructions.md SSG block or ~/.copilot/hooks file"}
	}
	mcpCmds, mcpFrom := hpFirstFileCommands(mcpFiles, func(d map[string]any) []string { return hpMcpEntryCommands(d, "servers") })
	col.rMCP = hpMcpWiring("Copilot", mcpCmds, mcpFrom, "no ssg-governance MCP entry in .vscode/mcp.json or a VS Code user mcp.json")
	hookCmds, hookFrom := hpAllFileCommands(hookFiles, func(d map[string]any) []string { return hpResolveUserHookCommands(hpCollectCommands(d), c.Env.Home) },
		func(cmds []string) bool { return hpFindRuns(cmds, "hook", "copilot").runnable },
		func(cmds []string) bool { return hpFindRuns(cmds, "hook", "copilot").found })
	col.rHook = hpCopilotHookFact(hpFindRuns(hookCmds, "hook", "copilot"), hookFrom, col.loc.Kind == "cli")
}

type hpOpenCodeCfg struct {
	path, body string
	doc        map[string]any
	valid      bool
}

func hpReadOpenCodeCfg(dir string) hpOpenCodeCfg {
	path := filepath.Join(dir, "opencode.jsonc")
	body := hpReadFile(path)
	if body == "" {
		path = filepath.Join(dir, "opencode.json")
		body = hpReadFile(path)
	}
	doc, valid := hpJSONCObject(body)
	return hpOpenCodeCfg{path: path, body: body, doc: doc, valid: valid}
}

func (cfg hpOpenCodeCfg) hasPermission() bool {
	perm := hpMapAt(cfg.doc, "permission")
	if !cfg.valid || perm == nil {
		return false
	}
	_, current := perm["doom_loop"]
	_, legacy := perm["ssg:authored-keys"]
	return current || legacy
}

func (cfg hpOpenCodeCfg) configFact(dir string) hpFactInfo {
	switch {
	case cfg.valid && cfg.hasPermission():
		return hpFactInfo{OK: true, Text: cfg.path + " parses and carries the SSG permission block"}
	case cfg.valid:
		return hpFactInfo{Text: cfg.path + " parses but has no SSG permission block: run `ssg init --client=opencode`"}
	case cfg.body == "":
		return hpFactInfo{Text: "no global opencode.jsonc or opencode.json in " + dir}
	}
	return hpFactInfo{Text: cfg.path + " does not parse (JSONC)"}
}

func hpOpenCodeHookFact(plugin, ssg, dir string) hpFactInfo {
	switch {
	case plugin != "" && ssg != "":
		return hpFactInfo{OK: true, Text: fmt.Sprintf("the global plugin %s is installed and the ssg binary it calls runs (%s)", plugin, ssg)}
	case plugin != "":
		return hpFactInfo{Text: "the global plugin " + plugin + " is installed, but no runnable ssg binary resolves for it to call"}
	}
	return hpFactInfo{Text: "no global plugin ssg-governance.js in " + dir + ": run `ssg init --client=opencode`"}
}

func hpOpenCodeExtras(c *hpCtx, col *hpColumn, plugin string) {
	agents, ap := c.projectFile(col, "AGENTS.md")
	if c.Root != "" {
		hasAgents := strings.Contains(agents, "<!-- ssg:governance -->")
		col.extra["native-policy-file"] = fmt.Sprintf("AGENTS.md governance block absent in %s.", c.Root)
		if hasAgents {
			col.extra["native-policy-file"] = fmt.Sprintf("AGENTS.md governance block in %s.", c.Root)
			col.extra["session-scoping"] = "AGENTS.md carries the SSG governance fenced block (" + ap + ")."
		}
	}
	if plugin != "" {
		col.extra["pre-tool-hook"] = "The plugin " + plugin + " calls `ssg hook opencode`; per opencode#5894 it does NOT fire inside task-spawned subagents."
		col.extra["post-tool-hook"] = "The plugin's tool.execute.after audits each completed call; same subagent-bypass caveat (opencode#5894)."
	}
}

func hpBuildOpenCode(c *hpCtx, col *hpColumn) {
	dir := hpOpenCodeGlobalConfigDir()
	cfg := hpReadOpenCodeCfg(dir)
	col.baseC = cfg.configFact(dir)
	plugin := hpOpenCodeGlobalPluginPath(dir)
	col.rHook = hpOpenCodeHookFact(plugin, hpSsgBinary(), dir)
	var mcpCmds []string
	if cfg.valid {
		mcpCmds = hpMcpEntryCommands(cfg.doc, "mcp")
	}
	col.rMCP = hpMcpWiring("OpenCode", mcpCmds, cfg.path, "no mcp.ssg-governance entry in the global opencode config")
	hpOpenCodeExtras(c, col, plugin)
}

func hpAntigravityConfigFact(hooksBody, hooksPath, mcpPath string, mcpOK bool) hpFactInfo {
	var seen []string
	if _, ok := hpJSONObject(hooksBody); ok {
		seen = append(seen, hooksPath)
	}
	if mcpOK {
		seen = append(seen, mcpPath)
	}
	if len(seen) == 0 {
		return hpFactInfo{Text: "no .agents/hooks.json at the project root and no ~/.gemini/config/mcp_config.json"}
	}
	return hpFactInfo{OK: true, Text: "config parses: " + strings.Join(seen, ", ")}
}

func hpAntigravityHookFacts(col *hpColumn, pre, post []string, hooksPath string) {
	preRuns := hpFindRuns(pre, "hook", "antigravity")
	if !preRuns.found && len(pre) > 0 {
		preRuns.first = pre[0]
		preRuns.found = true
	}
	col.rHook = hpHookFact(preRuns,
		fmt.Sprintf("the PreToolUse hook ('ssg hook antigravity') in %s runs on this host", hooksPath),
		func(first string) string {
			return fmt.Sprintf("the PreToolUse hook in .agents/hooks.json does not run on this host: %s does not resolve to an executable (not wired)", first)
		},
		"no SSG PreToolUse hook in .agents/hooks.json at the project root: run `ssg init --client=antigravity`")
	postRuns := hpFindRuns(post, "hook", "post-eval")
	both := preRuns.runnable && postRuns.runnable
	col.capR["post-tool-hook"] = hpInfoFile(both,
		"both the PreToolUse and PostToolUse hooks (ssg-governance, matcher \"*\") in "+hooksPath+" run on this host",
		"the SSG PostToolUse hook ('ssg hook post-eval --client=antigravity') is not wired and runnable in .agents/hooks.json: run `ssg init --client=antigravity`")
}

func hpBuildAntigravity(c *hpCtx, col *hpColumn) {
	hb, hp := c.projectFile(col, ".agents", "hooks.json")
	mcpPath := filepath.Join(c.Env.Home, ".gemini", "config", "mcp_config.json")
	mdoc, mok := hpJSONObject(hpReadFile(mcpPath))
	col.baseC = hpAntigravityConfigFact(hb, hp, mcpPath, mok)
	hr := hpResolveFormsInJSON(hb, hpFormEnv{Home: c.Env.Home}, false)
	hpAntigravityHookFacts(col, hpAntigravityHookCommands(hr, "PreToolUse"), hpAntigravityHookCommands(hr, "PostToolUse"), hp)
	var mcpCmds []string
	if mok {
		mcpCmds = hpMcpEntryCommands(mdoc, "mcpServers")
	}
	col.rMCP = hpMcpWiring("Antigravity", mcpCmds, "~/.gemini/config/mcp_config.json", "no ssg-governance entry in ~/.gemini/config/mcp_config.json")
	shared := "SSG uses one client id (antigravity) for both agy and the IDE (handlers_tokenomics.go:569-572)."
	for _, cp := range []string{"agent-attribution", "tool-call-audit", "decision-telemetry", "session-scoping"} {
		col.extra[cp] = shared
	}
}

func hpGrokHomeDir(home string) string {
	if v := hpEnvDir("GROK_HOME"); v != "" {
		return v
	}
	return filepath.Join(home, ".grok")
}

func hpGrokHookFact(hooksPath, hooksBody, home string) hpFactInfo {
	var cmds []string
	if doc, ok := hpJSONObject(hooksBody); ok {
		hooks, _ := doc["hooks"].(map[string]any)
		cmds = hpResolveUserHookCommands(hpCollectCommands(hooks["PreToolUse"]), home)
	}
	return hpHookFact(hpFindRuns(cmds, "hook", "grok"),
		"the PreToolUse hook ('ssg hook grok') in "+hooksPath+" runs on this host",
		func(first string) string {
			return fmt.Sprintf("the PreToolUse hook in %s does not run on this host (%s)", hooksPath, first)
		},
		"no PreToolUse hook ('ssg hook grok') in ~/.grok/hooks/ssg-governance.json: run `ssg init --client=grok`")
}

type hpGrokFiles struct {
	home, userToml, projToml, projPath, hooksPath, hooksBody string
}

func hpReadGrokFiles(c *hpCtx, col *hpColumn) hpGrokFiles {
	home := hpGrokHomeDir(c.Env.Home)
	projToml, pp := c.projectFile(col, ".grok", "config.toml")
	hooksPath := filepath.Join(home, "hooks", "ssg-governance.json")
	return hpGrokFiles{
		home:      home,
		userToml:  hpReadFile(filepath.Join(home, "config.toml")),
		projToml:  projToml,
		projPath:  pp,
		hooksPath: hooksPath,
		hooksBody: hpReadFile(hooksPath),
	}
}

func hpGrokConfigFacts(c *hpCtx, col *hpColumn, g hpGrokFiles) {
	var seen []string
	for _, f := range []hpFileBody{
		{filepath.Join(g.home, "config.toml"), g.userToml},
		{g.projPath, g.projToml},
		{g.hooksPath, g.hooksBody},
	} {
		if f.body != "" {
			seen = append(seen, f.path)
		}
	}
	col.baseC = hpInfoFile(len(seen) > 0, "Grok config exists: "+strings.Join(seen, ", "),
		"no ~/.grok/config.toml, project .grok/config.toml or ~/.grok/hooks/ssg-governance.json")
	baked := hpGrokNativePermissionBaked(g.userToml) || hpGrokNativePermissionBaked(g.projToml)
	bakedInfo := hpInfoFile(baked, "a native [permission] table with deny and ask arrays is baked into the Grok config.toml",
		"no baked [permission] deny+ask arrays in .grok/config.toml: run `ssg init --client=grok`")
	col.capC["native-policy-file"] = bakedInfo
	col.capC["rules-transpile"] = bakedInfo
	sandboxBody, _ := c.projectFile(col, ".grok", "sandbox.toml")
	prof, found := hpReadGrokSandboxProfile(sandboxBody)
	if !found {
		prof, found = hpReadGrokSandboxProfile(hpReadFile(filepath.Join(g.home, "sandbox.toml")))
	}
	col.extra["writable-root-scoping"] = "SSG does not watch, write, or enforce the profile: Grok enforces it."
	col.capC["writable-root-scoping"] = hpInfoFile(found,
		fmt.Sprintf("a Grok custom sandbox profile declares read_write=%d, read_only=%d writable-root paths", len(prof.ReadWrite), len(prof.ReadOnly)),
		"no Grok custom sandbox profile (.grok/sandbox.toml or ~/.grok/sandbox.toml) lists writable roots")
}

func hpBuildGrok(c *hpCtx, col *hpColumn) {
	g := hpReadGrokFiles(c, col)
	hpGrokConfigFacts(c, col, g)
	col.rHook = hpGrokHookFact(g.hooksPath, g.hooksBody, c.Env.Home)
	src := hpFirstMcpSource(
		func() hpMcpSource {
			return hpMcpSource{cmds: hpTomlCommands(hpTomlTables(g.userToml), "[mcp_servers.ssg-governance"), from: "~/.grok/config.toml"}
		},
		func() hpMcpSource {
			return hpMcpSource{cmds: hpTomlCommands(hpTomlTables(g.projToml), "[mcp_servers.ssg-governance"), from: g.projPath}
		})
	col.rMCP = hpMcpWiring("Grok", src.cmds, src.from, "no [mcp_servers.ssg-governance] block in Grok config.toml")
}

func hpBuildGenericMCP(c *hpCtx, col *hpColumn) {
	ssg := hpSsgBinary()
	col.baseC = hpInfoFile(ssg != "", "the ssg binary "+ssg+" is runnable on this host", "no runnable ssg binary")
	var from []string
	for _, hid := range hpHarnessOrder {
		if other := c.Cols[hid]; hid != "generic-mcp" && other != nil && other.rMCP.OK && other.rMCP.Ssg {
			from = append(from, hpHarnessLabel(hid))
		}
	}
	switch {
	case ssg != "" && len(from) > 0:
		col.rHook = hpFactInfo{OK: true, Text: "the ssg binary runs and an installed harness registers ssg-governance with a runnable ssg command: " + strings.Join(from, ", ")}
	case ssg != "":
		col.rHook = hpFactInfo{Text: "the ssg binary runs, but no installed harness config registers ssg-governance with a runnable ssg command"}
	default:
		col.rHook = hpFactInfo{Text: "no runnable ssg binary"}
	}
	col.rMCP = col.rHook
}
