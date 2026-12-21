package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const maxWalkDepth = 50

var ssgProgPattern = asciiFold("ssg") + `(?:` + asciiFold("-go") + `(?:` + asciiFold("-console") + `)?|` +
	asciiFold("-hookw") + `)?(?:\.` + asciiFold("exe") + `)?`

func asciiFold(lit string) string {
	var b strings.Builder
	for i := 0; i < len(lit); i++ {
		c := lit[i]
		switch {
		case c == '\\' && i+1 < len(lit):
			b.WriteByte(c)
			i++
			b.WriteByte(lit[i])
		case c >= 'a' && c <= 'z':
			b.WriteString("[" + string(c) + string(c-'a'+'A') + "]")
		case c >= 'A' && c <= 'Z':
			b.WriteString("[" + string(c-'A'+'a') + string(c) + "]")
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

var ssgEvalHookRE = regexp.MustCompile(`(?:^|[\s"'/\\])` + ssgProgPattern + `["']?\s+` + asciiFold("hook") + `\s+` + asciiFold("eval"))

var jsoncTrailingCommaRE = regexp.MustCompile(`,(\s*[}\]])`)

type HookWiring struct {
	Global           bool
	Project          bool
	ProjectLocal     bool
	ProjectFile      string
	ProjectLocalFile string
}

func CheckHookWiring(startDir string) HookWiring {
	globalFile := filepath.Join(Home(), ".claude", "settings.json")

	var w HookWiring
	if c, ok := readIfPresent(globalFile); ok {
		w.Global = settingsRegistersSsgHook(c)
	}

	projectFile := FindSettingsFile(startDir)
	w.ProjectFile = projectFile
	if projectFile != "" && !samePath(projectFile, globalFile) {
		if c, ok := readIfPresent(projectFile); ok {
			w.Project = settingsRegistersSsgHook(c)
		}
		localFile := filepath.Join(filepath.Dir(projectFile), "settings.local.json")
		if c, ok := readIfPresent(localFile); ok && settingsRegistersSsgHook(c) {
			w.ProjectLocal = true
			w.ProjectLocalFile = localFile
		}
	}
	return w
}

func IsSsgHookWired(startDir string) bool {
	w := CheckHookWiring(startDir)
	return w.Global || w.Project || w.ProjectLocal
}

func FindSettingsFile(startDir string) string {
	if local := walkUpFor(startDir, filepath.Join(".claude", "settings.json")); local != "" {
		return local
	}
	g := filepath.Join(Home(), ".claude", "settings.json")
	if exists(g) {
		return g
	}
	return ""
}

func FindConfigFile(startDir string) string {
	return walkUpFor(startDir, filepath.Join(".sigmashake", "config.toml"))
}

func FindProjectRoot(startDir string) string {
	if s := walkUpFor(startDir, filepath.Join(".claude", "settings.json")); s != "" {
		return filepath.Dir(filepath.Dir(s))
	}
	if c := walkUpFor(startDir, filepath.Join(".sigmashake", "config.toml")); c != "" {
		return filepath.Dir(filepath.Dir(c))
	}
	return ""
}

func walkUpFor(startDir, relPath string) string {
	home := absOrSelf(Home())
	dir := absOrSelf(startDir)
	for depth := 0; depth < maxWalkDepth; depth++ {
		if filepath.Clean(dir) == home {
			return ""
		}
		candidate := filepath.Join(dir, relPath)
		if exists(candidate) {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
	return ""
}

func settingsRegistersSsgHook(content string) bool {
	var cfg struct {
		Hooks struct {
			PreToolUse []struct {
				Hooks []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"PreToolUse"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(stripJSONC(content)), &cfg); err != nil {
		return false
	}
	for _, e := range cfg.Hooks.PreToolUse {
		for _, h := range e.Hooks {
			if ssgEvalHookRE.MatchString(h.Command) {
				return true
			}
		}
	}
	return false
}

func stripJSONC(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inStr, esc := false, false
	i := 0
	for i < len(s) {
		c := s[i]
		if inStr {
			b.WriteByte(c)
			inStr, esc = stripJSONCStringStep(c, esc)
			i++
			continue
		}
		if c == '"' {
			inStr = true
			b.WriteByte(c)
			i++
			continue
		}
		if next, ok := stripJSONCSkipComment(s, i); ok {
			i = next
			continue
		}
		b.WriteByte(c)
		i++
	}
	return jsoncTrailingCommaRE.ReplaceAllString(b.String(), "$1")
}

func stripJSONCStringStep(c byte, esc bool) (inStr, nextEsc bool) {
	if esc {
		return true, false
	}
	if c == '\\' {
		return true, true
	}
	if c == '"' {
		return false, false
	}
	return true, false
}

func stripJSONCSkipComment(s string, i int) (int, bool) {
	if s[i] != '/' || i+1 >= len(s) {
		return i, false
	}
	switch s[i+1] {
	case '/':
		i += 2
		for i < len(s) && s[i] != '\n' {
			i++
		}
		return i, true
	case '*':
		i += 2
		for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
			i++
		}
		return i + 2, true
	}
	return i, false
}

func readIfPresent(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(data), true
}

func absOrSelf(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return filepath.Clean(a)
	}
	return filepath.Clean(p)
}

func samePath(a, b string) bool { return absOrSelf(a) == absOrSelf(b) }

func ssgHookREFor(subcommand string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|[^A-Za-z0-9_.-])` + ssgProgPattern + `["']?\s+` + asciiFold("hook") + `\s+` +
		asciiFold(regexp.QuoteMeta(subcommand)) + `(?:\s|$)`)
}

func collectStringLeaves(v any, out *[]string) {
	switch t := v.(type) {
	case string:
		*out = append(*out, t)
	case []any:
		for _, item := range t {
			collectStringLeaves(item, out)
		}
	case map[string]any:
		for _, item := range t {
			collectStringLeaves(item, out)
		}
	}
}

func RegistersSsgHook(content, event, subcommand string) bool {
	if strings.TrimSpace(content) == "" {
		return false
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stripJSONC(content)), &doc); err != nil {
		return false
	}
	hooks, ok := doc["hooks"].(map[string]any)
	if !ok {
		return false
	}
	section, ok := hooks[event]
	if !ok {
		return false
	}
	var leaves []string
	collectStringLeaves(section, &leaves)
	re := ssgHookREFor(subcommand)
	for _, leaf := range leaves {
		if re.MatchString(leaf) {
			return true
		}
	}
	return false
}
