package cli

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/agenthosts"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/spf13/cobra"
)

//go:embed assets/opencode/ssg-governance.plugin.js
var opencodePluginTemplate string

const (
	opencodePlaceholderCmd  = "__SSG_CMD__"
	opencodePlaceholderArgs = "__SSG_ARGS__"
	opencodePlaceholderEnv  = "__SSG_ENV__"
)

func opencodeRenderPlugin(command string, args []string, env map[string]string) (string, error) {
	cmdJSON, err := json.Marshal(command)
	if err != nil {
		return "", err
	}
	if args == nil {
		args = []string{}
	}
	argsJSON, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	if env == nil {
		env = map[string]string{}
	}
	envJSON, err := json.Marshal(env)
	if err != nil {
		return "", err
	}
	out := opencodePluginTemplate
	out = strings.ReplaceAll(out, opencodePlaceholderCmd, string(cmdJSON))
	out = strings.ReplaceAll(out, opencodePlaceholderArgs, string(argsJSON))
	out = strings.ReplaceAll(out, opencodePlaceholderEnv, string(envJSON))
	return out, nil
}

var (
	opencodeGenericPluginCmd  = "ssg"
	opencodeGenericPluginArgs = []string{"hook", "opencode"}
	opencodeGenericPluginEnv  = map[string]string{}
)

func opencodeRenderGenericPlugin() (string, error) {
	return opencodeRenderPlugin(opencodeGenericPluginCmd, opencodeGenericPluginArgs, opencodeGenericPluginEnv)
}

func newPluginsEmitCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "emit <client>",
		Short: "Print the install-independent (CDN/PATH) plugin for a client to stdout",
		Long: "Render the canonical, install-independent plugin for the given client and\n" +
			"print it to stdout. The output resolves `ssg` from PATH (no baked absolute\n" +
			"path or environment), so it is the artifact the dist/download CDN serves.\n\n" +
			"Supported clients: opencode\n\n" +
			"Example:\n  ssg plugins emit opencode > ssg-governance.js",
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			client := strings.ToLower(strings.TrimSpace(args[0]))
			switch client {
			case "opencode":
				out, err := opencodeRenderGenericPlugin()
				if err != nil {
					return fmt.Errorf("plugins emit opencode: %w", err)
				}
				fmt.Print(out)
				return nil
			default:
				return fmt.Errorf("plugins emit: unknown client %q (supported: opencode)", client)
			}
		},
	}
}

const opencodePermissionSchema = "https://opencode.ai/config.json"

const opencodeGlobalPluginFileName = agenthosts.OpenCodePluginFileName

type opencodeAuthoredSidecarData struct {
	PermissionKeys []string `json:"permissionKeys"`
}

const opencodeAgentsMDFenceOpen = "<!-- ssg:governance -->"
const opencodeAgentsMDFenceClose = "<!-- /ssg:governance -->"

const opencodeAgentsMDBlock = `# SSG Governance (managed by ssg — do not edit between these markers)

This project uses [SigmaShake SSG](https://sigmashake.com) to govern every AI agent
tool call before it executes.

**MCP server:** The ` + "`ssg-governance`" + ` MCP server (registered in ` + "`opencode.jsonc`" + `) routes
every tool call through ` + "`ssg_evaluate`" + ` so SSG can ALLOW, ASK, DENY, or FORCE a
substitute command.

**Plugin hook:** ` + "`~/.config/opencode/plugins/ssg-governance.js`" + ` intercepts every
` + "`tool.execute.before`" + ` and ` + "`tool.execute.after`" + ` event, calling ` + "`ssg hook opencode`" + `
and throwing an Error on a DENY/FORCE/ASK decision to abort the tool call.
OpenCode versions differ in which child-agent contexts emit plugin hooks. Child sessions
that emit hooks are audited under their own session id. OpenCode child contexts that do not emit hooks must use the ` + "`ssg-governance`" + ` MCP tools.

**Permission block:** ` + "`opencode.jsonc`" + ` carries a coarse static backstop. The plugin
and ` + "`ssg-governance`" + ` MCP server deliver live full-.rules enforcement; ASK decisions are
blocked fail-closed unless an explicit approval path is available.

Run ` + "`ssg status`" + ` to verify governance is active.
`

