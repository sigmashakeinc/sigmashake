package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	grokPermissionBeginMarker = "# BEGIN SSG GROK PERMISSION (managed by ssg; do not edit)"
	grokPermissionEndMarker   = "# END SSG GROK PERMISSION (managed by ssg; do not edit)"
)

var grokPermissionAsk = []string{
	"Bash(curl *)",
	"Bash(wget *)",
	"WebFetch",
	"WebSearch",
}

func initInstallGrok(projectDir string) error {
	return initInstallGrokWithToggles(projectDir, true, initDefaultMcpToolGroups)
}

func initInstallGrokWithToggles(projectDir string, mcpEnabled bool, mcpToolGroups []string) error {
	if err := grokWriteHooksJSON(filepath.Join(projectDir, ".grok"), true); err != nil {
		return err
	}
	if err := grokWriteHooksJSON(filepath.Join(config.Home(), ".grok"), false); err != nil {
		return err
	}
	projectToml := filepath.Join(projectDir, ".grok", "config.toml")
	userToml := filepath.Join(config.Home(), ".grok", "config.toml")
	if err := grokWriteMCPToml(projectToml, mcpEnabled, mcpToolGroups, true); err != nil {
		return err
	}
	if err := grokWriteMCPToml(userToml, mcpEnabled, mcpToolGroups, false); err != nil {
		return err
	}
	if err := grokMergePermissionToml(projectToml); err != nil {
		return err
	}
	if err := grokMergePermissionToml(userToml); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "[ssg] Grok adapter installed.")
	fmt.Fprintln(os.Stderr, "[ssg] Restart Grok to load the ssg-governance MCP server + PreToolUse/PostToolUse hooks.")
	fmt.Fprintln(os.Stderr, "[ssg] Project hooks require /hooks-trust (or --trust) before they run.")
	return nil
}

func grokSSGHook(event string, portable bool) string {
	if portable {
		return "ssg hook " + event
	}
	if bin := config.SSGBinary(); bin != "" && bin != "ssg" {
		return initQuoteShellPath(bin) + " hook " + event
	}
	return "ssg hook " + event
}

func grokHookCommand(portable bool) string {
	return grokSSGHook("grok", portable)
}

func grokPostEvalCommand(portable bool) string {
	return grokSSGHook("post-eval", portable)
}

func grokHooksJSONEntry(command string) string {
	return "      {\n        \"matcher\": \"\",\n        \"hooks\": [\n          {\"type\": \"command\", \"command\": " +
		strconv.Quote(command) +
		", \"timeout\": 30}\n        ]\n      }"
}

func grokWriteHooksJSON(grokDir string, portable bool) error {
	hooksDir := filepath.Join(grokDir, "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		return fmt.Errorf("grok: %w", err)
	}
	hooksPath := filepath.Join(hooksDir, "ssg-governance.json")
	body := "{\n  \"hooks\": {\n    \"PreToolUse\": [\n" +
		grokHooksJSONEntry(grokHookCommand(portable)) +
		"\n    ],\n    \"PostToolUse\": [\n" +
		grokHooksJSONEntry(grokPostEvalCommand(portable)) +
		"\n    ]\n  }\n}\n"
	if err := atomicWrite(hooksPath, body); err != nil {
		return fmt.Errorf("grok: %w", err)
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", hooksPath)
	return nil
}

func grokRenderMcpServerBlock(spec ssgCommandSpec) string {
	args := make([]string, 0, len(spec.Args))
	for _, a := range spec.Args {
		args = append(args, `"`+codexEscapeToml(a)+`"`)
	}
	lines := []string{
		"[mcp_servers.ssg-governance]",
		`command = "` + codexEscapeToml(spec.Command) + `"`,
		"args = [" + strings.Join(args, ", ") + "]",
	}
	if len(spec.Env) > 0 {
		keys := make([]string, 0, len(spec.Env))
		for k := range spec.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		lines = append(lines, "", "[mcp_servers.ssg-governance.env]")
		for _, k := range keys {
			lines = append(lines, k+` = "`+codexEscapeToml(spec.Env[k])+`"`)
		}
	}
	return strings.Join(lines, "\n")
}

func grokWriteMCPToml(configPath string, mcpEnabled bool, mcpToolGroups []string, portable bool) error {
	if !mcpEnabled {
		fmt.Fprintf(os.Stderr, "[ssg] MCP disabled by toggle — skipped %s registration.\n", configPath)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return fmt.Errorf("grok: %w", err)
	}
	existing := ""
	if data, err := os.ReadFile(configPath); err == nil {
		existing = string(data)
	}
	kept := strings.TrimRight(codexStripMcpServerBlock(existing, "ssg-governance"), "\n")
	var spec ssgCommandSpec
	if portable {
		spec = portableSsgProjectMcpSpecGo("grok")
	} else {
		resolved, specErr := resolveSsgCommandSpecGo("grok")
		if specErr != nil {
			return fmt.Errorf("grok: %w", specErr)
		}
		spec = resolved
	}
	spec = initApplyMcpToolGroups(spec, mcpToolGroups)
	next := grokRenderMcpServerBlock(spec) + "\n"
	if kept != "" {
		next = kept + "\n\n" + next
	}
	if err := atomicWrite(configPath, next); err != nil {
		return fmt.Errorf("grok: %w", err)
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", configPath)
	return nil
}

func initUninstallGrok(projectDir string) error {
	for _, path := range []string{
		filepath.Join(projectDir, ".grok", "hooks", "ssg-governance.json"),
		filepath.Join(config.Home(), ".grok", "hooks", "ssg-governance.json"),
	} {
		if _, err := os.Stat(path); err == nil {
			if rmErr := os.Remove(path); rmErr == nil {
				fmt.Fprintf(os.Stderr, "[ssg] Removed %s\n", path)
			}
		}
	}
	for _, configPath := range []string{
		filepath.Join(projectDir, ".grok", "config.toml"),
		filepath.Join(config.Home(), ".grok", "config.toml"),
	} {
		data, err := os.ReadFile(configPath)
		if err != nil {
			continue
		}
		next := strings.TrimRight(codexStripMcpServerBlock(string(data), "ssg-governance"), "\n")
		next = strings.TrimRight(grokStripSSGPermissionSpans(next), "\n")
		if next == strings.TrimRight(string(data), "\n") {
			continue
		}
		if next != "" {
			next += "\n"
		}
		if wErr := atomicWrite(configPath, next); wErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] Removed ssg-governance from %s\n", configPath)
		}
	}
	return nil
}

func grokTomlQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

func grokRenderSSGPermissionTable() string {
	var b strings.Builder
	b.WriteString(grokPermissionBeginMarker)
	b.WriteByte('\n')
	b.WriteString("[permission]\n")
	b.WriteString("deny = [\n")
	for _, e := range initClaudeCodePermissions.Deny {
		b.WriteString("  " + grokTomlQuote(e) + ",\n")
	}
	b.WriteString("]\n")
	b.WriteString("ask = [\n")
	for _, e := range grokPermissionAsk {
		b.WriteString("  " + grokTomlQuote(e) + ",\n")
	}
	b.WriteString("]\n")
	b.WriteString(grokPermissionEndMarker)
	b.WriteByte('\n')
	return b.String()
}

func grokRenderMarkedArrayEntries(entries []string) string {
	var b strings.Builder
	b.WriteString("  " + grokPermissionBeginMarker + "\n")
	for _, e := range entries {
		b.WriteString("  " + grokTomlQuote(e) + ",\n")
	}
	b.WriteString("  " + grokPermissionEndMarker + "\n")
	return b.String()
}

func grokStripSSGPermissionSpans(src string) string {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	for {
		i := strings.Index(src, grokPermissionBeginMarker)
		if i < 0 {
			break
		}
		j := strings.Index(src[i:], grokPermissionEndMarker)
		if j < 0 {
			src = src[:i]
			break
		}
		end := i + j + len(grokPermissionEndMarker)
		if end < len(src) && src[end] == '\n' {
			end++
		}
		src = src[:i] + src[end:]
	}
	for strings.Contains(src, "\n\n\n") {
		src = strings.ReplaceAll(src, "\n\n\n", "\n\n")
	}
	return src
}

func grokMergePermissionToml(configPath string) error {
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return fmt.Errorf("grok: %w", err)
	}
	existing := ""
	if data, err := os.ReadFile(configPath); err == nil {
		existing = string(data)
	}
	next := grokMergePermissionContent(existing)
	if err := atomicWrite(configPath, next); err != nil {
		return fmt.Errorf("grok: %w", err)
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s [permission]\n", configPath)
	return nil
}

func grokMergePermissionContent(src string) string {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	src = grokStripSSGPermissionSpans(src)
	src = strings.TrimRight(src, "\n")
	start, end, found := grokFindTable(src, "permission")
	if !found {
		if src != "" {
			src += "\n\n"
		}
		return src + grokRenderSSGPermissionTable()
	}
	table := src[start:end]
	table = grokEnsureCompactList(table, "deny", initClaudeCodePermissions.Deny)
	table = grokEnsureCompactList(table, "ask", grokPermissionAsk)
	return src[:start] + table + src[end:]
}

func grokFindTable(src, name string) (start, end int, ok bool) {
	header := "[" + name + "]"
	i := 0
	for i < len(src) {
		line, next := grokNextLine(src, i)
		trim := strings.TrimSpace(line)
		if trim == header {
			j := next
			for j < len(src) {
				l2, n2 := grokNextLine(src, j)
				t2 := strings.TrimSpace(l2)
				if strings.HasPrefix(t2, "[") && strings.HasSuffix(t2, "]") && t2 != header {
					return i, j, true
				}
				j = n2
			}
			return i, len(src), true
		}
		i = next
	}
	return 0, 0, false
}

