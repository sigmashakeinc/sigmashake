# Bun → Go + Wails migration — team work-list

Shared tracker for the agent team porting the `ssg` shell (and SigmaShake Desktop)
off Bun/Electrobun.

> **Update 2026-10-24 (rd1009 X90-gov legacy):** the Bun runtime is retired. The gov TS
> files under `src/` (other than `src/client/`) are deleted. In this tracker, `src/...`
> paths in the "Replaces (Bun)" columns and in the notes name those deleted files. They
> are provenance only. The Go code in `go/` is the only source of truth. See
> `../docs/decommission-bun-runtime.md`.

> **CURRENT STATE (2026-06-04): the CLI runtime cutover is LIVE in production on all five
> platforms.** `npm i -g @sigmashake/ssg` (coordinator 0.29.145) resolves a **Go** binary on
> every platform: linux-x64/arm64 @ 0.29.145, win32-x64 @ 0.29.143, darwin-x64/arm64 @ 0.29.143.
> The `.rules` DSL parser is ported (`internal/rules/`, 279/279 governance-identical to Bun),
> the dashboard SPA is embedded, and `eval-dry-run` returns real verdicts. As of this date
> The release build script **defaults to the Go build** (`SSG_CLI_RUNTIME=go`; `=bun` was the escape
> hatch and is now retired: the script exits non-zero) so a vanilla publish can no longer silently fall back to Bun.
> **Known regression to clean up:** the in-flight 0.29.146 win32 publish ran the default-Bun
> path (before the default flip) and stranded a **Bun** `@sigmashake/ssg-win32-x64@0.29.146` on
> npm. The coordinator is still 0.29.145 (Go win32 0.29.143), so no user is regressed — but the
> coordinator MUST NOT promote to 0.29.146 with that Bun win32; re-roll win32 as Go at 0.29.147
> first (needs a Go toolchain on the Windows publish host, or a Linux cross-compile of the win32
> target). The P-table below predates the cutover and is kept for the per-package history.

## Ground rules (every agent, every time)

1. **Keep the engine.** Do not touch `../native/` (Zig) or the Rust sidecars. We
   wrap them; we don't rewrite them. No new Rust.
2. Agents **write code only — never run `go build`, `go test`, `go vet`, `go install`, cargo, or zig.** The main agent runs builds **serially, on an idle box**. `go get` (download-only) is fine.
3. **The Go code is the authority.** The specs in `docs/specs/archive/*.md` are historical TS-era references extracted from the TS
   source before its removal; they are not current behavior. Where the Go code is silent, read the archived spec and record the ambiguity.
4. **Wire compatibility.** The Go daemon must speak the existing `evald.sock`
   protocol so the current Zig hook keeps working during the transition.
5. **No legal-entity claims, never rewrite the `sigmashakeinc/` org slug.**

## Status legend

`TODO` · `SPEC` (spec extracted) · `WIP` · `CODE` (written, unbuilt) ·
`BUILT` (compiles) · `TESTED` · `DONE` (parity verified)

## Phases