const opencodeAgentsMDBlockMcpDisabled = `# SSG Governance (managed by ssg — do not edit between these markers)

This project uses [SigmaShake SSG](https://sigmashake.com) to govern every AI agent
tool call before it executes.

**MCP server:** The ` + "`ssg-governance`" + ` MCP server is currently DISABLED for this
adapter (agent-toggles.json / --mcp-tools). Do NOT call an ` + "`ssg_evaluate`" + ` MCP
tool from a child context that has no plugin hook — it is not registered and
the call will fail.

**Plugin hook:** ` + "`~/.config/opencode/plugins/ssg-governance.js`" + ` intercepts every
` + "`tool.execute.before`" + ` and ` + "`tool.execute.after`" + ` event, calling ` + "`ssg hook opencode`" + `
and throwing an Error on a DENY/FORCE/ASK decision to abort the tool call. This
remains active regardless of the MCP toggle.

To re-enable the MCP server, run ` + "`ssg init --client=opencode`" + ` after enabling
it in the toggle file or dashboard.

Run ` + "`ssg status`" + ` to verify governance is active.
`

var opencodeDefaultPermission = sync.OnceValue(func() map[string]any {
	return map[string]any{
		"*":                  "allow",
		"read":               "allow",
		"glob":               "allow",
		"grep":               "allow",
		"lsp":                "allow",
		"write":              "allow",
		"edit":               map[string]any{"*": "allow"},
		"webfetch":           "allow",
		"websearch":          "allow",
		"external_directory": "ask",
		"doom_loop":          "deny",
		"task":               "ask",
		"bash": map[string]any{
			"*":                     "allow",
			"git *":                 "allow",
			"bun *":                 "allow",
			"npm *":                 "allow",
			"node *":                "allow",
			"curl *":                "ask",
			"wget *":                "ask",
			initTok("r", "m", " *"): "deny",
		},
	}
})

var opencodeDefaultPermissionKeys = []string{
	"*", "read", "glob", "grep", "lsp", "write", "edit",
	"bash", "webfetch", "websearch", "external_directory", "doom_loop", "task",
}

func opencodePluginJS(spec ssgCommandSpec) string {
	out, err := opencodeRenderPlugin(spec.Command, []string{"hook", "opencode"}, spec.Env)
	if err != nil {
		return opencodePluginTemplate
	}
	return out
}

func opencodeGlobalConfigDir() string { return agenthosts.OpenCodeConfigDir() }

func opencodeGlobalConfigPath() string { return agenthosts.OpenCodeConfigPath() }

func opencodeGlobalConfigPathLegacy() string {
	return filepath.Join(opencodeGlobalConfigDir(), "opencode.json")
}

func opencodeGlobalPluginDir() string { return agenthosts.OpenCodePluginDir() }

func opencodeGlobalPluginDirLegacy() string { return agenthosts.OpenCodePluginDirLegacy() }

func opencodeGlobalSidecarPath() string {
	return config.Path("opencode-authored.json")
}

func opencodeStripJSONC(src string) (string, bool) {
	out, _, ok := opencodeStripJSONCScan(src)
	return out, ok
}

func opencodeStripJSONCScan(src string) (string, bool, bool) {
	s := &opencodeJSONCScanner{}
	s.out.Grow(len(src))
	for i := 0; i < len(src); i++ {
		s.step(src[i])
	}

	if s.state == opencodeJSONCBlockComment || s.state == opencodeJSONCBlockStar {
		return "", false, false
	}
	if s.state == opencodeJSONCSlash {
		s.flushPendingComma()
		s.out.WriteByte('/')
	}
	s.flushPendingComma()
	return s.out.String(), s.changed, true
}

type opencodeJSONCState int

const (
	opencodeJSONCNormal opencodeJSONCState = iota
	opencodeJSONCString
	opencodeJSONCEscape
	opencodeJSONCSlash
	opencodeJSONCLineComment
	opencodeJSONCBlockComment
	opencodeJSONCBlockStar
)

type opencodeJSONCScanner struct {
	out          strings.Builder
	pendingComma bool
	changed      bool
	pendingWS    []byte
	state        opencodeJSONCState
}

func (s *opencodeJSONCScanner) flushPendingComma() {
	if s.pendingComma {
		s.out.WriteByte(',')
		s.out.Write(s.pendingWS)
		s.pendingWS = s.pendingWS[:0]
		s.pendingComma = false
	}
}

func (s *opencodeJSONCScanner) writeWS(c byte) {
	if s.pendingComma {
		s.pendingWS = append(s.pendingWS, c)
		return
	}
	s.out.WriteByte(c)
}