func grokNextLine(src string, i int) (line string, next int) {
	j := i
	for j < len(src) && src[j] != '\n' {
		j++
	}
	if j < len(src) {
		return src[i:j], j + 1
	}
	return src[i:], len(src)
}

func grokEnsureCompactList(table, key string, ssg []string) string {
	open, close, values, found := grokFindCompactArray(table, key)
	if !found {
		return grokAppendCompactArray(table, key, ssg)
	}
	missing := grokMissingEntries(values, ssg)
	if len(missing) == 0 {
		return table
	}
	inner := table[open+1 : close]
	inner = strings.TrimRight(inner, " \t\n")
	if inner != "" && !strings.HasSuffix(strings.TrimSpace(inner), ",") {
		inner += ","
	}
	if inner != "" && !strings.HasSuffix(inner, "\n") {
		inner += "\n"
	}
	inner += grokRenderMarkedArrayEntries(missing)
	return table[:open+1] + "\n" + inner + table[close:]
}

func grokAppendCompactArray(table, key string, ssg []string) string {
	insert := grokRenderCompactArray(key, nil, ssg)
	trimRight := strings.TrimRight(table, "\n")
	nl := table[len(trimRight):]
	if !strings.HasSuffix(trimRight, "\n") {
		trimRight += "\n"
	}
	return trimRight + insert + nl
}

func grokMissingEntries(values, ssg []string) []string {
	have := map[string]bool{}
	for _, v := range values {
		have[v] = true
	}
	missing := make([]string, 0, len(ssg))
	for _, e := range ssg {
		if !have[e] {
			missing = append(missing, e)
			have[e] = true
		}
	}
	return missing
}

func grokRenderCompactArray(key string, user, ssg []string) string {
	var b strings.Builder
	b.WriteString(key + " = [\n")
	for _, e := range user {
		b.WriteString("  " + grokTomlQuote(e) + ",\n")
	}
	b.WriteString(grokRenderMarkedArrayEntries(ssg))
	b.WriteString("]\n")
	return b.String()
}

func grokFindCompactArray(table, key string) (open, close int, values []string, ok bool) {
	i := 0
	for i < len(table) {
		line, next := grokNextLine(table, i)
		trim := strings.TrimSpace(line)
		if j, isOpen := grokCompactArrayOpen(table, i, line, trim, key); isOpen {
			closeIdx, vals, err := grokScanStringArray(table, j)
			if err != nil {
				return 0, 0, nil, false
			}
			return j, closeIdx, vals, true
		}
		i = next
	}
	return 0, 0, nil, false
}

func grokCompactArrayOpen(table string, i int, line, trim, key string) (int, bool) {
	if strings.HasPrefix(trim, "#") {
		return 0, false
	}
	if grokKeyAssignIndex(trim, key) < 0 {
		return 0, false
	}
	eqInLine := strings.Index(line, "=")
	if eqInLine < 0 {
		return 0, false
	}
	eqAbs := i + eqInLine
	j := eqAbs + 1
	for j < len(table) && (table[j] == ' ' || table[j] == '\t') {
		j++
	}
	if j >= len(table) || table[j] != '[' {
		return 0, false
	}
	return j, true
}

func grokKeyAssignIndex(trim, key string) int {
	if !strings.HasPrefix(trim, key) {
		return -1
	}
	rest := trim[len(key):]
	k := 0
	for k < len(rest) && (rest[k] == ' ' || rest[k] == '\t') {
		k++
	}
	if k >= len(rest) || rest[k] != '=' {
		return -1
	}
	return 0
}

func grokScanStringArray(src string, open int) (close int, values []string, err error) {
	i := open + 1
	for i < len(src) {
		c := src[i]
		switch {
		case c == ']':
			return i, values, nil
		case c == '"':
			s, next, e := grokScanBasicString(src, i)
			if e != nil {
				return 0, nil, e
			}
			values = append(values, s)
			i = next
		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == ',' || unicode.IsSpace(rune(c)):
			i++
		default:
			i++
		}
	}
	return 0, nil, fmt.Errorf("unclosed TOML array")
}

func grokScanBasicString(src string, open int) (string, int, error) {
	i := open + 1
	var b strings.Builder
	for i < len(src) {
		c := src[i]
		if c == '"' {
			return b.String(), i + 1, nil
		}
		if c == '\\' && i+1 < len(src) {
			i++
			switch src[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case '\\':
				b.WriteByte('\\')
			case '"':
				b.WriteByte('"')
			default:
				b.WriteByte(src[i])
			}
			i++
			continue
		}
		b.WriteByte(c)
		i++
	}
	return "", 0, fmt.Errorf("unclosed TOML string")
}