| Phase | What | Status |
| --- | --- | --- |
| P0 | Spec extraction + module scaffold + ADR + this tracker | DONE |
| P1 | Vertical slice: `ssg hook eval` end-to-end (de-risk cgo-free eval + modernc) | **NEARLY DONE** — foundation BUILT+TESTED, #12 serializer DONE + real gating proven vs the live sidecar; remaining: `ssg hook eval` CLI E2E + latency benchmark |
| P2 | CLI + daemon command-surface breadth (91 top-level cmds, counted 2026-10-20) + internal/server (399 route patterns, counted 2026-10-20) | **IN PROGRESS (2026-06-02)** — see note below |
| P3 | Desktop → Wails (host, RPC, tray, updater, signing) | WIP — internal/server now BUILT+TESTED (#8 unblocked) |

### ✅ P2 milestone (2026-06-02) — Round 1 CLI + server waves integrated, build+test GREEN

Driven by a parallel agent team (one agent per subsystem, code-only — the main agent ran every build/test serially + bounded + caps-verified, per ground rule #2).

- **CLI Round 1 — BUILT+TESTED, wired into `root.go`.** 32 new top-level commands + 7 `hook` lifecycle subcommands: `init`, `setup`, `install`, `uninstall`, `eval`, `check`, `serve`, `dashboard`, `watch`, `auth`, `hub` (+children), `probe` (+9 children), `mode`/`on`/`off`/`soft`/`audit-mode`, `banner`, `update`, `channel`, `autostart`; `hook {post-eval,health,session-start,session-end,stop,subagent-stop,pre-compact}`. `ssg --help` now lists **60** top-level commands (was ~13) after Round 2.
- **internal/server waves 2-6 — BUILT+TESTED, wired into `registerRoutes()`.** 7 handler groups (`approvals`, `eval_mode`, `rules`, `audit`, `stats`, `hub_plugins`, `misc`) covering the routes listed in the route count below. Added the `Store`/deps scaffolding (`internal/server/store.go` + `Router.db`/`Router.store`, DB injected by `New()`); `registerRoutes` assembles all groups with **zero duplicate-pattern panics** (server tests green). At that time the 38 `/api/json/workspace/*` routes were deferred. As of 2026-10-20, all 48 are registered (see the route count below).
- **Merge-aware hook-wiring fix** (`internal/config/hookwiring.go` + tests): ports `src/shared/project-root.ts` `checkHookWiring`/`findProjectRoot` (global ∪ project ∪ project-local, boundary-regex + JSONC-tolerant). Fixes the false "run ssg init" / `hook health` exit-2 prompt-block from monorepo subdirs (e.g. `sigmashake-gov/go`) whose nearest `.claude/settings.json` is a hooks-less stub. `status.go` + the Go `hook health` command both route through it.
- **Verification:** `go build ./...` exit 0; `go test ./...` GREEN across all 10 packages (cmd/ssg, cli, config, daemon, db, engine, hook, serialize, server, wire).
- **CLI Round 2 — BUILT+TESTED, wired into `root.go`.** 24 more top-level cmds: `audit`/`blocked`/`cost`, `exceptions`, `workflow`, `plugins`, `keys`, `policy`, `debug`, `fleet`, `insights`/`memory`/`productivity`, `admin`/`certify`/`doctor`/`export`/`import`/`metrics`/`profile`/`support`/`sync`/`trust`/`tune` (each with their subcommands). Plus the pre-existing `rule`/`dedupe`/`coverage` finally wired via `registerRulesExt`. `go build ./...` + `go test ./...` GREEN; 60 top-level commands, no duplicate-command collisions.
- **`ssg mcp-server` (core) + codex / codex-desktop adapter installs — BUILT+TESTED (2026-06-11).** `internal/cli/mcp_server.go` ports the MCP stdio server's core surface (`ssg_evaluate` in-process via goengine, `ssg_check`, `ssg_status`, `ssg_blocked` via audit-DB query; fleet/onboarding/coder groups still Bun-only and honestly NOT advertised in tools/list). `internal/cli/init_codex.go` ports `CodexAdapter`/`CodexDesktopAdapter` installs: `~/.codex/config.toml` `[mcp_servers.ssg-governance]` upsert, legacy `[[hooks]]` heal, portable project `.codex/mcp.json`, and (CLI only) the `~/.sigmashake/hooks/bin/bash` shell wrapper (sed escape line byte-identical to the TS template). `ssg init --client=codex|codex-desktop` now wires governance on the Go build (previously warn+no-op; the not-yet-wired warning now lists claude-code, codex, codex-desktop). Uninstall additionally strips the legacy hook block + the project mcp.json entry. Verified end-to-end against the sigmashake-e2e codex/codex-desktop suites via `SSG_E2E_BINARY=<go binary>` (MCP roundtrip returns `decision: block` on destructive shell calls).
- **Adversarial parity review + repair — DONE (8-agent review → 8-agent repair).** Review found 44 findings (1 critical, 11 high) comparing Go vs Bun on the cutover-critical paths; the repair round applied the file-localized fixes in-place (`go build ./...` + `go test ./...` still GREEN across all 10 pkgs). Fixed: `init` claude-code detection now also `LookPath("claude")` (was env-var-only → governance could silently fail to wire); Windows hook-command quoting (`%q` doubled backslashes → broken hook on Windows); `ssg eval` now applies governance mode off/audit/soft (was delegating mode-blind to the sidecar); autopilot always-allow/deny now writes VALID `.rules` DSL (was inert + falsely reported "saved"); `auth` machine-fingerprint hashes Node-form platform/arch (win32/x64 — matches accounts/hub); hub manifest `canonicalJSON` uses `SetEscapeHTML(false)` (signature-verify parity); hub-pull default dir = cwd `.sigmashake/rules`; SessionStart ambient-knowledge digest matches `ambient-knowledge.ts`; audit `client` column SSG_CLIENT-only.
- **Remaining for production parity (deferred — each needs new shared infra/feature; scoped for the next phase):** (1) wire a real evaluator into the server so `eval-dry-run` / Simulator / `gov_eval_dry_run` MCP return real verdicts (mirror `daemon.Run()`'s `BuildWire → EvalClient.LoadRules`); (2) CLI auth gate (`requireAuth` PersistentPreRunE + `AUTH_EXEMPT_COMMANDS`) — behavior-gating, add deliberately; (3) a real `.rules` parser in a shared `internal/` pkg (rule-sync + the DB-less file-fallback currently write `Groups:"[]"` → inert conditions); (4) eval counter (there is no daily cap, no plan layer and no license: ssg is free and open source); (5) SIEM sink forwarder (`audit-sinks/test` returns 501); (6) cross-OS hook-command self-heal on SessionStart (needs Go `adapters/core` `patchSettingsFile`); (7) dashboard-SPA embed (`bun run build:client` → embed.FS so `serve` stops serving the placeholder); (8) `rules_evaluated` count threaded sidecar→wire→audit; (9) unit/integration tests for the new command + handler code (agents wrote code only); (10) native custom-field Rust sidecar rebuild [idle box only — `cargo` won't run while streaming]; (11) workspace routes: all 48 `/api/json/workspace/*` patterns are registered as of 2026-10-20 (not 38 deferred). this count does not check per-handler parity; (12) git-root fast-path in `config.walkUpFor` + typed `config.ChannelPath()`/`ServePidPath()` dev-runtime branches + `Execute()` update-check startup hooks.

## Foundation packages (P1 — gate everything else)

| Package | Replaces (Bun) | Status | Notes |
| --- | --- | --- | --- |
| `internal/config` | src/engine/config.ts | **TESTED** | home/paths/env, workspace hash, socket resolution, fail-closed, client detect, ask_mode |
| `internal/wire` | src/engine/types.ts | **TESTED** | daemon request/EvalResult, Claude-Code→native normalize, decision→exit-code |
| `internal/hook` | native/src/hook.zig + JS fallback | **TESTED** | fast PreToolUse path; exit 0/2/ask; bootstrap bypass; fail-open/closed; unix autostart (win TODO) |
| `internal/db` | src/engine/db.ts (bun:sqlite) | **TESTED** | modernc.org/sqlite; base schema + 28 migrations + audit hot-path + 3-tier rotation |
| `internal/engine` | src/engine/ffi-client.ts + native.ts | **TESTED** | NDJSON clients for ssg-eval-server + ssg-audit-server (zero-cgo); single-writer goroutine; **LoadRules wired to serialize (#12)** |
| `internal/serialize` | src/engine/native.ts `serializeRulesForSidecar` | **DONE** | pure-Go `wire_bytes` serializer (#12). **Byte-IDENTICAL** to the Bun producer (verified) — see note below |
| `internal/daemon` | src/commands/daemon.ts | **TESTED** | evald.sock server: stale-takeover, pidfile, legacy symlink, drain pending-audit, __cmd metrics; **now loads rules on startup via `serialize.BuildWire` → `eval.LoadRules` (real gating, not fall-through)** |
| `internal/server` | src/commands/serve.ts | **WAVE1 BUILT+TESTED** | foundation done (#8; 399 route patterns registered as of 2026-10-20): Server+Start/Shutdown, auth middleware (constant-time token, DNS-rebind/CSRF/CSP/CORS), /healthz·/readyz·/api/health, SPA static via embed.FS (dashboard-bundle embed seam = TODO), SSE hub /api/events(+/stats). Waves 2-6 BUILT+TESTED (wired in `registerRoutes()`). Hard dep for the Wails desktop cutover |

### ✅ Architecture note: `wire_bytes` rule serialization (task #12 — DONE)

Pursued **(A)**: reimplemented the Zig→sidecar rule serializer in pure Go (`internal/serialize`), keeping the eval path fully zero-cgo. **Verified three ways (2026-06-02):**
1. Golden-vector unit test (hand-computed bytes) — green.
2. **Byte-for-byte identical** to the production Bun `serializeRulesForSidecar()` output for a 10-rule fixture spanning every builtin field, custom field (`0xFE`), all of CONTAINS/STARTS_WITH/GLOB/EQUALS, OR-groups, AND-groups, and a full priority spread (`omitIds=true`, len=372, strTableStart=283).
3. Differential test driving the **real `ssg-eval-server` + `libssg_eval.so`**: the native engine accepts the Go bytes and returns the correct decision/matched_pattern for every builtin-field case (`go test -tags sidecar ./internal/serialize/...`, `SSG_EVAL_SERVER_BIN=<platform-pkg bin>`).

Wired into `daemon.Run()`: on startup `ListRules → BuildWire → eval.LoadRules` (errors degrade to fall-through, never crash). **The Go daemon now actually governs.**

> ⚠ **Native-engine custom-field bug — FIX APPLIED (2026-06-02), rebuild-verify PENDING.** The `ssg-eval-server` (sidecar/Go eval path) segfaulted (exit 139) on any custom-field (`input.X`, `0xFE`) condition. **Root cause (confirmed):** `native/rust-sidecar/src/native.rs` `FnEvaluateBuf` FFI type declared 12 params but the Zig `ssg_evaluate_buf` export has 14 (`kv_off`,`kv_len`) → Zig read garbage → OOB slice. Fix in `eval.rs`+`native.rs`: 14-param FFI decl + `build_kv_region` (mirrors `native.ts encodeKvRegion`) + `offset += content_len` + pass kv_off/kv_len; adversarially reviewed (core correct; overflow→FallThrough blocker fixed). Affects only the sidecar path; the live Bun in-process FFI was always correct (14-arg). **Rebuild + differential re-verify deferred** — `cargo rustc` refused while the box is VFX/streaming-hot; run when idle (see memory `project-go-wails-migration`). `rule_id` empty under `omitIds=true` (matches Bun); audit attribution by index is a follow-up if needed.

## Command surface (P2)

Spec inventory (serializer-wave map, `docs/specs/archive/cli-surface.md`, 2026-06-02; not a source count): **148
command entries across 17 subsystems** (eval 10, rules 22, diagnostics 19, hub 14,
workflow 12, exceptions 9, probe 9, daemon 7, plugins 7, init 6, auth 6, policy 6,
debug 6, audit 5, keys 5, fleet 3, update 2). 2 done (`hook eval`, `daemon
run/status/stop`), 1 partial, **145 todo** (spec-snapshot arithmetic, not re-measured).
One agent per subsystem per wave; the main agent builds serially between waves.

**Source command count (measured 2026-10-20, read-only):** **91 top-level commands** =
88 live `root.AddCommand(` calls in `sigmashake-gov/go/internal/cli/root.go` + 3 live
`root.AddCommand(` calls in `sigmashake-gov/go/internal/cli/rules_ext.go` (lines 6-8). Command, run from the monorepo root:
`rg -n --glob '!*_test.go' 'AddCommand\(' sigmashake-gov/go/internal/cli/root.go sigmashake-gov/go/internal/cli/rules_ext.go | rg -v ':\s*//' | wc -l` → 91.
All non-test files under `go/internal/cli` have 168 live `AddCommand(` calls.
Of these, 91 are root-level and 77 are nested under a parent command.
The done/partial/todo split above is still the spec snapshot.
It is not a source count.

**6-wave plan (dependency-ordered):**

| Wave | Theme | Commands (subset) | Deps |
| --- | --- | --- | --- |
| 1 | Foundation CLI skeleton | lint, format, new, man, recall, list, status, flight, completion, whatchanged, posture card | config only (no daemon/auth) |
| 2 | Eval + hook lifecycle | hook {post-eval,health,session-start,pre-compact,session-end,stop,subagent-stop}, eval, check, test-rule, probe {hook,state,cwd,stat,check,impact,health,render,desktop} | eval-sidecar+db (done) |
| 3 | Rules + init + daemon ext | init, setup, install/uninstall, rule (all), rule sync, dedupe, coverage, mode+aliases, banner, daemon --detach, watch, autostart, dashboard, channel, update | db, config |
| 4 | Audit + exceptions + cost | audit, blocked, cost, audit-sync/forward, exceptions (all), workflow (all), productivity, memory, insights, debug (all) | db (+auth for sync/forward) |
| 5 | Auth + hub + keys + net | auth (login/status/logout/refresh), hub (all), push, sync, publish, orgs, keys, plugins, export/import, fleet, agent toggle, admin, trust | network, auth |
| 6 | Server + policy + enterprise | **serve (=#8)**, policy (all), certify, mcp-server, support, autopilot, usage, metrics, profile, telemetry, doctor, tune | daemon, db, network, #8 |

### internal/server (#8) — `ssg serve` HTTP + JSON API

Spec inventory (2026-06-02, from `docs/specs/archive/daemon-protocol.md` + serve.ts; not a code count): **163 distinct
routes across 17 subsystems** (workspace 38, rules 29, metrics 15, eval 15, audit 14,
plugins 12, hub 11, approvals 9, profile 9, sessions 6, adapters 6, internal 4,
health 3, dashboard 3, workflows 3, sse 2, support 2). Status as of 2026-10-20: waves 1-6
are built and wired. The package exists: 283 non-test `.go` files in `internal/server` (2026-10-20).
Command: `find sigmashake-gov/go/internal/server -maxdepth 1 -name '*.go' ! -name '*_test.go' | wc -l` (run from the monorepo root).
The "all todo" status is the 2026-06-02 spec snapshot.
**Hard dependency for the Wails desktop cutover (#10)** — the WebView points
at this server. 6-wave plan: (1) health + dashboard-static + SSE + auth middleware
(constant-time token, DNS-rebind guard, CSRF, CSP, trusted-editor CORS) — gates all;
(2) approvals/pending long-poll + eval-mode + internal-notify (hot ask-mode path);
(3) rules CRUD + audit (DB-heavy, shared file-watcher); (4) metrics + sessions +
graph + projects + blocked; (5) hub/profile/plugins/adapters; (6) workspace (38 in
this inventory) + workflows + support.

**Route count from code (measured 2026-10-20, read-only).** Source: non-test Go files in `sigmashake-gov/go/internal/server`.
Run from the monorepo root (the directory that contains `sigmashake-gov/`). The first line of the block
changes into `sigmashake-gov/go/internal/server`; every `.` path below is relative to that directory.
The counts come from `mux.HandleFunc(` call sites plus two non-literal registrations (see bullets).

```sh
cd sigmashake-gov/go/internal/server
rg -n --glob '!*_test.go' 'mux\.HandleFunc\(\s*"' . | rg -v '^\S+:\d+:\s*//' | wc -l   # 378 lines = 361 literal + 17 built-path
rg -c --glob '!*_test.go' 'HandleFunc\("[A-Z]+ "\+' . | awk -F: '{s+=$2} END {print s}'  # 17 built-path call sites
rg -o --no-filename --glob '!*_test.go' '"[A-Z]+ /api/json/workspace[^"]*"' . | sort -u | wc -l   # 48 workspace
rg -n --glob '!*_test.go' 'r\.gatedHandle\(' . | rg -v ':\s*//' | wc -l   # 1 (handlers_dictate.go:30)
```

- 361 call sites use a literal pattern.
  That is the 378 lines from the first command, minus the 17 built-path lines.
- All 361 literal patterns are unique. The extracted pattern list has no duplicates.
- 17 call sites build the pattern from a base path. They expand to 32 patterns.
  `registerGuardGroup` runs twice (`/api/config-guard`, `/api/memory-guard`), so its
  15 call sites give 30. `agentworld_talk.go` and `agentworld_voice.go` add 2.
- The mailbox proxy loop in `mono_mailbox.go` (lines 94-97) adds 5 patterns, one per method.
  It is one call site with a non-literal pattern, so the first command does not count it.
- `r.gatedHandle` (`handlers_dictate.go:30`) registers 1 pattern through a wrapper, not `mux.HandleFunc("`, so the first command does not count it.
- Total: 361 + 32 + 5 + 1 = **399 route patterns** (2026-10-20).
- `/api/json/workspace/*`: **48 patterns**, all literal. The `handlers_workspace*.go`
  files contain no `StatusNotImplemented` or `501` return.

## Desktop (P3)

All under `sigmashake-desktop-linux/` (module `github.com/sigmashakeinc/ssg-desktop`, promoted out of the earlier Electrobun layout):

| Piece | Replaces (Electrobun) | Status | Notes |
| --- | --- | --- | --- |
| Wails app + window | src/bun/index.ts | **CODE** | single window + WindowLoadURL nav; dashboard → http://127.0.0.1:<port>; true multi-window = TODO (Wails v3) |
| RPC bound methods | src/bun/rpc-types.ts | **CODE** | 18 methods on *App (4 setup + 14 wizard) |
| Sidecar supervision | src/bun/daemon.ts | **CODE** | spawn/health/restart; Unix Setpgid + Windows Job-object (KILL_ON_JOB_CLOSE) |
| Tray + menus | src/bun/menus.ts | **CODE** | items + Dispatch; macOS app-menu wiring = TODO |
| Updater | src/bun/update-verify.ts | **CODE** | Ed25519 verify + SHA-256 + downgrade refusal + 4h poll; **bsdiff apply + relaunch = TODO** |
| Wizard/splash UI | src/views/* | **CODE** | HTML/CSS reused verbatim; RPC shim → window.go.main.App.* |
| Signing/notarization | scripts/* | TODO | language-agnostic ceremony (mac notarize, Win Authenticode) |

**Open Wails TODOs** (in-source `// TODO:`): bsdiff apply, Windows deep-link + .rules file-assoc registry, macOS dock badge (cgo) + app menu, multi-window, single-instance cmdline guard, MAS Login Item helper, foreground 15-min update poll, GUI-subsystem (ssg-hookw) guard, wyhash bundle identity.

## Linux desktop-first cutover (chosen 2026-06-01)

Replace **only Electrobun on Linux** with the Wails host pointing at the existing
Bun `ssg serve` — the Bun `ssg` daemon/engine is untouched. Mechanics:

- **Build+publish:** `sigmashake-desktop-linux/scripts/build-publish-linux.sh`
  (self-gating; `--publish` uploads release assets to GitHub). Produces `*.tar.gz` + `.sha256` + `desktop-linux-update.json` + `desktop-linux-latest.json`.
- **Existing Electrobun installs migrate by fresh install**, not auto-update
  (bundle/updater formats differ). Cutover options TBD: (a) point the
  GitHub release Linux-desktop link at the wails channel; (b) a final
  Electrobun build whose tray notice directs users to reinstall.
- **Gated steps (idle box only):** `go mod tidy`, `wails build`.
- **v1 Wails TODOs to close first:** full-tarball updater apply (bsdiff stub ok
  to skip on Linux v1), tray wiring, verify daemon supervision of `ssg serve`.

## Hook audit spool (`hook_audit_spool.jsonl`)

The Go hook writes the audit row of a local verdict to `~/.sigmashake/hook_audit_spool.jsonl`
when the database cannot take the row in time (the recovery window is over, or the database is
locked or missing). It is one append of one JSON line, with no lock wait. Run
20261106T1652-5afbe3: F147 (the file), F161-F166 (follow-ups).

- **Who drains it:** only the Go daemon (`internal/daemon/hook_audit_spool.go`). It replays the
  file at its start and every minute, with the same rename protocol as `pending_audit.jsonl`.
  The row of a line has its own id (see Trust boundary), and the replay writes nothing when a
  row with the id of the call exists already, so a database write that ended before the replay
  and the replay make one row.
- **TS escape-hatch daemon and TS hook:** they do not read and do not write this file. A host
  that runs only the TS daemon does not drain the file. The lines stay in the file until a Go
  daemon drains them. They are not lost, and no TS code reads them as fail-open rows.
- **Size cap:** 64 MiB (`auditSpoolMaxBytes`). A file at or over the cap takes no new line. The
  hook writes `ssg: hook audit spool is full (...): the audit row is dropped` to stderr, and the
  row of that call is not recorded. A host with no Go daemon, or with a database that is broken,
  reaches the cap after a long time. The file is plaintext, mode 0600, and its inputs are masked
  (`secretmask`) and cut to the size of the database column.
- **Trust boundary:** the file is in the data directory of the user. A process of the same user
  can append a line to it, so the drain treats every line as input that is not trusted. A line
  can only add a row. The insert is `ON CONFLICT(id) DO NOTHING`, so a line never changes a row
  that exists (no change of a decision, no `daemon-superseded` mark: the hook marks a row with
  its own UPDATE, and that UPDATE matches only the source `daemon`).
  - **Row id (F185):** a line does not take the id of a row that it did not write. The row of a
    line has an id that the drain derives from the id of the line (`hookSpoolRowID`: a
    name-based UUID of version 5). The ids of the writers are random UUIDs of version 4, so a
    forged line that names the id of a row that is not written yet cannot make the INSERT of
    that row fail. When a row with the id of the line exists already, the line adds nothing
    (`AuditEntry.YieldToID`). If the late write of the hook ends after the replay, the call has
    two rows (one `hook-fallback`, one `hook-fallback-spool`), and both are true. The decision
    totals of the dashboard count such a call twice. A late write that skips its insert when the
    spool row exists needs a conditional insert in the database layer and the id function in a
    shared package. That work is not done here (accepted).
    - **Residual:** the id of a line is `fallbackRandomUUID`. It uses `crypto/rand`, which does not
      fail on Go 1.24 and later. If `crypto/rand` did fail, the id would come from the clock, the
      process id and a counter. A process of the same user could then predict the id of a future
      line, append a forged line first, and make the real line add nothing. This cannot be reached
      in practice. It is not closed.
  - **Source (F183):** the drain never gives the source `daemon`, and it never gives
    `hook-fallback`. Every row of the spool has the source `hook-fallback-spool`, whatever the
    line names. The harness probe counts `daemon`, `hook-fallback` and `hook-final`, and it does
    not count `hook-fallback-spool`, so a forged line is not counted. This is the count of
    before HK2.
  - **Input:** a cut input is trusted only in the form of `db.CutAuditInput`, and every input is
    masked again. The form is checked on the masked text, because the mask can make a text
    longer. A text that is too long after the mask is cut like a raw input, so a row never
    holds more than the cap and one marker.
  - **Limit:** a line has no signature. The hook has no key that a process of the same user
    cannot read. The audit trail of the user is as strong as the files that this user can
    write.
- **Line contract:** `id`, `ts`, `tool`, `input`, `inputForm` (`""`, `text` or `cut`: the stored
  column is the text of the string, with no added JSON quotes), `decision`, `ruleId`, `reason`,
  `durationNs`, `client`, `sessionId`, `adapter`, `source`.
- **Marker hash (F182):** the marker of a cut input has the length of the input and 4 bytes of
  the SHA-256 of the masked head. The hash is never of the raw input: the hook masks only the
  kept window, so a secret after the window would enter the hash of the raw input. For a long
  input the marker can differ from the marker of a direct database write, which hashes the whole
  masked text.
- **Seal prefix:** a text of the form `text` or `cut` that starts with `ssgenc1.` is not stored
  as that text (the row keeps the JSON string).

## Hook local fallback: rule sources

Run 20261106T1652-5afbe3, F148. The hook evaluates a call in its own process when the daemon
does not answer (`internal/hook/fallback.go`). Its rules are the database rules (when the
database opens in time) or the rule files only (the recovery window is over, or the open failed).
In both cases the rules go through `rulesync.WithKernelFloorKeepEnforcing` in memory, so the
sealed kernel rows (`ssg_kernel_*`) always apply. The compiled-in kernel text is parsed one time
for the process. Each call still compiles the kernel patterns again in the engine, which costs
about 2 ms more for each call.

A loaded row that reuses a kernel id, is enabled, and has the decision `block` is kept next to
the sealed row under the id plus `~loaded`. The DSL word DENY is stored as `block`, so no rule
from a file is lost. Only the exact name `block` counts: the engine has no `deny` decision, and
it reads every name that it does not know (`deny`, `Block`, ` block`) as allow. Such a row could
outrank the sealed row and hide it, so the floor replaces it. A row with a substitute, a context
or exceptions is kept too: a substitute on a block row still blocks, the engine never reads a
context, and a waiver cannot hide the sealed row. The daemon keeps such a file row in place of the
sealed row (for example a file rule that adds a pattern to `ssg_kernel_fleet_admin`), so the
fallback is at least as strict as the daemon. Every other row that reuses a kernel id and is not
intact (disabled, ASK, LOG, FORCE, or any other decision name) is replaced by the sealed row. A
file rule that reuses a kernel id with ASK or LOG is dropped in the same way, as the daemon
reconcile drops it (`RejectReason`), and the sealed row stands.

Some rules exist only in the database. The path with no database does not see them: human ALLOW
rules, waivers (`exceptions_json`), and rules from `ssg sync` (Edge API) or the fleet bundle. The
rule source of that path stays incomplete, so a strict adapter (`RequireCompleteGovernance`) gets
a degraded verdict and retries through the daemon.

## Spec index

Extracted specs landed in `docs/specs/archive/` (written by the main agent from spec workflow
`wg5q9gq9e`): cli-surface, daemon-protocol, eval-server-protocol, sqlite-schema,
config-and-paths, electrobun-host, updater-and-signing, ffi-abi-and-build.