func (s *opencodeJSONCScanner) step(c byte) {
	switch s.state {
	case opencodeJSONCNormal:
		s.stepNormal(c)
	case opencodeJSONCString:
		s.stepString(c)
	case opencodeJSONCEscape:
		s.out.WriteByte(c)
		s.state = opencodeJSONCString
	case opencodeJSONCSlash:
		s.stepSlash(c)
	case opencodeJSONCLineComment:
		if c == '\n' {
			s.writeWS('\n')
			s.state = opencodeJSONCNormal
		}
	case opencodeJSONCBlockComment:
		if c == '*' {
			s.state = opencodeJSONCBlockStar
		}
	case opencodeJSONCBlockStar:
		s.stepBlockStar(c)
	}
}

func (s *opencodeJSONCScanner) stepString(c byte) {
	s.out.WriteByte(c)
	switch c {
	case '\\':
		s.state = opencodeJSONCEscape
	case '"':
		s.state = opencodeJSONCNormal
	}
}

func (s *opencodeJSONCScanner) stepBlockStar(c byte) {
	if c == '/' {
		s.state = opencodeJSONCNormal
	} else if c == '*' {
	} else {
		s.state = opencodeJSONCBlockComment
	}
}

func (s *opencodeJSONCScanner) stepNormal(c byte) {
	switch c {
	case '"':
		s.flushPendingComma()
		s.state = opencodeJSONCString
		s.out.WriteByte(c)
	case '/':
		s.state = opencodeJSONCSlash
	case ',':
		s.flushPendingComma()
		s.pendingComma = true
	case ']', '}':
		if s.pendingComma {
			s.changed = true
			s.pendingComma = false
			s.out.Write(s.pendingWS)
			s.pendingWS = s.pendingWS[:0]
		}
		s.out.WriteByte(c)
	case ' ', '\t', '\n', '\r':
		s.writeWS(c)
	default:
		s.flushPendingComma()
		s.out.WriteByte(c)
	}
}

func (s *opencodeJSONCScanner) stepSlash(c byte) {
	switch c {
	case '/':
		s.changed = true
		s.state = opencodeJSONCLineComment
	case '*':
		s.changed = true
		s.state = opencodeJSONCBlockComment
	default:
		s.flushPendingComma()
		s.out.WriteByte('/')
		s.out.WriteByte(c)
		s.state = opencodeJSONCNormal
	}
}

func opencodeReadGlobalConfig() map[string]any {
	jsoncPath := opencodeGlobalConfigPath()
	legacyPath := opencodeGlobalConfigPathLegacy()

	if parsed, ok := opencodeParseJSONCFile(jsoncPath); ok {
		return parsed
	}

	data, err := os.ReadFile(legacyPath)
	if err != nil {
		return map[string]any{}
	}
	var parsed map[string]any
	if json.Unmarshal(data, &parsed) != nil || parsed == nil {
		return map[string]any{}
	}

	opencodeMigrateLegacyGlobal(jsoncPath, legacyPath, data)

	return parsed
}

func opencodeParseJSONCFile(path string) (map[string]any, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	stripped, ok := opencodeStripJSONC(string(data))
	if !ok {
		return nil, false
	}
	var parsed map[string]any
	if json.Unmarshal([]byte(stripped), &parsed) == nil && parsed != nil {
		return parsed, true
	}
	return nil, false
}

func opencodeMigrateLegacyGlobal(jsoncPath, legacyPath string, data []byte) {
	if _, statErr := os.Stat(jsoncPath); !os.IsNotExist(statErr) {
		return
	}
	if err := os.MkdirAll(filepath.Dir(jsoncPath), 0o755); err != nil {
		return
	}
	if wErr := atomicWriteMode(jsoncPath, string(data), opencodeConfigWriteMode(legacyPath)); wErr != nil {
		return
	}
	_ = os.Remove(legacyPath)
	fmt.Fprintf(os.Stderr, "[ssg] Migrated global opencode config: opencode.json → opencode.jsonc\n")
}

type opencodeMalformedConfigError struct {
	Path string
	Err  error
}

func (e *opencodeMalformedConfigError) Error() string {
	return fmt.Sprintf("opencode global config %s exists but is not valid JSON/JSONC: %v", e.Path, e.Err)
}

func (e *opencodeMalformedConfigError) Unwrap() error { return e.Err }

