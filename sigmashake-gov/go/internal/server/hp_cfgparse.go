package server

import (
	"encoding/json"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

type hpWordSplitter struct {
	words  []string
	cur    strings.Builder
	inWord bool
	quote  rune
}

func (w *hpWordSplitter) flush() {
	if w.inWord {
		w.words = append(w.words, w.cur.String())
		w.cur.Reset()
		w.inWord = false
	}
}

func (w *hpWordSplitter) feedSingle(r rune) {
	if r == '\'' {
		w.quote = 0
		return
	}
	w.cur.WriteRune(r)
}

func (w *hpWordSplitter) feedDouble(r, next rune) bool {
	switch {
	case r == '"':
		w.quote = 0
	case r == '\\' && (next == '"' || next == '\\'):
		w.cur.WriteRune(next)
		return true
	default:
		w.cur.WriteRune(r)
	}
	return false
}

func (w *hpWordSplitter) feedBare(r rune) {
	switch {
	case r == '\'' || r == '"':
		w.quote = r
		w.inWord = true
	case r == ' ' || r == '\t' || r == '\n':
		w.flush()
	default:
		w.cur.WriteRune(r)
		w.inWord = true
	}
}

func (w *hpWordSplitter) feed(r, next rune) bool {
	switch w.quote {
	case '\'':
		w.feedSingle(r)
	case '"':
		return w.feedDouble(r, next)
	default:
		w.feedBare(r)
	}
	return false
}

func hpShellWords(cmd string) []string {
	w := &hpWordSplitter{}
	runes := []rune(cmd)
	for i := 0; i < len(runes); i++ {
		var next rune
		if i+1 < len(runes) {
			next = runes[i+1]
		}
		if w.feed(runes[i], next) {
			i++
		}
	}
	w.flush()
	return w.words
}

var hpEnvAssignRE = lazyRe(`^[A-Za-z_][A-Za-z0-9_]*=`)

func hpCommandWords(cmd string) []string {
	words := hpShellWords(cmd)
	for len(words) > 0 && (hpEnvAssignRE().MatchString(words[0]) || words[0] == "env") {
		words = words[1:]
	}
	return words
}

func hpProgramRunnable(prog string) bool {
	if prog == "" {
		return false
	}
	if hpIsRelativeProgramPath(prog) {
		return false
	}
	if strings.ContainsAny(prog, `/\`) {
		return hpIsExecutableFile(prog)
	}
	_, err := exec.LookPath(prog)
	return err == nil
}

func hpCommandLineRunnable(cmd string) bool {
	words := hpCommandWords(cmd)
	return len(words) > 0 && hpProgramRunnable(words[0])
}

var hpSsgProgRE = lazyRe(`^[sS][sS][gG](-[gG][oO](-[cC][oO][nN][sS][oO][lL][eE])?|-[hH][oO][oO][kK][wW])?(\.[eE][xX][eE])?$`)

type hpHookFlag struct {
	value func(string) bool
}

func hpAnyHookValue(v string) bool { return v != "" }

func hpHookSourceValue(v string) bool { return v == "native" || v == "plugin" }

func hpAskModeValue(v string) bool { return v == "native" || v == "tty" || v == "dashboard" }

func hpAskFallbackValue(v string) bool { return v == "deny" || v == "block" }

var hpHookFlags = map[string]map[string]hpHookFlag{
	"eval": {
		"ask_mode":     {hpAskModeValue},
		"ask_fallback": {hpAskFallbackValue},
		"ask_timeout":  {hpAnyHookValue},
		"verbose":      {},
		"json":         {},
	},
	"codex": {
		"source": {hpHookSourceValue},
		"client": {hpAnyHookValue},
	},
	"post-eval": {
		"client": {hpAnyHookValue},
	},
}

func hpHookArgsKnown(event string, args []string) bool {
	flags := hpHookFlags[event]
	for i := 0; i < len(args); i++ {
		last, ok := hpHookArgKnown(flags, args, i)
		if !ok {
			return false
		}
		i = last
	}
	return true
}

func hpHookArgKnown(flags map[string]hpHookFlag, args []string, i int) (int, bool) {
	name, val, hasVal := strings.Cut(args[i], "=")
	if !strings.HasPrefix(name, "--") {
		return i, false
	}
	f, ok := flags[name[2:]]
	if !ok {
		return i, false
	}
	if f.value == nil {
		return i, !hasVal || val == "true" || val == "false"
	}
	if !hasVal {
		i++
		if i >= len(args) {
			return i, false
		}
		val = args[i]
	}
	return i, !strings.HasPrefix(val, "-") && f.value(val)
}

func hpCommandRunsSsg(cmd string, sub ...string) bool {
	if !hpCommandFormIsPlain(cmd) {
		return false
	}
	words := hpCommandWords(cmd)
	if len(words) < 1+len(sub) {
		return false
	}
	if !hpSsgProgRE().MatchString(hpLastPathSegment(words[0])) {
		return false
	}
	for i, s := range sub {
		if words[1+i] != s {
			return false
		}
	}
	rest := words[1+len(sub):]
	if len(rest) == 0 {
		return true
	}
	return len(sub) == 2 && sub[0] == "hook" && hpHookArgsKnown(sub[1], rest)
}

func hpCollectCommands(v any) []string {
	switch t := v.(type) {
	case string:
		if t != "" {
			return []string{t}
		}
	case []any:
		return hpCollectFromList(t)
	case map[string]any:
		return hpCollectFromMap(t)
	}
	return nil
}

var CursorBlockingHookEvents = []string{"preToolUse", "beforeShellExecution", "beforeMCPExecution", "beforeReadFile", "subagentStart"}

func hpCollectBlockingCommands(doc map[string]any) []string {
	hooks, _ := doc["hooks"].(map[string]any)
	out := make([]string, 0, len(CursorBlockingHookEvents))
	for _, event := range CursorBlockingHookEvents {
		out = append(out, hpCollectCommands(hooks[event])...)
	}
	return out
}

func hpCollectFromList(list []any) []string {
	out := make([]string, 0, len(list))
	for _, x := range list {
		out = append(out, hpCollectCommands(x)...)
	}
	return out
}

func hpCollectFromMap(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		if k == "command" {
			out = append(out, hpCommandValue(m[k])...)
			continue
		}
		out = append(out, hpCollectCommands(m[k])...)
	}
	return out
}

func hpCommandValue(x any) []string {
	switch c := x.(type) {
	case string:
		if c != "" {
			return []string{c}
		}
	case []any:
		var parts []string
		for _, p := range c {
			if s, ok := p.(string); ok {
				parts = append(parts, s)
			}
		}
		if len(parts) > 0 {
			return []string{strings.Join(parts, " ")}
		}
	}
	return nil
}

func hpJSONObject(body string) (map[string]any, bool) {
	if strings.TrimSpace(body) == "" {
		return nil, false
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(body), &doc); err != nil || doc == nil {
		return nil, false
	}
	return doc, true
}

func hpJSONCObject(body string) (map[string]any, bool) {
	stripped, ok := hpStripJSONC(body)
	if !ok {
		return nil, false
	}
	return hpJSONObject(stripped)
}

func hpMapAt(doc map[string]any, keys ...string) map[string]any {
	cur := doc
	for _, k := range keys {
		next, _ := cur[k].(map[string]any)
		if next == nil {
			return nil
		}
		cur = next
	}
	return cur
}

func hpMcpEntryCommands(doc map[string]any, container string) []string {
	servers := hpMapAt(doc, container)
	if servers == nil {
		return nil
	}
	entry, ok := servers["ssg-governance"]
	if !ok {
		return nil
	}
	if obj, isObj := entry.(map[string]any); isObj {
		return hpMcpCommandValue(obj["command"])
	}
	return hpMcpCommandValue(entry)
}

func hpMcpEntryDefined(doc map[string]any, container string) bool {
	servers := hpMapAt(doc, container)
	if servers == nil {
		return false
	}
	_, ok := servers["ssg-governance"]
	return ok
}

func hpMcpCommandValue(x any) []string {
	list, isList := x.([]any)
	if !isList {
		return hpCommandValue(x)
	}
	if len(list) > 0 {
		if prog, ok := list[0].(string); ok && prog != "" {
			return []string{prog}
		}
	}
	return nil
}

type hpTomlTable struct {
	Header string
	Values map[string]string
}

func hpTomlTables(body string) []hpTomlTable {
	tables := []hpTomlTable{{Header: "", Values: map[string]string{}}}
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			tables = append(tables, hpTomlTable{Header: line, Values: map[string]string{}})
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		if s, ok := hpTomlString(strings.TrimSpace(v)); ok {
			tables[len(tables)-1].Values[key] = s
		} else {
			tables[len(tables)-1].Values[key] = ""
			tables[len(tables)-1].Values["\x00raw:"+key] = strings.TrimSpace(v)
		}
	}
	return tables
}

func hpTomlString(raw string) (string, bool) {
	if len(raw) >= 2 && raw[0] == '"' {
		if end := strings.LastIndexByte(raw, '"'); end > 0 {
			if s, err := strconv.Unquote(raw[:end+1]); err == nil && utf8.ValidString(s) {
				return s, true
			}
			return raw[1:end], true
		}
	}
	if len(raw) >= 2 && raw[0] == '\'' {
		if end := strings.LastIndexByte(raw, '\''); end > 0 {
			return raw[1:end], true
		}
	}
	return "", false
}

func hpTomlHasKey(tables []hpTomlTable, key string) bool {
	for _, t := range tables {
		if _, ok := t.Values[key]; ok {
			return true
		}
	}
	return false
}

func hpTomlCommands(tables []hpTomlTable, headerPrefixes ...string) []string {
	var out []string
	for _, t := range tables {
		for _, p := range headerPrefixes {
			if strings.HasPrefix(t.Header, p) {
				if c := t.Values["command"]; c != "" {
					out = append(out, c)
				}
				break
			}
		}
	}
	return out
}

func hpAnyCommandRunsSsg(cmds []string, sub ...string) (found, runnable bool, first string) {
	for _, c := range cmds {
		if !hpCommandRunsSsg(c, sub...) {
			continue
		}
		found = true
		if hpCommandLineRunnable(c) {
			return true, true, c
		}
		if first == "" {
			first = c
		}
	}
	return found, false, first
}

func hpAnyProgramRunnable(cmds []string) (bool, string) {
	for _, c := range cmds {
		if hpCommandLineRunnable(c) || hpProgramRunnable(c) {
			return true, c
		}
	}
	return false, ""
}

func hpAnySsgProgramRunnable(cmds []string) bool {
	for _, c := range cmds {
		if w := hpCommandWords(c); len(w) > 0 && hpProgramNameIsSsg(w[0]) && hpProgramRunnable(w[0]) {
			return true
		}
		if hpProgramNameIsSsg(c) && hpProgramRunnable(c) {
			return true
		}
	}
	return false
}

func hpProgramNameIsSsg(prog string) bool {
	base := strings.TrimSuffix(hpASCIILower(hpLastPathSegment(prog)), ".exe")
	switch base {
	case "ssg", "ssg-go", "ssg-go-console":
		return true
	}
	return false
}

func hpASCIILower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

func hpFileExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}
