# ssg-go — the Go rewrite of the ssg shell

Go replacement for the Bun/TypeScript `ssg` CLI + eval daemon + dashboard server.
Evaluation runs **in-process** via the pure-Go `goengine` + `nfaregex` packages —
the native Rust/Zig sidecar (`ssg-eval-server`, `libssg_eval`) and its `native/`
directory have been removed. Audit logging is also in-process on a pure-Go
`modernc.org/sqlite` store.

## Why

- **Off Bun**, onto a stable toolchain we control (Go's 1.x compatibility promise).
- **No Rust/Zig** — the native sidecar is removed; eval is pure-Go in-process.
- **Trivial cross-compilation**: one Linux host builds all 5 targets in seconds,
  letting us drop the Mac/Windows builder peers for the CLI lane.
- **Faster cold start** (~10 ms vs Bun's ~1 s on macOS) — a big win on the hook path.
- **All 8 distribution channels are binary-first**, so the language swap is
  transparent to PyPI / npm / brew / winget / apt / flatpak / Docker / R2.

## Layout

```
cmd/ssg/            entry point (thin)
internal/
  cli/              cobra command tree (root + one file per subsystem)
  config/           SIGMASHAKE_HOME, env, paths, rules dir resolution
  db/               modernc.org/sqlite (pure-Go) — schema, audit, rules, cost-ledger
  engine/           shared types (RuleMeta, AuditEntry) used by daemon + serialize
  daemon/           unix-socket eval daemon (wire-compatible with the Zig hook)
  hook/             fast PreToolUse hook (Go binary; replaces the JS fallback)
  server/           dashboard HTTP server (serves ../public + JSON API)
docs/specs/         http-routes and jev-assist specs
docs/specs/archive/ historical TS-era porting specs (describe the removed TS tree)
MIGRATION.md        the team work-list + port status
```

## Eval path (zero-cgo)

`hook → unix socket → daemon → goengine (in-process) → decision`, with audit rows
written via `modernc.org/sqlite` (pure Go, no cgo). The Go binary is fully static
and cross-compilable; no Rust or Zig artifacts are required.

## Build discipline (heavy-job rules — non-negotiable)

Power (updated 2026-10-21): the old PSU hard-reset this box on CPU+GPU co-spikes (history, resolved). The new 750 W PSU (2026-10-19) fixed it. The power cap and the power gate are not a safety issue any more. The operator owns the caps. **Never run heavy builds during a live stream or alongside GPU inference**, and never run multiple compiles concurrently. `go get` (download-only) is always safe. Heavy steps — first `modernc.org/sqlite` build, `go install wails`, `go build ./...`, `go test ./...`
— run **serially**, on an idle box, after checking that nothing is streaming (`ss -tn | grep :1935`, `systemctl --user is-active super-saiyan-vfx-face`).