func opencodeReadGlobalConfigStrict() (map[string]any, error) {
	jsoncPath := opencodeGlobalConfigPath()
	if data, err := os.ReadFile(jsoncPath); err == nil {
		stripped, stripOK := opencodeStripJSONC(string(data))
		if !stripOK {
			return nil, &opencodeMalformedConfigError{
				Path: jsoncPath,
				Err:  errors.New("unterminated /* block comment */"),
			}
		}
		var parsed map[string]any
		uErr := json.Unmarshal([]byte(stripped), &parsed)
		if uErr == nil && parsed != nil {
			return parsed, nil
		}
		if uErr == nil {
			uErr = errors.New("config parsed as JSON null, not an object")
		}
		return nil, &opencodeMalformedConfigError{Path: jsoncPath, Err: uErr}
	}
	return opencodeReadGlobalConfig(), nil
}

const opencodeMalformedConfigBackupSuffix = ".ssg-malformed-backup"

func opencodeBackupMalformedConfig(path string) string {
	info, statErr := os.Stat(path)
	if statErr != nil {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	mode := info.Mode().Perm()
	if runtime.GOOS == "windows" || mode == 0 {
		mode = 0o600
	}
	backupPath := path + opencodeMalformedConfigBackupSuffix
	if wErr := atomicWriteMode(backupPath, string(raw), mode); wErr != nil {
		return ""
	}
	return backupPath
}

func opencodeWriteGlobalConfig(doc map[string]any) error {
	cfgPath := opencodeGlobalConfigPath()
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	opencodeBackupJSONCComments(cfgPath)
	return atomicWriteMode(cfgPath, string(b)+"\n", opencodeConfigWriteMode(cfgPath))
}

func opencodeConfigWriteMode(path string) os.FileMode {
	if runtime.GOOS == "windows" {
		return 0o600
	}
	if info, err := os.Stat(path); err == nil {
		if mode := info.Mode().Perm(); mode != 0 {
			return mode
		}
	}
	return 0o600
}

const opencodeJSONCBackupSuffix = ".ssg-jsonc-backup"

func opencodeBackupJSONCComments(path string) {
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if json.Valid(raw) {
		return
	}
	_, hasSyntax, ok := opencodeStripJSONCScan(string(raw))
	if !ok || !hasSyntax {
		return
	}
	mode := info.Mode().Perm()
	if runtime.GOOS == "windows" || mode == 0 {
		mode = 0o600
	}
	backupPath := path + opencodeJSONCBackupSuffix
	if wErr := atomicWriteMode(backupPath, string(raw), mode); wErr != nil {
		return
	}
	fmt.Fprintf(os.Stderr, "ssg: opencode.jsonc had JSONC syntax (comments or trailing commas). Backup saved to %s\n", backupPath)
}

func initInstallOpenCode(projectDir string) error {
	return initInstallOpenCodeWithToggles(projectDir, true, initDefaultMcpToolGroups)
}

func initInstallOpenCodeWithToggles(projectDir string, mcpEnabled bool, mcpToolGroups []string) error {
	if err := opencodeUpsertConfigJSONWithToggles(projectDir, mcpEnabled, mcpToolGroups); err != nil {
		return fmt.Errorf("opencode: update global opencode config: %w", err)
	}

	if err := opencodeWritePlugin(projectDir); err != nil {
		return fmt.Errorf("opencode: write global plugin: %w", err)
	}

	if err := opencodeUpsertAgentsMDWithToggles(projectDir, mcpEnabled); err != nil {
		return fmt.Errorf("opencode: update AGENTS.md: %w", err)
	}

	legacyRules := filepath.Join(projectDir, ".opencode", "rules.md")
	if _, err := os.Stat(legacyRules); err == nil {
		if rmErr := os.Remove(legacyRules); rmErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] Removed legacy .opencode/rules.md (not auto-loaded by opencode)\n")
		}
	}

	fmt.Fprintln(os.Stderr, "[ssg] opencode adapter installed.")
	if mcpEnabled {
		fmt.Fprintln(os.Stderr, "[ssg] Restart opencode to load the ssg-governance MCP server + plugin.")
	} else {
		fmt.Fprintln(os.Stderr, "[ssg] MCP disabled by toggle — restart opencode to load the plugin only")
		fmt.Fprintln(os.Stderr, "[ssg] (the ssg-governance MCP server was NOT registered).")
	}
	return nil
}

