# ssg mono templates

This directory holds the files that `ssg mono` writes into a new repo.
The Go package embeds it with `//go:embed all:templates`.
The renderer never copies this README.

## Layout

- `root/**` is the repo skeleton. `ssg mono new` renders it into the new repo.
- `agent/principal-engineer.md.tmpl` is the per-project agent file.
  `ssg mono add` renders it to `.claude/agents/<slug>-principal-engineer.md`.
- `kinds/<kind>/**` is one project kind.
  `ssg mono add` renders it into `<repo>/<slug>/`.
- `kind-shared/**` holds the files that every kind renders. `ssg mono add` renders it
  into `<repo>/<slug>/` together with the files of the kind.
- The kinds are `bun-service`, `go-cli`, `cf-worker`, and `ssg-plugin`.
- The kind `ssg-plugin` is special. `ssg mono add` first calls the
  `ssg plugins init` scaffold. Then it renders `kinds/ssg-plugin/**` into the
  same directory. It never overwrites a file that the scaffold wrote.
- The plugin scaffold writes no `package.json`. The template
  `kinds/ssg-plugin/package.json.tmpl` provides it. The command keeps that file.
  When the file lacks one of the four scripts, the command adds the script.
  A plugin is plain JavaScript, so the scripts are limited:
  - `build` and `dev` both run `ssg plugins build`. `dev` does not watch files.
  - `typecheck` runs `tsc` on `tools/` and `test/`. Then it runs `bun build --no-bundle`
    on `src/app.js`. The second step is a syntax check. It does not check types.

## Gold files

Every kind ships the files that the certification check reads. The check is the
workspace evaluator that `ssg mono check` runs. A new project must reach the
gold level after `bun run verify`.

- `docs/**`, `RUNBOOK.md`, `.security.toml`, and `sbom.spdx.json` are the documents.
  `openapi.yaml` is for the kinds that serve HTTP.
- A file that is the same in all four kinds lives once in `kind-shared/**`.
  Examples are `RUNBOOK.md`, all of `docs/**`, `sbom.spdx.json`, `bunfig.toml`,
  `tools/__slug__-cli.ts`, `tools/__slug__-mcp.ts`, the `.rationale` files,
  the agent file in the project `.claude/agents/` directory, and three files in `test/`.
  `ssg mono add` renders `kind-shared/**` into every kind, also into `ssg-plugin`.
  Each file gets the template data of the kind. A sentence that is true for one kind only
  goes in an `if` block on `.Project.Kind`.
- When a kind has a file with the same path as a shared file, the file of the kind wins.
  Use this for a file that differs between kinds.
- The Go test `TestKindShared_FilesLiveOnce` fails when a kind keeps its own copy
  of a file in its list `sharedKindFiles`. The Go test
  `TestRealTemplates_NoFileDuplicatedAcrossKinds` fails when a file is
  byte-identical in all four kinds under `kinds/**`. Move such a file to `kind-shared/**`.
- The `cf-worker` kind declares no dependency in its `package.json`. The check for
  pinned dependencies looks for a lockfile in the project folder, and a workspace
  has its lockfile at the repo root. `ssg mono add cf-worker` writes `wrangler` and
  `@cloudflare/workers-types` to `devDependencies` of the root `package.json`
  (the table `rootDevDeps` in `kinds.go`). It never replaces a version that the root has.
  The same command adds `esbuild` and `workerd` to `trustedDependencies` of the root
  `package.json` (the table `rootTrusted` in `kinds.go`). The root template starts
  with an empty list, so a repo without a Worker trusts no install script.
- `root/scripts/verify.ts.tmpl` also checks the dev tools of the repo root, such as
  `wrangler`. It writes a root `sbom.spdx.json` and a root `.last-license-audit-result`.
  The root file is the only audit that covers these tools, because no project lists them.
- `test/<kind>/**` holds real tests by kind. Each test checks the behavior of the
  starting code. The kinds `chaos` and `sast` feed the evidence in `.security.toml`.
- `root/scripts/verify.ts.tmpl` runs the checks and writes the `.last-*-result` files.
  It is Bun TypeScript, so it runs on Windows too. Git ignores the result files.
- A document must be true for a new project. Do not write a reviewer name.
  Do not write a result file by hand. The signals that stay open on purpose are
  the last deploy and the sync with `origin/main`.
- The project names `docs/ops/na-<signal>.rationale` and `.last-*-result.rationale`
  say why a check does not apply. Delete such a file when the project changes
  so that the reason is no longer true.

## File names

