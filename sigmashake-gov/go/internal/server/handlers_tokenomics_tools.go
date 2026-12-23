package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	tokToolsOutputMax  = 4 * 1024
	tokToolsRunTimeout = 60 * time.Second
)

const (
	tokToolInstalled = "installed"
	tokToolMissing   = "missing"
	tokToolOffPath   = "offpath"
	tokToolUnknown   = "unknown"
)

type tokToolCommands struct {
	Linux   string `json:"linux"`
	Darwin  string `json:"darwin"`
	Windows string `json:"windows"`
}

type tokToolRow struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Category string          `json:"category"`
	Status   string          `json:"status"`
	Detail   string          `json:"detail"`
	Why      string          `json:"why"`
	Commands tokToolCommands `json:"commands"`
	Runnable bool            `json:"runnable"`
	DocsURL  string          `json:"docsURL"`
}

type tokToolsDeps struct {
	home     func() string
	getenv   func(string) string
	lookPath func(string) (string, error)
	run      func(ctx context.Context, dir string, argv []string) (string, error)
	repoRoot func() string
	ssgBin   func() string
	mas      func() bool
	goos     string
	stat     func(string) (os.FileInfo, error)
}

func tokToolsDefaultDeps() tokToolsDeps {
	return tokToolsDeps{
		home:     config.Home,
		getenv:   os.Getenv,
		lookPath: exec.LookPath,
		run:      tokToolsExecRun,
		repoRoot: tokToolsFindRepoRoot,
		ssgBin:   config.SSGBinary,
		mas:      config.IsMAS,
		goos:     runtime.GOOS,
	}
}

var tokToolsDepsFn = tokToolsDefaultDeps

func tokToolsExecRun(ctx context.Context, dir string, argv []string) (string, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	winhide.Hide(cmd)
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "FORCE_COLOR=0")
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}

func tokToolsFindRepoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if tokToolsIsDir(filepath.Join(dir, "sigmashake-stk")) &&
			tokToolsIsDir(filepath.Join(dir, "sigmashake-gov")) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func tokToolsIsDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func (d tokToolsDeps) envSettingsPath() string {
	if v := strings.TrimSpace(d.getenv("CLAUDE_CONFIG_DIR")); v != "" {
		return filepath.Join(v, "settings.json")
	}
	return d.settingsPath()
}

func (d tokToolsDeps) claudeDir() string {
	return filepath.Join(d.home(), ".claude")
}

func (d tokToolsDeps) codexConfigPath() string {
	if v := strings.TrimSpace(d.getenv("CODEX_HOME")); v != "" {
		return filepath.Join(filepath.Clean(v), "config.toml")
	}
	return filepath.Join(d.home(), ".codex", "config.toml")
}

func (d tokToolsDeps) settingsPath() string {
	return filepath.Join(d.claudeDir(), "settings.json")
}

func (d tokToolsDeps) detectBinary(name string, extraPaths ...string) (status, detail string) {
	if p, err := d.lookPath(name); err == nil && p != "" {
		return tokToolInstalled, p
	}
	exe := name
	if d.goos == "windows" {
		exe += ".exe"
	}
	home := d.home()
	dirs := []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, "go", "bin"),
		"/opt/homebrew/bin",
		"/usr/local/bin",
	}
	if la := d.getenv("LOCALAPPDATA"); la != "" {
		dirs = append(dirs, filepath.Join(la, "Programs"))
	}
	cands := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		cands = append(cands, filepath.Join(dir, exe))
	}
	cands = append(cands, extraPaths...)
	for _, p := range cands {
		statFn := d.stat
		if statFn == nil {
			statFn = os.Stat
		}
		if fi, err := statFn(p); err == nil && !fi.IsDir() {
			return tokToolOffPath, p + " (installed but not on PATH)"
		}
	}
	return tokToolMissing, name + " not found on PATH or in the known install directories"
}

func tokToolsReadSettings(path string) (map[string]any, []byte, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{}, raw, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, raw, errors.New("settings.json is not a valid JSON object")
	}
	return m, raw, nil
}

func tokToolsEnvKeys(id string) [][2]string {
	switch id {
	case "claude-subagent-model":
		return [][2]string{{"CLAUDE_CODE_SUBAGENT_MODEL", "sonnet"}}
	case "claude-model-pins":
		return [][2]string{
			{"ANTHROPIC_DEFAULT_OPUS_MODEL", "claude-opus-5-6"},
			{"ANTHROPIC_DEFAULT_SONNET_MODEL", "claude-sonnet-5-5"},
			{"ANTHROPIC_DEFAULT_HAIKU_MODEL", "claude-haiku-5-5"},
		}
	case "claude-prompt-cache-1h":
		return [][2]string{{"ENABLE_PROMPT_CACHING_1H", "1"}}
	}
	return nil
}