func opencodeUpsertConfigJSON(projectDir string) error {
	return opencodeUpsertConfigJSONWithToggles(projectDir, true, initDefaultMcpToolGroups)
}

func opencodeUpsertConfigJSONWithToggles(_ string, mcpEnabled bool, mcpToolGroups []string) error {
	existing, readErr := opencodeReadGlobalConfigStrict()
	if readErr != nil {
		return opencodeMalformedUpsertError(readErr)
	}

	existing["$schema"] = opencodePermissionSchema

	if err := opencodeApplyMcpToggle(existing, mcpEnabled, mcpToolGroups); err != nil {
		return err
	}

	var priorAuthored []string
	if sc := opencodeReadSidecar(); sc != nil {
		priorAuthored = sc.PermissionKeys
	}
	existing["permission"] = opencodesMergePermission(existing["permission"], priorAuthored)

	if wErr := opencodeWriteGlobalConfig(existing); wErr != nil {
		return wErr
	}

	if sErr := opencodeWriteSidecar(opencodeDefaultPermissionKeys); sErr != nil {
		fmt.Fprintf(os.Stderr, "[ssg] warning: could not write authored-keys sidecar: %v\n", sErr)
	}

	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", opencodeGlobalConfigPath())
	return nil
}

func opencodeMalformedUpsertError(readErr error) error {
	cfgPath := opencodeGlobalConfigPath()
	backupPath := opencodeBackupMalformedConfig(cfgPath)
	backupNote := "no backup could be written (check file permissions)"
	if backupPath != "" {
		backupNote = "a copy was backed up to " + backupPath
	}
	return fmt.Errorf(
		"opencode: %s exists but is not valid JSON/JSONC, so SSG refuses to overwrite it (%s). "+
			"Fix the syntax error, or remove or rename the file so SSG can create a fresh one. "+
			"Then run `ssg init --client=opencode` again. Parse error: %w",
		cfgPath, backupNote, readErr,
	)
}

func opencodeApplyMcpToggle(existing map[string]any, mcpEnabled bool, mcpToolGroups []string) error {
	mcpAny, _ := existing["mcp"].(map[string]any)
	if mcpEnabled {
		if mcpAny == nil {
			mcpAny = map[string]any{}
		}
		spec, specErr := resolveSsgCommandSpecGo("opencode")
		if specErr != nil {
			return specErr
		}
		spec = initApplyMcpToolGroups(spec, mcpToolGroups)
		mcpAny["ssg-governance"] = map[string]any{
			"type":        "local",
			"command":     buildOpenCodeMCPCommand(spec),
			"environment": map[string]any{},
			"enabled":     true,
		}
		existing["mcp"] = mcpAny
		return nil
	}
	if mcpAny == nil {
		return nil
	}
	if _, has := mcpAny["ssg-governance"]; has {
		delete(mcpAny, "ssg-governance")
		fmt.Fprintln(os.Stderr, "[ssg] MCP disabled by toggle — removed mcp.ssg-governance from opencode.jsonc")
	}
	if len(mcpAny) == 0 {
		delete(existing, "mcp")
	} else {
		existing["mcp"] = mcpAny
	}
	return nil
}

func buildOpenCodeMCPCommand(spec ssgCommandSpec) []string {
	cmd := make([]string, 0, 1+len(spec.Args))
	cmd = append(cmd, spec.Command)
	cmd = append(cmd, spec.Args...)
	return cmd
}

func opencodeReadSidecar() *opencodeAuthoredSidecarData {
	p := opencodeGlobalSidecarPath()
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var d opencodeAuthoredSidecarData
	if json.Unmarshal(b, &d) != nil {
		return nil
	}
	return &d
}

func opencodeWriteSidecar(keys []string) error {
	p := opencodeGlobalSidecarPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	d := opencodeAuthoredSidecarData{PermissionKeys: keys}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(p, string(b)+"\n")
}

func opencodesMergePermission(existing any, priorAuthored []string) map[string]any {
	var base map[string]any

	switch v := existing.(type) {
	case map[string]any:
		base = make(map[string]any, len(v))
		for k, val := range v {
			base[k] = val
		}
	case string:
		base = map[string]any{"*": v}
	default:
		base = map[string]any{}
	}

	delete(base, "ssg:authored-keys")

	authored := map[string]bool{}
	for _, k := range priorAuthored {
		authored[k] = true
	}

	for k, val := range opencodeDefaultPermission() {
		if _, present := base[k]; !present || authored[k] {
			base[k] = val
		}
	}

	return base
}

