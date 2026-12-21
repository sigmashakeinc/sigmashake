package toolchain

import (
	"context"

	"github.com/sigmashakeinc/ssg-go/internal/svcunit"
)

const (
	orgURL     = "github.com/sigmashakeinc/"
	rawBase    = "https://raw.githubusercontent.com/sigmashakeinc/"
	psPrefix   = "powershell -NoProfile -ExecutionPolicy ByPass -Command "
	bunInstall = "https://bun.sh/install"
)

func quoteJoin(argv []string) string { return svcunit.QuoteJoin(argv) }

func cmdAct(argv ...string) Action {
	return Action{Show: quoteJoin(argv), Argv: argv, Requires: []string{argv[0]}}
}

func shAct(script string, requires ...string) Action {
	return Action{Show: script, Argv: []string{"sh", "-c", script}, Requires: requires}
}

func psAct(script string) Action {
	return Action{
		Show: psPrefix + `"` + script + `"`,
		Argv: []string{"powershell", "-NoProfile", "-ExecutionPolicy", "ByPass", "-Command", script},
	}
}

func wingetAct(id string) Action {
	return cmdAct("winget", "install", "-e", "--id", id, "--accept-package-agreements", "--accept-source-agreements")
}

func goInstallAct(pkg string) Action {
	return cmdAct("go", "install", pkg+"@latest")
}

func repoOf(id string) string {
	if id == "wt" {
		return "worktrunk"
	}
	return id
}

func (e *Env) installerAct(id string) Action {
	repo := repoOf(id)
	if e.isWindows() {
		return psAct("irm " + rawBase + repo + "/main/install.ps1 | iex")
	}
	return shAct("curl -fsSL "+rawBase+repo+"/main/install.sh | sh", "curl")
}

type strategiesFn func(e *Env, ctx context.Context, t Tool) ([]Action, string)

var strategiesTable = map[string]strategiesFn{
	"git":          (*Env).strategiesGit,
	"bun":          (*Env).strategiesBun,
	"go":           (*Env).strategiesGo,
	"node":         (*Env).strategiesNode,
	"uv":           (*Env).strategiesUV,
	"graphify":     (*Env).strategiesGraphify,
	"stk":          (*Env).strategiesInstaller,
	"headroom":     (*Env).strategiesInstaller,
	"wt":           (*Env).strategiesWT,
	"tokens":       (*Env).strategiesInstallerOnly,
	"agent-os":     (*Env).strategiesInstallerOnly,
	"messageboard": (*Env).strategiesBunGlobal,
	"mailbox":      (*Env).strategiesBunGlobal,
}

func (e *Env) strategies(ctx context.Context, t Tool) ([]Action, string) {
	if fn, ok := strategiesTable[t.ID]; ok {
		return fn(e, ctx, t)
	}
	return nil, ""
}

func (e *Env) strategiesGit(_ context.Context, _ Tool) ([]Action, string) {
	switch {
	case e.isWindows():
		return []Action{wingetAct("Git.Git")}, "install Git from https://git-scm.com/download/win"
	case e.GOOS == "darwin":
		return []Action{cmdAct("brew", "install", "git")}, "xcode-select --install"
	}
	return nil, e.distroInstall("git")
}

func (e *Env) strategiesBun(_ context.Context, _ Tool) ([]Action, string) {
	switch {
	case e.isWindows():
		return []Action{psAct("irm " + bunInstall + ".ps1 | iex"), wingetAct("Oven-sh.Bun")}, ""
	case e.GOOS == "darwin":
		return []Action{
			cmdAct("brew", "install", "oven-sh/bun/bun"),
			shAct("curl -fsSL "+bunInstall+" | bash", "curl"),
		}, ""
	}
	return []Action{shAct("curl -fsSL "+bunInstall+" | bash", "curl", "unzip")}, ""
}

func (e *Env) strategiesGo(ctx context.Context, _ Tool) ([]Action, string) {
	switch {
	case e.isWindows():
		return []Action{wingetAct("GoLang.Go")}, "install Go from https://go.dev/dl/"
	case e.GOOS == "darwin":
		return []Action{cmdAct("brew", "install", "go")}, "install Go from https://go.dev/dl/"
	}
	return e.tarballStrategy(ctx, "go")
}

func (e *Env) strategiesNode(ctx context.Context, _ Tool) ([]Action, string) {
	switch {
	case e.isWindows():
		return []Action{wingetAct("OpenJS.NodeJS.LTS")}, "install Node.js 24 LTS from https://nodejs.org/en/download"
	case e.GOOS == "darwin":
		return []Action{cmdAct("brew", "install", "node@24")},
			"install Node.js 24 LTS from https://nodejs.org/en/download"
	}
	return e.tarballStrategy(ctx, "node")
}

func (e *Env) strategiesUV(_ context.Context, _ Tool) ([]Action, string) {
	if e.isWindows() {
		return []Action{psAct("irm https://astral.sh/uv/install.ps1 | iex")}, ""
	}
	return []Action{shAct("curl -LsSf https://astral.sh/uv/install.sh | sh", "curl")}, ""
}

func (e *Env) strategiesGraphify(_ context.Context, _ Tool) ([]Action, string) {
	return []Action{cmdAct("uv", "tool", "install", "--force", "graphifyy=="+GraphifyPin)}, ""
}

func (e *Env) strategiesInstaller(_ context.Context, t Tool) ([]Action, string) {
	return []Action{e.installerAct(t.ID), goInstallAct(orgURL + t.ID)}, ""
}

func (e *Env) strategiesWT(_ context.Context, t Tool) ([]Action, string) {
	return []Action{e.installerAct(t.ID), goInstallAct(orgURL + "worktrunk/cmd/wt")}, ""
}

func (e *Env) strategiesInstallerOnly(_ context.Context, t Tool) ([]Action, string) {
	return []Action{e.installerAct(t.ID)}, ""
}

func (e *Env) strategiesBunGlobal(_ context.Context, t Tool) ([]Action, string) {
	return []Action{cmdAct("bun", "install", "-g", "github:sigmashakeinc/"+t.ID)}, ""
}
