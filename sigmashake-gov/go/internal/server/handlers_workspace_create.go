package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

var wscreateSlugRe = lazyRe(`^[a-z][a-z0-9-]{1,63}$`)

var wscreateAllowedTypes = map[string]bool{
	"cf-worker": true,
	"bun":       true,
	"elixir":    true,
	"native":    true,
}

type wscreateBody struct {
	Slug        *string `json:"slug"`
	Type        *string `json:"type"`
	Description *string `json:"description"`
	About       *string `json:"about"`
}

type wscreateProjectCard struct {
	Slug            string   `json:"slug"`
	Dir             string   `json:"dir"`
	Type            string   `json:"type"`
	Description     string   `json:"description"`
	Scripts         []string `json:"scripts"`
	HasWranglerToml bool     `json:"hasWranglerToml"`
	HasClaudeMd     bool     `json:"hasClaudeMd"`
}

func (r *Router) registerWorkspaceCreate() {
	r.mux.HandleFunc("POST /api/json/workspace/create", r.handlePostJSONWorkspaceCreate)
}

func (r *Router) handlePostJSONWorkspaceCreate(w http.ResponseWriter, req *http.Request) {
	if config.IsMAS() {
		writeError(w, http.StatusForbidden, "Workspace project creation is disabled in App Store builds")
		return
	}
	var body wscreateBody
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	root, err := miscResolveWorkspaceRoot(req.URL.Query().Get("root"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	slug := strings.TrimSpace(wscreateDeref(body.Slug))
	typ := wscreateDeref(body.Type)
	description := strings.TrimSpace(wscreateDeref(body.Description))
	about := strings.TrimSpace(wscreateDeref(body.About))

	if status, msg := wscreateValidateFields(slug, typ); msg != "" {
		writeError(w, status, msg)
		return
	}

	target := filepath.Clean(filepath.Join(root, slug))
	guard := filepath.Clean(root) + string(os.PathSeparator)
	if !strings.HasPrefix(target+string(os.PathSeparator), guard) {
		writeError(w, http.StatusBadRequest, "Invalid project location.")
		return
	}

	if miscPathExists(target) {
		writeError(w, http.StatusConflict,
			fmt.Sprintf(`A folder called "%s" already exists in this workspace.`, slug))
		return
	}

	if err := os.MkdirAll(target, 0o755); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	effectiveDesc, effectiveAbout := wscreateEffectiveTexts(typ, description, about)

	if err := wscreateWriteProjectFiles(target, slug, typ, effectiveDesc, effectiveAbout); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	card := wscreateProjectCard{
		Slug:            slug,
		Dir:             target,
		Type:            typ,
		Description:     effectiveDesc,
		Scripts:         wscreateListScriptsForType(typ),
		HasWranglerToml: typ == "cf-worker",
		HasClaudeMd:     true,
	}
	writeJSON(w, http.StatusOK, map[string]any{"project": card})
}

func wscreateValidateFields(slug, typ string) (int, string) {
	if slug == "" {
		return http.StatusBadRequest, "Project name is required."
	}
	if !wscreateSlugRe().MatchString(slug) {
		return http.StatusBadRequest,
			`Project name must start with a lowercase letter and use only lowercase letters, numbers, and hyphens (e.g. "my-app", "todo-tracker").`
	}
	if !wscreateAllowedTypes[typ] {
		return http.StatusBadRequest, fmt.Sprintf("Unknown project type: %s", typ)
	}
	return 0, ""
}

func wscreateEffectiveTexts(typ, description, about string) (string, string) {
	effectiveDesc := description
	if effectiveDesc == "" {
		effectiveDesc = wscreateDefaultDescription(typ)
	}
	effectiveAbout := about
	if effectiveAbout == "" {
		effectiveAbout = wscreateDefaultAbout(typ)
	}
	return effectiveDesc, effectiveAbout
}

func wscreateDeref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func wscreateListScriptsForType(typ string) []string {
	switch typ {
	case "cf-worker":
		return []string{"build", "deploy", "dev", "typecheck"}
	case "bun":
		return []string{"dev", "test", "typecheck"}
	case "elixir":
		return []string{"dev", "test"}
	case "native":
		return []string{"build", "test"}
	}
	return []string{}
}

func wscreateDefaultDescription(typ string) string {
	switch typ {
	case "cf-worker":
		return "A small web service that runs in the cloud."
	case "bun":
		return "A JavaScript / TypeScript app."
	case "elixir":
		return "A long-running Elixir service."
	case "native":
		return "A native program written in Rust."
	}
	return ""
}

func wscreateDefaultAbout(typ string) string {
	switch typ {
	case "cf-worker":
		return strings.Join([]string{
			"This is a Cloudflare Worker — a small piece of code that runs on Cloudflare's network and answers HTTP requests.",
			"",
			"Use \"Preview on this computer\" to start a local dev server. When you're happy with it, use \"Publish to the internet\" to push the live version.",
		}, "\n")
	case "bun":
		return strings.Join([]string{
			"This is a Bun app — a JavaScript / TypeScript program that runs locally or on a server.",
			"",
			"Edit `src/index.ts` to change what it does. Use \"Preview on this computer\" to run it from the workspace.",
		}, "\n")
	case "elixir":
		return strings.Join([]string{
			"This is an Elixir service — a long-running background program built on the BEAM.",
			"",
			"Run `mix deps.get` once before previewing. The service definition lives in `lib/`.",
		}, "\n")
	case "native":
		return strings.Join([]string{
			"This is a native Rust program. It compiles to a binary you can run on your computer.",
			"",
			"Edit `src/main.rs` to change what it does. Use \"Prepare it for release\" to compile the release binary.",
		}, "\n")
	}
	return ""
}

func wscreateCommandsBlockFor(typ string) string {
	switch typ {
	case "cf-worker":
		return strings.Join([]string{
			"| Command | What it does |",
			"|---|---|",
			"| `bun run dev` | Local dev server (Wrangler) |",
			"| `bun run deploy` | Publish to Cloudflare |",
			"| `bun run typecheck` | TypeScript check |",
		}, "\n")
	case "bun":
		return strings.Join([]string{
			"| Command | What it does |",
			"|---|---|",
			"| `bun run dev` | Run locally |",
			"| `bun run test` | Run tests |",
			"| `bun run typecheck` | TypeScript check |",
		}, "\n")
	case "elixir":
		return strings.Join([]string{
			"| Command | What it does |",
			"|---|---|",
			"| `mix run --no-halt` | Run locally |",
			"| `mix test` | Run tests |",
		}, "\n")
	case "native":
		return strings.Join([]string{
			"| Command | What it does |",
			"|---|---|",
			"| `cargo run` | Build + run |",
			"| `cargo build --release` | Optimized release binary |",
			"| `cargo test` | Run tests |",
		}, "\n")
	}
	return ""
}

func wscreateToModuleName(slug string) string {
	parts := strings.Split(slug, "-")
	for i, p := range parts {
		if len(p) == 0 {
			continue
		}
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	return strings.Join(parts, "")
}

func wscreateWriteProjectFiles(target, slug, typ, description, about string) error {
	claudeMd := strings.Join([]string{
		"# " + slug,
		"",
		"<!-- workspace:about -->",
		about,
		"<!-- /workspace:about -->",
		"",
		"## Commands",
		"",
		wscreateCommandsBlockFor(typ),
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(target, "CLAUDE.md"), []byte(claudeMd), 0o644); err != nil {
		return err
	}

	switch typ {
	case "cf-worker":
		return wscreateWriteCfWorker(target, slug, description)
	case "bun":
		return wscreateWriteBun(target, slug, description)
	case "elixir":
		return wscreateWriteElixir(target, slug, description)
	case "native":
		return wscreateWriteNative(target, slug, description)
	}
	return nil
}

func wscreateWriteCfWorker(target, slug, description string) error {
	type cfScripts struct {
		Dev       string `json:"dev"`
		Deploy    string `json:"deploy"`
		Build     string `json:"build"`
		Typecheck string `json:"typecheck"`
	}
	type cfPkg struct {
		Name        string    `json:"name"`
		Private     bool      `json:"private"`
		Version     string    `json:"version"`
		Description string    `json:"description"`
		Type        string    `json:"type"`
		Scripts     cfScripts `json:"scripts"`
	}
	pkg := cfPkg{
		Name:        slug,
		Private:     true,
		Version:     "0.1.0",
		Description: description,
		Type:        "module",
		Scripts: cfScripts{
			Dev:       "wrangler dev",
			Deploy:    "wrangler deploy",
			Build:     `echo "build runs as part of deploy"`,
			Typecheck: "tsc --noEmit",
		},
	}
	pkgBytes, err := json.MarshalIndent(pkg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(target, "package.json"), append(pkgBytes, '\n'), 0o644); err != nil {
		return err
	}

	wrangler := strings.Join([]string{
		`name = "` + slug + `"`,
		`main = "src/worker.ts"`,
		`compatibility_date = "2025-04-03"`,
		"",
		wranglerObservabilityTOML,
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(target, "wrangler.toml"), []byte(wrangler), 0o644); err != nil {
		return err
	}

	type cfTSCompilerOptions struct {
		Target           string   `json:"target"`
		Module           string   `json:"module"`
		ModuleResolution string   `json:"moduleResolution"`
		Strict           bool     `json:"strict"`
		SkipLibCheck     bool     `json:"skipLibCheck"`
		Types            []string `json:"types"`
	}
	type cfTSConfig struct {
		CompilerOptions cfTSCompilerOptions `json:"compilerOptions"`
		Include         []string            `json:"include"`
	}
	tsconfig := cfTSConfig{
		CompilerOptions: cfTSCompilerOptions{
			Target:           "es2022",
			Module:           "es2022",
			ModuleResolution: "bundler",
			Strict:           true,
			SkipLibCheck:     true,
			Types:            []string{"@cloudflare/workers-types"},
		},
		Include: []string{"src/**/*.ts"},
	}
	tscBytes, err := json.MarshalIndent(tsconfig, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(target, "tsconfig.json"), append(tscBytes, '\n'), 0o644); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Join(target, "src"), 0o755); err != nil {
		return err
	}
	worker := strings.Join([]string{
		`// ` + slug + ` — Cloudflare Worker entrypoint`,
		"",
		"export default {",
		"  async fetch(request: Request): Promise<Response> {",
		`    return new Response("Hello from ` + slug + `!", {`,
		`      headers: {"Content-Type": "text/plain; charset=utf-8"},`,
		"    });",
		"  },",
		"};",
		"",
	}, "\n")
	return os.WriteFile(filepath.Join(target, "src", "worker.ts"), []byte(worker), 0o644)
}

func wscreateWriteBun(target, slug, description string) error {
	type bunScripts struct {
		Dev       string `json:"dev"`
		Test      string `json:"test"`
		Typecheck string `json:"typecheck"`
	}
	type bunPkg struct {
		Name        string     `json:"name"`
		Private     bool       `json:"private"`
		Version     string     `json:"version"`
		Description string     `json:"description"`
		Type        string     `json:"type"`
		Scripts     bunScripts `json:"scripts"`
	}
	pkg := bunPkg{
		Name:        slug,
		Private:     true,
		Version:     "0.1.0",
		Description: description,
		Type:        "module",
		Scripts: bunScripts{
			Dev:       "bun run src/index.ts",
			Test:      "bun test",
			Typecheck: "tsc --noEmit",
		},
	}
	pkgBytes, err := json.MarshalIndent(pkg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(target, "package.json"), append(pkgBytes, '\n'), 0o644); err != nil {
		return err
	}

	type bunTSCompilerOptions struct {
		Target           string `json:"target"`
		Module           string `json:"module"`
		ModuleResolution string `json:"moduleResolution"`
		Strict           bool   `json:"strict"`
		SkipLibCheck     bool   `json:"skipLibCheck"`
	}
	type bunTSConfig struct {
		CompilerOptions bunTSCompilerOptions `json:"compilerOptions"`
		Include         []string             `json:"include"`
	}
	tsconfig := bunTSConfig{
		CompilerOptions: bunTSCompilerOptions{
			Target:           "es2022",
			Module:           "es2022",
			ModuleResolution: "bundler",
			Strict:           true,
			SkipLibCheck:     true,
		},
		Include: []string{"src/**/*.ts"},
	}
	tscBytes, err := json.MarshalIndent(tsconfig, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(target, "tsconfig.json"), append(tscBytes, '\n'), 0o644); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Join(target, "src"), 0o755); err != nil {
		return err
	}
	return os.WriteFile(
		filepath.Join(target, "src", "index.ts"),
		[]byte("// "+slug+" — Bun entrypoint\n\nconsole.log(\"Hello from "+slug+"!\");\n"),
		0o644,
	)
}

func wscreateWriteElixir(target, slug, description string) error {
	appName := strings.ReplaceAll(slug, "-", "_")
	moduleName := wscreateToModuleName(slug)

	descJSON, err := json.Marshal(description)
	if err != nil {
		return err
	}
	mixExs := strings.Join([]string{
		"defmodule " + moduleName + ".MixProject do",
		"  use Mix.Project",
		"",
		"  def project do",
		"    [",
		"      app: :" + appName + ",",
		`      version: "0.1.0",`,
		`      elixir: "~> 1.16",`,
		"      description: " + string(descJSON) + ",",
		"      deps: deps()",
		"    ]",
		"  end",
		"",
		"  def application do",
		"    [extra_applications: [:logger]]",
		"  end",
		"",
		"  defp deps, do: []",
		"end",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(target, "mix.exs"), []byte(mixExs), 0o644); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Join(target, "lib"), 0o755); err != nil {
		return err
	}
	descJSONStr := string(descJSON)
	libFile := strings.Join([]string{
		"defmodule " + moduleName + " do",
		"  @moduledoc " + descJSONStr,
		"",
		"  def hello, do: :world",
		"end",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(target, "lib", appName+".ex"), []byte(libFile), 0o644); err != nil {
		return err
	}

	type elixirScripts struct {
		Dev  string `json:"dev"`
		Test string `json:"test"`
	}
	type elixirPkg struct {
		Name        string        `json:"name"`
		Private     bool          `json:"private"`
		Version     string        `json:"version"`
		Description string        `json:"description"`
		Scripts     elixirScripts `json:"scripts"`
	}
	pkg := elixirPkg{
		Name:        slug,
		Private:     true,
		Version:     "0.1.0",
		Description: description,
		Scripts: elixirScripts{
			Dev:  "mix run --no-halt",
			Test: "mix test",
		},
	}
	pkgBytes, err := json.MarshalIndent(pkg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(target, "package.json"), append(pkgBytes, '\n'), 0o644)
}

func wscreateWriteNative(target, slug, description string) error {
	descJSON, err := json.Marshal(description)
	if err != nil {
		return err
	}
	cargo := strings.Join([]string{
		"[package]",
		`name = "` + slug + `"`,
		`version = "0.1.0"`,
		`edition = "2021"`,
		"description = " + string(descJSON),
		"",
		"[dependencies]",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(target, "Cargo.toml"), []byte(cargo), 0o644); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Join(target, "src"), 0o755); err != nil {
		return err
	}
	mainRs := "fn main() {\n    println!(\"Hello from " + slug + "!\");\n}\n"
	if err := os.WriteFile(filepath.Join(target, "src", "main.rs"), []byte(mainRs), 0o644); err != nil {
		return err
	}

	type nativeScripts struct {
		Build string `json:"build"`
		Test  string `json:"test"`
	}
	type nativePkg struct {
		Name        string        `json:"name"`
		Private     bool          `json:"private"`
		Version     string        `json:"version"`
		Description string        `json:"description"`
		Scripts     nativeScripts `json:"scripts"`
	}
	pkg := nativePkg{
		Name:        slug,
		Private:     true,
		Version:     "0.1.0",
		Description: description,
		Scripts: nativeScripts{
			Build: "cargo build --release",
			Test:  "cargo test",
		},
	}
	pkgBytes, err := json.MarshalIndent(pkg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(target, "package.json"), append(pkgBytes, '\n'), 0o644)
}
