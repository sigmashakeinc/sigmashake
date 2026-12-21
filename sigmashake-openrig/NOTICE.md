# Notice

sigmashake-openrig is based on the design and behavior of OpenRig.

- Upstream project: https://github.com/mvschwarz/openrig
- Upstream copyright: Copyright 2026 Mike Schwarz
- Upstream license: Apache License, Version 2.0. The full text is in `LICENSE-APACHE` in this directory. It is also at https://www.apache.org/licenses/LICENSE-2.0.

## What this project changes

This project is a rewrite. It is not a copy of the upstream source. The upstream code is TypeScript on Node. This project has these parts:

- A daemon in Go (`cmd/openrigd`, `internal/`) with only the standard library.
- A command-line tool and a plugin page in TypeScript for Bun (`src/`, `public/`).

The changes from upstream:

- Claude Code is the only agent runtime. The other runtimes of upstream are not supported.
- A seat is a governed SS Terminal session on the local SSG server. Upstream uses tmux panes. This project does not use tmux.
- The rig queue is a local mailbox swarm. Upstream keeps its queue in its own SQLite database.
- State is a JSON file with atomic writes in `~/.sigmashake/openrig/`. Upstream uses SQLite.
- The daemon listens on 127.0.0.1:7957. Upstream listens on port 7433.
- The user interface is a read-only SSG plugin page. Upstream has its own web interface, a TUI, and an MCP server. This project has none of these.
- A rig launch adds a claim on the SigmaShake message board and gives each seat a brief with the decision ladder of the monorepo.

This project does not include the optional upstream features, for example bundles, missions, and the human gateway. A member with `host:` runs on the SigmaShake mesh. That is not an upstream feature.

These upstream commands and features are not ported: chatroom; queue update, resolve and show; `--priority` and `--wake-after`; seat launch, stop and status; a standalone snapshot.

## License terms

The Apache License, Version 2.0 applies to every part of upstream that this project reuses or adapts. `LICENSE-APACHE` and this notice stay with the project.