func (d tokToolsDeps) envStatus(id string) (string, string) {
	m, _, err := tokToolsReadSettings(d.envSettingsPath())
	if err != nil {
		return tokToolUnknown, d.envSettingsPath() + ": " + err.Error()
	}
	env, _ := m["env"].(map[string]any)
	var missing []string
	for _, kv := range tokToolsEnvKeys(id) {
		if s, _ := env[kv[0]].(string); s != kv[1] {
			missing = append(missing, kv[0]+"="+kv[1])
		}
	}
	if len(missing) == 0 {
		return tokToolInstalled, "set in " + d.envSettingsPath()
	}
	return tokToolMissing, "not set in " + d.envSettingsPath() + ": " + strings.Join(missing, ", ")
}

func (d tokToolsDeps) applyEnv(id string) (string, error) {
	path := d.envSettingsPath()
	m, raw, err := tokToolsReadSettings(path)
	if err != nil {
		return "", err
	}
	if err := tokToolsMergeEnv(m, id); err != nil {
		return "", err
	}
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	out = append(out, '\n')

	if err := tokToolsWriteSettingsFile(path, out, raw); err != nil {
		return "", err
	}
	return "Updated " + path + " (backup: " + path + ".bak when the file existed)", nil
}

func tokToolsMergeEnv(m map[string]any, id string) error {
	env := map[string]any{}
	if cur, ok := m["env"]; ok {
		e, isObj := cur.(map[string]any)
		if !isObj {
			return errors.New(`settings.json "env" is not an object`)
		}
		env = e
	}
	for _, kv := range tokToolsEnvKeys(id) {
		env[kv[0]] = kv[1]
	}
	m["env"] = env
	return nil
}

func tokToolsWriteSettingsFile(path string, out, raw []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if fi, statErr := os.Stat(path); statErr == nil {
		mode = fi.Mode().Perm()
		if err := os.WriteFile(path+".bak", raw, mode); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(out)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmpName)
		return errors.Join(werr, cerr)
	}
	_ = os.Chmod(tmpName, mode)
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func (d tokToolsDeps) claudeHooksStatus() (string, string) {
	m, _, err := tokToolsReadSettings(d.settingsPath())
	if err != nil {
		return tokToolUnknown, d.settingsPath() + ": " + err.Error()
	}
	hooks, _ := m["hooks"].(map[string]any)
	pre, _ := hooks["PreToolUse"].([]any)
	for _, entry := range pre {
		em, _ := entry.(map[string]any)
		inner, _ := em["hooks"].([]any)
		for _, h := range inner {
			hm, _ := h.(map[string]any)
			if cmd, _ := hm["command"].(string); strings.Contains(cmd, " hook eval") {
				return tokToolInstalled, "PreToolUse hook found in " + d.settingsPath()
			}
		}
	}
	return tokToolMissing, "no ssg PreToolUse hook in " + d.settingsPath()
}

func (d tokToolsDeps) codexHooksStatus() (string, string) {
	path := d.codexConfigPath()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return tokToolMissing, path + " not found"
	}
	if err != nil {
		return tokToolUnknown, path + ": " + err.Error()
	}
	if strings.Contains(string(raw), "ssg-governance") {
		return tokToolInstalled, "ssg-governance found in " + path
	}
	return tokToolMissing, "no ssg-governance entry in " + path
}

func tokToolsSame(c string) tokToolCommands {
	return tokToolCommands{Linux: c, Darwin: c, Windows: c}
}