func opencodeWritePlugin(_ string) error {
	spec, specErr := resolveSsgCommandSpecGo("opencode")
	if specErr != nil {
		return specErr
	}
	pluginPath := filepath.Join(opencodeGlobalPluginDir(), opencodeGlobalPluginFileName)
	if err := os.MkdirAll(filepath.Dir(pluginPath), 0o755); err != nil {
		return err
	}
	if wErr := atomicWrite(pluginPath, opencodePluginJS(spec)); wErr != nil {
		return wErr
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", pluginPath)
	legacyPath := filepath.Join(opencodeGlobalPluginDirLegacy(), opencodeGlobalPluginFileName)
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err == nil {
		if wErr := atomicWrite(legacyPath, opencodePluginJS(spec)); wErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] ✓ %s (legacy)\n", legacyPath)
		}
	}
	return nil
}

func opencodeUpsertAgentsMD(projectDir string) error {
	return opencodeUpsertAgentsMDWithToggles(projectDir, true)
}

func opencodeUpsertAgentsMDWithToggles(projectDir string, mcpEnabled bool) error {
	agentsPath := filepath.Join(projectDir, "AGENTS.md")
	existing := ""
	if data, err := os.ReadFile(agentsPath); err == nil {
		existing = string(data)
	}

	existing = opencodeStripFence(existing)

	if len(existing) > 0 && !strings.HasSuffix(existing, "\n") {
		existing += "\n"
	}
	blockBody := opencodeAgentsMDBlock
	if !mcpEnabled {
		blockBody = opencodeAgentsMDBlockMcpDisabled
	}
	block := opencodeAgentsMDFenceOpen + "\n" + blockBody + "\n" + opencodeAgentsMDFenceClose + "\n"
	content := existing + "\n" + block

	if wErr := atomicWrite(agentsPath, content); wErr != nil {
		return wErr
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", agentsPath)
	return nil
}

func opencodeStripFence(content string) string {
	openIdx := strings.Index(content, opencodeAgentsMDFenceOpen)
	if openIdx < 0 {
		return content
	}
	closeIdx := strings.Index(content[openIdx:], opencodeAgentsMDFenceClose)
	if closeIdx < 0 {
		return strings.TrimRight(content[:openIdx], "\n")
	}
	closeEnd := openIdx + closeIdx + len(opencodeAgentsMDFenceClose)
	if closeEnd < len(content) && content[closeEnd] == '\n' {
		closeEnd++
	}
	before := strings.TrimRight(content[:openIdx], "\n")
	after := strings.TrimRight(content[closeEnd:], "\n")
	if after != "" {
		return before + "\n" + after
	}
	return before
}

func initAdapterTouchedPathsOpenCode(cwd string) []initPlanTouchedPath {
	return initAdapterTouchedPaths("opencode", cwd)
}

func uninstallOpenCode(projectDir string) error {
	opencodeRemoveFromConfigJSON()

	for _, globalPluginPath := range []string{
		filepath.Join(opencodeGlobalPluginDir(), opencodeGlobalPluginFileName),
		filepath.Join(opencodeGlobalPluginDirLegacy(), opencodeGlobalPluginFileName),
	} {
		if rmErr := os.Remove(globalPluginPath); rmErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] Removed %s\n", globalPluginPath)
		}
	}

	sidecarPath := opencodeGlobalSidecarPath()
	if rmErr := os.Remove(sidecarPath); rmErr == nil {
		fmt.Fprintf(os.Stderr, "[ssg] Removed %s\n", sidecarPath)
	}

	agentsPath := filepath.Join(projectDir, "AGENTS.md")
	if data, err := os.ReadFile(agentsPath); err == nil {
		stripped := opencodeStripFence(string(data))
		if stripped != string(data) {
			_ = atomicWrite(agentsPath, stripped)
			fmt.Fprintf(os.Stderr, "[ssg] Removed SSG block from %s\n", agentsPath)
		}
	}

	legacyRules := filepath.Join(projectDir, ".opencode", "rules.md")
	if rmErr := os.Remove(legacyRules); rmErr == nil {
		fmt.Fprintf(os.Stderr, "[ssg] Removed legacy %s\n", legacyRules)
	}

	fmt.Fprintln(os.Stderr, "[ssg] opencode adapter uninstalled.")
	return nil
}