- Every template file name ends in `.tmpl`.
- The renderer removes `.tmpl` from the name.
- Dotfiles keep their real names. Example: `.gitignore.tmpl` becomes `.gitignore`.
- The text `__slug__` in a path becomes the project slug.
  It can be a whole segment (`cmd/__slug__/main.go.tmpl`) or a part of one (`__slug__.ts.tmpl`).
  The renderer replaces it for kinds only.
- The first path segment `_sigmashake` becomes `.sigmashake` in the output.
  Example: `root/_sigmashake/rules/secrets-guard.rules.tmpl` becomes
  `.sigmashake/rules/secrets-guard.rules` in the new repo.
  The reason: an ssg hook blocks every agent write to a path that contains
  the rules directory of `.sigmashake`. The hook protects live governance rules.
  It also matches template source. So the source tree uses `_sigmashake`.
  The map works for the first segment of a tree only.
  A deeper `_sigmashake` segment keeps its name.
- The first path segment `_claude` becomes `.claude` in the output.
  Example: `root/_claude/settings.json.tmpl` becomes `.claude/settings.json`.
  The public source snapshot carries no `.claude` path, so the source tree uses `_claude`.
  The same first-segment rule applies.
- A file without `.tmpl` is copied as it is. Do not rely on this for text files.
- A rendered file that starts with `#!` gets the executable bit.
- The renderer writes the bytes of the template as they are.
  It does not change line endings.
  A Windows checkout with `autocrlf` can put CRLF in the templates before the build.
  The root skeleton has a `.gitattributes` file with `* text=auto eol=lf`.
  That file controls the line endings that git writes in the new repo.

## Template engine

- The engine is Go `text/template` with the default `{{ }}` delimiters.
- The option `missingkey=error` is on. An unknown field stops the render.
- No custom functions exist.
- The renderer parses and renders every file before it writes anything.
  One bad template in the root skeleton or in a kind stops the command before it writes a file.
  Two cases can leave files on disk:
  - The kind `ssg-plugin` renders its templates after the plugin scaffold is written.
    A bad `ssg-plugin` template leaves the scaffold on disk.
  - An I/O failure while the command writes files leaves the files written before the failure.

## Template data

Root templates get `.Repo`. Kind and agent templates get `.Repo` and `.Project`.

| Field | Meaning | Example |
| --- | --- | --- |
| `.Repo.Name` | Display name of the repo | `Acme Platform` |
| `.Repo.Slug` | Kebab-case directory name | `acme-platform` |
| `.Repo.ModulePrefix` | Go module prefix | `example.com/acme-platform` |
| `.Project.Slug` | Project directory name | `api-gw` |
| `.Project.Name` | Name that the user typed. It equals the slug. | `api-gw` |
| `.Project.Kind` | Kind id | `bun-service` |
| `.Project.Title` | Kind title | `Bun HTTP service` |
| `.Project.Module` | `ModulePrefix` + `/` + `Slug` | `example.com/acme-platform/api-gw` |
| `.Project.Ident` | Slug without characters outside `[a-z0-9]`. It is a valid Go package name. | `apigw` |
| `.Project.EnvPrefix` | Upper snake case of the slug | `API_GW` |
| `.Project.Port` | `bun-service` only: 7100 plus the count of earlier `bun-service` projects. Other kinds: 0. | `7101` |

## Quoting rules

- Put `.Repo.Slug` or `.Project.Slug` inside JSON, TOML, and YAML strings.
  A slug has only `a-z`, `0-9`, and `-`. It needs no escaping.
- The command rejects a repo name with `"`, `\`, a backtick, `<`, `>`, or a control character.
  This keeps `.Repo.Name` safe inside a quoted string.
- The command rejects a module prefix with a character that a Go module path does not allow.

## Files that the command writes itself

Do not add these files to the templates. The command writes them.

- `.sigmashake/mono.json` (written by `ssg mono new`).
- `.claude/skills/**` and `.agents/skills/**`.
  The command copies them from `shared/agent-config/skills/**` in the root skeleton.
  The canonical copy wins when a template also writes the same path.
- `.claude/agents/<slug>-principal-engineer.md` (written by `ssg mono add`).

The root skeleton must contain these files. `ssg mono add` edits them.
When one is missing, the command creates a minimal file.

- `package.json` with `"workspaces"` (array) and `"scripts"` (object).
- `STRUCTURE.md` with a `<structure>` block.
- `shared/agent-config/team-registry.json`.

Every kind must ship a `package.json` with the scripts `test`, `build`, `dev`, and `typecheck`.
`ssg mono add` refuses to continue when one of them is missing.