func (d tokToolsDeps) roster() []tokToolRow {
	runnable := !d.mas()
	var rows []tokToolRow

	st, de := d.claudeHooksStatus()
	rows = append(rows, tokToolRow{
		ID: "ssg-hooks-claude", Name: "ssg hooks in Claude Code", Category: "required",
		Status: st, Detail: de,
		Why:      "Without the hooks, Claude Code tool calls skip ssg governance and the token-saving rules.",
		Commands: tokToolsSame("ssg init --global"), Runnable: runnable,
		DocsURL: "https://code.claude.com/docs/en/hooks.md",
	})

	st, de = d.codexHooksStatus()
	rows = append(rows, tokToolRow{
		ID: "ssg-hooks-codex", Name: "ssg hooks in Codex", Category: "optional",
		Status: st, Detail: de,
		Why:      "Applies the same governance and token-saving rules to Codex sessions.",
		Commands: tokToolsSame("ssg init --client=codex"), Runnable: false,
		DocsURL: "https://github.com/openai/codex",
	})

	envDocs := "https://code.claude.com/docs/en/env-vars.md"
	st, de = d.envStatus("claude-subagent-model")
	rows = append(rows, tokToolRow{
		ID: "claude-subagent-model", Name: "Subagent model = sonnet", Category: "recommended",
		Status: st, Detail: de,
		Why: "Subagents run on the cheaper Sonnet model instead of the main-loop model.",
		Commands: tokToolCommands{
			Linux:   "export CLAUDE_CODE_SUBAGENT_MODEL=sonnet",
			Darwin:  "export CLAUDE_CODE_SUBAGENT_MODEL=sonnet",
			Windows: "setx CLAUDE_CODE_SUBAGENT_MODEL sonnet",
		},
		Runnable: runnable, DocsURL: envDocs,
	})

	st, de = d.envStatus("claude-model-pins")
	rows = append(rows, tokToolRow{
		ID: "claude-model-pins", Name: "Pin model aliases", Category: "recommended",
		Status: st, Detail: de,
		Why: "Pins the opus, sonnet, and haiku aliases to known model versions, so cost stays predictable.",
		Commands: tokToolCommands{
			Linux: "export ANTHROPIC_DEFAULT_OPUS_MODEL=claude-opus-5-6\n" +
				"export ANTHROPIC_DEFAULT_SONNET_MODEL=claude-sonnet-5-5\n" +
				"export ANTHROPIC_DEFAULT_HAIKU_MODEL=claude-haiku-5-5",
			Darwin: "export ANTHROPIC_DEFAULT_OPUS_MODEL=claude-opus-5-6\n" +
				"export ANTHROPIC_DEFAULT_SONNET_MODEL=claude-sonnet-5-5\n" +
				"export ANTHROPIC_DEFAULT_HAIKU_MODEL=claude-haiku-5-5",
			Windows: "setx ANTHROPIC_DEFAULT_OPUS_MODEL claude-opus-5-6\n" +
				"setx ANTHROPIC_DEFAULT_SONNET_MODEL claude-sonnet-5-5\n" +
				"setx ANTHROPIC_DEFAULT_HAIKU_MODEL claude-haiku-5-5",
		},
		Runnable: runnable, DocsURL: envDocs,
	})

	st, de = d.envStatus("claude-prompt-cache-1h")
	rows = append(rows, tokToolRow{
		ID: "claude-prompt-cache-1h", Name: "1-hour prompt cache", Category: "optional",
		Status: st, Detail: de + ". Only for API-key, Bedrock, Vertex, and Foundry users. Subscription users get the 1-hour cache automatically. 1-hour cache writes cost more.",
		Why: "Keeps the prompt cache warm for 1 hour, so long sessions re-read the cache instead of re-sending the prompt.",
		Commands: tokToolCommands{
			Linux:   "export ENABLE_PROMPT_CACHING_1H=1",
			Darwin:  "export ENABLE_PROMPT_CACHING_1H=1",
			Windows: "setx ENABLE_PROMPT_CACHING_1H 1",
		},
		Runnable: runnable, DocsURL: envDocs,
	})

	st, de = d.detectBinary("graphify")
	if st == tokToolMissing {
		if uvSt, _ := d.detectBinary("uv"); uvSt == tokToolMissing {
			de += ". uv is also missing. Install uv first: " +
				"linux/darwin: curl -LsSf https://astral.sh/uv/install.sh | sh ; " +
				`windows: powershell -ExecutionPolicy ByPass -c "irm https://astral.sh/uv/install.ps1 | iex"`
		}
	}
	rows = append(rows, tokToolRow{
		ID: "graphify", Name: "graphify", Category: "recommended", Status: st, Detail: de,
		Why:      "A scoped knowledge-graph query returns far fewer tokens than a recursive grep.",
		Commands: tokToolsSame("uv tool install graphifyy\n# fallback: pipx install graphifyy"),
		DocsURL:  "https://pypi.org/project/graphifyy/",
	})

	st, de = d.detectBinary("claude")
	rows = append(rows, tokToolRow{
		ID: "claude-code", Name: "Claude Code", Category: "required", Status: st, Detail: de,
		Why: "The client that ssg governs.",
		Commands: tokToolCommands{
			Linux:   "curl -fsSL https://claude.ai/install.sh | bash",
			Darwin:  "curl -fsSL https://claude.ai/install.sh | bash",
			Windows: "irm https://claude.ai/install.ps1 | iex",
		},
		DocsURL: "https://code.claude.com/docs/en/setup.md",
	})

	st, de = d.detectBinary("codex")
	rows = append(rows, tokToolRow{
		ID: "codex-cli", Name: "Codex CLI", Category: "optional", Status: st, Detail: de,
		Why: "A second client that ssg governs.",
		Commands: tokToolCommands{
			Linux:   "curl -fsSL https://chatgpt.com/codex/install.sh | sh",
			Darwin:  "curl -fsSL https://chatgpt.com/codex/install.sh | sh",
			Windows: `powershell -ExecutionPolicy ByPass -c "irm https://chatgpt.com/codex/install.ps1 | iex"`,
		},
		DocsURL: "https://github.com/openai/codex",
	})

	rows = append(rows, d.ossToolRows()...)
	return rows
}

