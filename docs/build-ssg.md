# Build ssg from source

This page gives the commands that build, check and run `ssg` from a clean clone.
Each command was run in a tree that holds only the files of the ssg manifest.
Run each command from the repository root unless the step gives a directory.

## Prerequisites

| Tool | Version used | Note |
|---|---|---|
| Go | 1.26.11 | `sigmashake-gov/go/go.mod` pins this toolchain. Go 1.21 or later downloads it automatically. |
| Bun | 1.4.4 | The minimum is 1.3.11. Bun installs the packages and runs the SPA build. |
| Node.js | 22 | The `postinstall` step of `bun install` runs one Node.js script. |
| bash | 5 | The embed scripts are bash scripts. |

The build needs no C compiler. The Go module uses a pure-Go SQLite driver.
The first Go build downloads the Go modules from the Go module proxy.

## Directory layout

Keep the directories at the paths that the repository gives them. The build
reads sibling directories with relative paths.

| Path | Purpose |
|---|---|
| `sigmashake-gov/go` | The Go module of the `ssg` CLI, daemon and server. |
| `sigmashake-gov/src/client` | The source of the dashboard SPA. |
| `sigmashake-gov/plugin-terminal` | The source of the terminal plugin. |
| `sigmashake-diskd` | A Go module that the ssg module imports. |
| `sigmashake-design`, `shared` | Styles and shared files that the SPA imports. |
| `sigmashake-agentkit` | The source of the starter pack that `ssg init` writes. |

## Build the binary

The repository holds built copies of the SPA and of the plugins inside the Go
module. Thus one command builds a complete binary.

```bash
cd sigmashake-gov/go
go build -o ssg ./cmd/ssg
./ssg --version
```

Do not add `-tags ssgprivate`. That tag needs files that are not in this
repository. Do not use a local build script of the monorepo: it sets that tag.

## Check the Go code

```bash
cd sigmashake-gov/go
go vet ./...
```

## Rebuild the dashboard SPA

Do these steps only after you change a file in `sigmashake-gov/src/client`,
`sigmashake-design` or `shared`.

```bash
cd sigmashake-gov
bun install --frozen-lockfile
bun run typecheck
bun run build:client
bash go/scripts/embed-spa.sh
cd go
go build -o ssg ./cmd/ssg
```

`bun run build:client` writes the SPA to `sigmashake-gov/public`.
`embed-spa.sh` copies it to `go/internal/server/spa`. The Go build then embeds it.

## Rebuild the terminal plugin

Do these steps only after you change the terminal plugin or a file that it imports.

```bash
cd sigmashake-gov
bun install --frozen-lockfile
bun run build:plugin:terminal
bash go/scripts/embed-terminal-plugin.sh
cd go
go build -o ssg ./cmd/ssg
```

## Update the starter pack

Do these steps only after you change `sigmashake-agentkit/catalog.json` or a
file in `sigmashake-agentkit/starter`.

```bash
bash sigmashake-agentkit/scripts/embed-agentkit.sh
bash sigmashake-agentkit/scripts/embed-agentkit.sh --check
```

The first command copies the starter pack into the Go module. The second
command exits with 0 when the copy is correct.

## Check the build

This snapshot holds no Go test files and no TypeScript test files. The build
and the typecheck are the checks. Run the Go vet check of the section above and
this typecheck:

```bash
cd sigmashake-gov
bun install --frozen-lockfile
bun run typecheck
```

## Run ssg

```bash
cd sigmashake-gov/go
./ssg --help
./ssg man
./ssg init --dry-run --accept-terms
```

`ssg man` prints the rule syntax. `ssg init --dry-run` prints the plan and
writes no file. To start the dashboard, run `./ssg serve`. The dashboard
listens on `http://127.0.0.1:5599`.

To put the binary on your `PATH`, copy it:

```bash
install -m 0755 sigmashake-gov/go/ssg "$HOME/.local/bin/ssg"
```

## Build for a different operating system

The Go build needs no C compiler, so a cross build needs only two variables.

```bash
cd sigmashake-gov/go
GOOS=darwin GOARCH=arm64 go build -o ssg-darwin-arm64 ./cmd/ssg
GOOS=windows GOARCH=amd64 go build -o ssg.exe ./cmd/ssg
```