func opencodeRemoveFromConfigJSON() {
	configPath, doc, ok := opencodeLoadConfigForRemoval(opencodeGlobalConfigPath(), opencodeGlobalConfigPathLegacy())
	if !ok {
		return
	}

	changed := opencodeRemoveMcpEntry(doc)

	authoredKeys := opencodeDefaultPermissionKeys
	if sc := opencodeReadSidecar(); sc != nil && len(sc.PermissionKeys) > 0 {
		authoredKeys = sc.PermissionKeys
	}

	if opencodeRemovePermissionKeys(doc, authoredKeys) {
		changed = true
	}

	if _, has := doc["$schema"]; has {
		delete(doc, "$schema")
		changed = true
	}

	if !changed {
		return
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return
	}
	_ = atomicWriteMode(configPath, string(b)+"\n", opencodeConfigWriteMode(configPath))
	fmt.Fprintf(os.Stderr, "[ssg] Cleaned SSG keys from %s\n", configPath)

	if rmErr := os.Remove(opencodeGlobalSidecarPath()); rmErr == nil {
		fmt.Fprintf(os.Stderr, "[ssg] Removed %s\n", opencodeGlobalSidecarPath())
	}
}

func opencodeLoadConfigForRemoval(jsoncPath, legacyPath string) (string, map[string]any, bool) {
	configPath := jsoncPath
	rawData, err := os.ReadFile(jsoncPath)
	if err != nil {
		rawData, err = os.ReadFile(legacyPath)
		if err != nil {
			return "", nil, false
		}
		configPath = legacyPath
	}

	doc, ok := opencodeParseConfigDoc(rawData, configPath == jsoncPath)
	if !ok {
		return "", nil, false
	}
	return configPath, doc, true
}

func opencodeParseConfigDoc(rawData []byte, isJSONC bool) (map[string]any, bool) {
	var doc map[string]any
	if isJSONC {
		stripped, ok := opencodeStripJSONC(string(rawData))
		if !ok {
			return nil, false
		}
		if json.Unmarshal([]byte(stripped), &doc) != nil || doc == nil {
			return nil, false
		}
		return doc, true
	}
	if json.Unmarshal(rawData, &doc) != nil || doc == nil {
		return nil, false
	}
	return doc, true
}

func opencodeRemoveMcpEntry(doc map[string]any) bool {
	mcp, ok := doc["mcp"].(map[string]any)
	if !ok {
		return false
	}
	if _, has := mcp["ssg-governance"]; !has {
		return false
	}
	delete(mcp, "ssg-governance")
	if len(mcp) == 0 {
		delete(doc, "mcp")
	} else {
		doc["mcp"] = mcp
	}
	return true
}

func opencodeRemovePermissionKeys(doc map[string]any, authoredKeys []string) bool {
	perm, ok := doc["permission"].(map[string]any)
	if !ok {
		return false
	}
	changed := false
	for _, k := range authoredKeys {
		if _, has := perm[k]; has {
			delete(perm, k)
			changed = true
		}
	}
	if _, has := perm["ssg:authored-keys"]; has {
		delete(perm, "ssg:authored-keys")
		changed = true
	}
	if len(perm) == 0 {
		delete(doc, "permission")
	} else {
		doc["permission"] = perm
	}
	return changed
}

func opencodeDetect() bool {
	if _, err := exec.LookPath("opencode"); err == nil {
		return true
	}
	home := config.Home()
	for _, p := range []string{
		opencodeGlobalConfigDir(),
		filepath.Join(home, ".local", "share", "opencode"),
	} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

func opencodeConfigRead(_ string) map[string]any {
	doc := opencodeReadGlobalConfig()
	if len(doc) == 0 {
		return nil
	}
	return doc
}

func opencodeConfigHasPermission(doc map[string]any) bool {
	perm, ok := doc["permission"].(map[string]any)
	if !ok || perm == nil {
		return false
	}
	if _, has := perm["doom_loop"]; has {
		return true
	}
	if _, has := perm["ssg:authored-keys"]; has {
		return true
	}
	return false
}

func opencodeConfigHasMCP(doc map[string]any) bool {
	mcp, ok := doc["mcp"].(map[string]any)
	if !ok {
		return false
	}
	_, has := mcp["ssg-governance"]
	return has
}
