# sigmashake-gov CLI Commands

## eval

Evaluate a tool call from stdin JSON.

```bash
echo '{"tool":"Bash","input":{"command":"rm -rf /"}}' | ssg eval
```

**Output:**
```json
{"decision":"block","rule_id":"no-destructive-ops","reason":"Destructive command blocked.","matched_pattern":"command CONTAINS \"rm -rf\""}
```

**Flags:**
- `--verbose` - Log debug info to stderr
- `--ask_timeout=MS` - Override timeout for ASK decisions (default: 60000)
- `--ask_fallback=decision` - Default if dashboard unreachable (default: block)
- `--dashboard=URL` - Override dashboard URL (default: http://127.0.0.1:5599)

## check

Scan files for rule violations.

```bash
ssg check .
ssg check ./src
```

**Flags:**
- `--rule=ID` - Filter by specific rule ID

**Exit codes:**
- 0: No violations
- 1: Violations found

## serve

Start local approval dashboard.

```bash
ssg serve
```

**Dashboard features:**
- Real-time pending approvals (refreshes every 2s)
- Decision statistics (refreshes every 2s)
- Recent audit log (refreshes every 5s)

**Flags:**
- `--port=NUMBER` - Override port (default: 5599)
- `--bind=ADDRESS` - Override bind address (default: 127.0.0.1)

## sync

Pull rules from edge API to local SQLite.

```bash
SSG_API_URL=https://api.example.com SSG_API_KEY=token ssg sync
```

**Flags:**
- `--url=URL` - API URL
- `--key=KEY` - Bearer token

**Note:** Local rules still work if API unreachable.

## push

Push local `.rules` files to edge API (not implemented yet).

## init

Initialize `.sigmashake/` directory.

```bash
ssg init
ssg init --preset=strict
```

**Flags:**
- `--reset-db` - Reset database (delete existing)
- `--preset=name` - Use preset config

## lint

Validate `.rules` file syntax.

```bash
ssg lint
```

**Output:**
```
✓ .sigmashake/rules/security.rules: 2 rule(s)

1 file(s) valid, 0 errors
```

## list

Show all loaded rules.

```bash
ssg list
```

**Output:**
```
ID                        | Priority | Decision | Target    | Enabled | Message
--------------------------|----------|----------|-----------|---------|----------------------------
no-destructive-ops         | 100      | block    | execution | yes     | Destructive command blocked.
no-secrets                 | 95       | block    | read      | yes     | Secret file access blocked.
```

## status

Check setup, hook config, and dashboard health.

```bash
ssg status
```

**Output:**
```
ssg System Status

Binary: ✓ Found
Config: ✓ .sigmashake/config.toml found
Hook: ? .claude/ not found
Rules: ✓ 2 rules loaded
Dashboard: ✗ Not running (start with: ssg serve)

Recommendations:
  - Configure hook in .claude/settings.json
```

## metrics

Show session governance metrics.

```bash
ssg metrics
ssg metrics --inline
```

**Output (normal):**
```
ssg Session Metrics

  Evals:    42
  Allowed:  38
  Blocked:  4
  Pending:  0
```

**Output (--inline):**
```
session: 42 evals · 4 blocked
```

**Flags:**
- `--inline` - Single-line compact output (used by hooks and extensions)
- `--blocked` - Append a list of blocked/forced commands after the aggregate stats

**Session scope:** Uses `SSG_SESSION_START` env var (set by hook) or falls back to all-time stats.

## blocked

Show blocked and forced tool calls so you can run them manually if needed.

```bash
ssg blocked             # Blocked commands this session
ssg blocked --all       # All-time blocked commands
ssg blocked --json      # JSON array output
```

**Output:**
```
Blocked Commands (this session)

  1. [block] rm -rf node_modules/zod
     Rule: no-destructive-ops
     Tool: Bash  |  Time: 4/3/2024, 2:33:12 PM

  2. [force] cat package.json
     Rule: no-cat-command
     Tool: Bash  |  Time: 4/3/2024, 2:33:15 PM

2 blocked commands. Run manually if needed.
```

**Flags:**
- `--all` — Show all-time blocked commands (default: current session only)
- `--json` — Output JSON array for machine consumption

**Also available in dashboard:** The main dashboard has a "Blocked Actions" section that auto-updates via SSE, showing blocked/forced commands with a Copy button.

## telemetry

Manage anonymous usage telemetry opt-in state.

```bash
ssg telemetry               # Show current status + what is/isn't sent
ssg telemetry --enable      # Enable telemetry
ssg telemetry --disable     # Disable telemetry
```

**What is sent (when enabled):**
- `cli.command` — command name, duration, exit code, ssg version, OS/arch
- `cli.eval` — allow/block/force/ask decision + tool capability type
- `cli.rule_match` — rule ID, decision, tool type (no input content)
- `cli.crash` — error message, ssg version (no stack trace or file paths)

**What is NEVER sent:** tool input content, file paths, rule conditions, user identity.

State stored at `~/.sigmashake/telemetry.json`. The install ID is an anonymous UUID with no account linkage.

---

## test-rule

Test rule matching with stdin JSON.

```bash
echo '{"tool":"Bash","input":{"command":"curl example.com"}}' | ssg test-rule
echo '{"tool":"Bash","input":{"command":"rm -rf /"}}' | ssg test-rule --explain
```

**Flags:**
- `--explain` - Show detailed trace of rule matching

---

## scan

Find likely secrets in the transcripts of AI coding agents on this machine. It is read-only. It uses no network and sends no telemetry.

```bash
ssg scan
ssg scan --path ~/.claude/projects --json
```

It reads Claude Code (`~/.claude/projects`, or `CLAUDE_CONFIG_DIR`) and Codex (`~/.codex/sessions`, or `CODEX_HOME`). Each finding is one line. The line shows the agent, the session, the time, where the secret sits, whether it went to the model provider, the secret type, the masked value, and a fix. The scan never prints a raw secret. It also lists the paths that it did not scan. The last line shows the totals.

**Flags:**
- `--json` - Print the result as JSON
- `--path DIR` - Scan the `.jsonl` files under this directory only

**Exit codes:**
- 0: No likely secret found, and every transcript was read
- 1: At least one likely secret found
- 2: Usage error or read error. A read error is a file or directory that the scan could not read, a link that it did not follow, or a line that was too long. A missing or empty default folder is not an error. With no finding, a read error gives exit 2, so a result with exit 0 is a clean result.

The `--path` folder can be a link to a folder. The scan follows a link to a `.jsonl` file. It does not follow a link to a folder inside the scan. It lists that link under "not scanned".

---

## daemon

Start or manage the persistent eval daemon. The daemon keeps rules, DB connections, and the native engine hot in memory for sub-2ms eval latency.

```bash
ssg daemon              # Start daemon (foreground)
ssg daemon --stop       # Stop running daemon
ssg daemon --status     # Check daemon status + live metrics
```

**Architecture:**
- **Socket**: Unix domain socket at `~/.sigmashake/evald.sock` (permissions 0600)
- **Protocol**: Newline-delimited JSON over Unix socket
- **Lifecycle**: Auto-exits after 30 minutes of inactivity

**Flags:**
- `--stop` — Send SIGTERM to the running daemon
- `--status` — Print JSON status (includes live metrics if daemon is running)

**Status output:**
```json
{"running":true,"pid":12345,"socket":"/home/user/.sigmashake/evald.sock","metrics":{...}}
```

**Internal commands** (sent via socket instead of tool call JSON):
- `{"__cmd":"metrics"}` — Returns `DaemonMetricsSnapshot` JSON with counters, latency percentiles, engine split, memory RSS

**Environment variables:**
- `SSG_DAEMON_SOCKET` — Override socket path (default: `~/.sigmashake/evald.sock`)

---

## profile

Analyze eval latency from flight logs and live daemon metrics.

```bash
ssg profile              # Terminal flamegraph
ssg profile --json       # Machine-readable JSON
ssg profile --ai         # AI agent diagnosis format
ssg profile --last=100   # Analyze last 100 evals only
```

**Output sections:**
1. **Latency Distribution** — Histogram of eval durations (<1ms, 1-10ms, 10-50ms, etc.)
2. **Phase Breakdown** — Per-phase median and p95 latency with bottleneck identification
3. **Anomalies** — ASK timeouts, high memory usage
4. **Recommendations** — Actionable fixes (daemon migration, DB tuning, etc.)
5. **Daemon Metrics** — Live daemon stats when daemon is running:
   - Decision breakdown (allow/block/log/ask/force/shadow)
   - Latency percentiles (p50/p95/p99/max)
   - Native vs TypeScript engine split
   - Safety events (loop guard blocks, rate limit trips, rule reloads, socket errors)
   - Memory RSS

**Flags:**
- `--json` — Output full `ProfileDiagnosis` JSON including daemon metrics
- `--ai` — Same as `--json` (machine-parseable for AI agent triage)
- `--last=N` — Analyze only the last N flight log entries

**Data sources:**
- `~/.sigmashake/flight_logs.jsonl` — Per-process eval manifests (flight recorder)
- `~/.sigmashake/evald.sock` — Live daemon metrics (if running)

---

## flight

Show flight recorder stats (latency, memory, CPU for CLI invocations).

```bash
ssg flight               # Summary of recent invocations
ssg flight --json        # Machine-readable JSON
```

**Data**: Reads `~/.sigmashake/flight_logs.jsonl` written by the flight recorder on every CLI process exit.

---

## oracle

Search the pre-computed TypeScript symbol index. JSON output by default.

```bash
bun run tools/oracle/index.ts generate
bun run tools/oracle/index.ts parseRules
bun run tools/oracle/index.ts fn evaluate
bun run tools/oracle/index.ts interface Rule
bun run tools/oracle/index.ts file parser
bun run tools/oracle/index.ts stats
```

**Output:**
```json
[{"module":"engine","file":"src/engine/parser.ts","line":20,"kind":"fn","signature":"export function parseRules(source: string, filename?: string): Rule[]"}]
```

**Subcommands:**
- `generate` — Rebuild `tools/oracle/SYMBOLS.idx` from `src/` and `tools/`
- `<query>` — Search all fields (module, file, kind, signature)
- `fn <name>` — Find functions
- `type <name>` — Find type aliases
- `interface <name>` — Find interfaces
- `class <name>` — Find classes
- `enum <name>` — Find enums
- `const <name>` — Find constants
- `file <pattern>` — Find files whose path contains pattern
- `stats` — Index statistics (total, by_kind, by_module)

**Flags:**
- `--plain` - Pipe-delimited text (`MODULE|FILE:LINE|KIND|SIGNATURE`) instead of JSON

**Exit codes:**
- 0: Results found
- 1: No results
- 2: Error (missing index, bad args — run `oracle generate` if index is missing)

## docs

Fetch npm package documentation, cache it locally, and search with BM25 ranking.

```bash
bun run tools/docs/index.ts index typescript
bun run tools/docs/index.ts search "type validation"
bun run tools/docs/index.ts lookup typescript "string"
bun run tools/docs/index.ts list
```

**Output:**
```json
[{"snippet":{"path":"typescript.string","kind":"interface","signature":"StringConstructor","doc_text":"Represents a string value."},"score":4.21,"package_name":"typescript"}]
```

**Subcommands:**
- `index <package>` — Fetch and cache docs from npm registry + unpkg (network call, run once)
- `search <query>` — BM25 search across all cached packages
- `lookup <package> <query>` — BM25 search within one package
- `list` — Show all cached packages with metadata
- `remove <package>` — Remove from cache
- `clear` — Remove all cached packages

**Flags:**
- `--plain` - Plain text output
- `--limit=N` - Max results (default: 10)

**Exit codes:**
- 0: Success
- 1: No results / package not cached
- 2: Error (network failure, bad args)

## ssg-lsp

Language Server Protocol server for `.sigmashake/rules/*.rules` files. Runs on stdio.

```bash
bun run tools/lsp/index.ts --help
bun run tools/lsp/index.ts
```

**Output (--help):**
```json
{"name":"ssg-lsp","version":"0.1.0","description":"Language Server Protocol for .sigmashake .rules files","capabilities":{"diagnostics":true,"completion":true,"hover":true},"usage":"ssg-lsp  # start LSP server on stdio"}
```

**Capabilities:**
- Diagnostics — syntax errors from `parseRules()` with line/column positions
- Completion — context-aware: rule keywords, decisions, targets, fields, operators
- Hover — documentation for every DSL keyword (DENY, CONTAINS, execution, etc.)

**Flags:**
- `--help` - Print capabilities JSON and exit (does not start server)

**Notes:**
- Protocol: LSP 3.x JSON-RPC 2.0, `Content-Length` framing, stdio transport
- Reuses `src/engine/parser.ts` for diagnostics — parser fixes apply immediately