var tokToolsOSS = []struct{ id, name, repo, why string }{
	{"stk", "stk", "stk", "Reduces noisy command output (git, npm, docker, go build) before it reaches the model."},
	{"headroom", "headroom", "headroom", "Compresses large tool output and keeps the original retrievable."},
	{"sigmashake-tokens", "tokens", "tokens", "Tracks Claude Code token usage per model and shows it on a local dashboard."},
	{"agent-os", "agent-os", "agent-os", "Answers codebase questions from an index, so the agent reads fewer files."},
}

func tokToolsOSSCommands(repo string) tokToolCommands {
	base := "https://raw.githubusercontent.com/sigmashakeinc/" + repo + "/main/"
	unix := "curl -fsSL " + base + "install.sh | sh"
	return tokToolCommands{
		Linux:   unix,
		Darwin:  unix,
		Windows: `powershell -ExecutionPolicy ByPass -c "irm ` + base + `install.ps1 | iex"`,
	}
}

func (d tokToolsDeps) ossToolRows() []tokToolRow {
	home := d.home()
	rows := make([]tokToolRow, 0, len(tokToolsOSS))
	for _, t := range tokToolsOSS {
		exe := t.repo
		if d.goos == "windows" {
			exe += ".exe"
		}
		extra := []string{filepath.Join(home, ".local", "bin", exe)}
		if la := d.getenv("LOCALAPPDATA"); la != "" {
			extra = append(extra, filepath.Join(la, "Programs", t.repo, exe))
		}
		if t.repo == "agent-os" {
			extra = append(extra, filepath.Join(home, ".bun", "bin", exe))
		}
		st, de := d.detectBinary(t.repo, extra...)
		rows = append(rows, tokToolRow{
			ID: t.id, Name: t.name, Category: "recommended", Status: st, Detail: de,
			Why:      t.why,
			Commands: tokToolsOSSCommands(t.repo),
			Runnable: false,
			DocsURL:  "https://github.com/sigmashakeinc/" + t.repo,
		})
	}
	return rows
}

func (r *Router) registerTokenomicsTools() {
	r.mux.HandleFunc("GET /api/json/tokenomics/tools", r.handleTokenomicsTools)
	r.mux.HandleFunc("POST /api/json/tokenomics/tools/{id}/run", r.handleTokenomicsToolRun)
}

func (r *Router) handleTokenomicsTools(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"tools": tokToolsDepsFn().roster()})
}

func tokToolsTruncate(s string) string {
	if len(s) > tokToolsOutputMax {
		s = s[:tokToolsOutputMax]
	}
	return strings.ToValidUTF8(s, "")
}

func (r *Router) handleTokenomicsToolRun(w http.ResponseWriter, req *http.Request) {
	d := tokToolsDepsFn()
	id := strings.TrimSpace(req.PathValue("id"))
	var row *tokToolRow
	rows := d.roster()
	for i := range rows {
		if rows[i].ID == id {
			row = &rows[i]
			break
		}
	}
	if row == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "unknown tool id"})
		return
	}
	if d.mas() {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok": false, "error": "Tool actions are disabled in App Store builds", "tool": row,
		})
		return
	}
	var argv []string
	switch id {
	case "ssg-hooks-claude":
		argv = []string{d.ssgBin(), "init", "--global"}
	case "claude-subagent-model", "claude-model-pins", "claude-prompt-cache-1h":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok": false, "error": "this tool is copy-only; run the shown command yourself", "tool": row,
		})
		return
	}

	var output string
	var runErr error
	if argv != nil {
		ctx, cancel := context.WithTimeout(req.Context(), tokToolsRunTimeout)
		defer cancel()
		output, runErr = d.run(ctx, d.home(), argv)
	} else {
		output, runErr = d.applyEnv(id)
	}

	fresh := tokToolsFreshRow(d, id)
	status := http.StatusOK
	if runErr != nil {
		status = http.StatusInternalServerError
		if argv == nil {
			status = http.StatusUnprocessableEntity
		}
		output += "\nerror: " + runErr.Error()
	}
	writeJSON(w, status, map[string]any{
		"ok": runErr == nil, "output": tokToolsTruncate(output), "tool": fresh,
	})
}

func tokToolsFreshRow(d tokToolsDeps, id string) tokToolRow {
	for _, r := range d.roster() {
		if r.ID == id {
			return r
		}
	}
	return tokToolRow{ID: id}
}
