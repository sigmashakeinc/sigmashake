# Rule Syntax Reference

## Basic Rule Structure

```typescript
rule rule_id {
  # Required
  MESSAGE "Description of what this rule does"
  IF condition_group

  # Optional (with defaults)
  priority 50         # Default: 50
  severity warning    # Default: warning
  decision log        # Default: log
  target any          # Default: any
  enabled true        # Default: true

  # Optional classification (Sigma-style — see "Categories & Tags")
  CATEGORY destructive-ops
  TAGS attack.t1485, attack.ta0040, cwe-78
}
```

## Categories & Tags

SSG rules are categorized the way [Sigma](https://sigmahq.io/) detection rules
are: every rule may declare ONE `CATEGORY` — the aspect of agent tool use it
governs — plus free-form `TAGS` that cross-reference external frameworks
(MITRE ATT&CK, MITRE D3FEND, CWE, OWASP). The dashboard rolls these up into a
**tool-use coverage matrix** so you can see, at a glance, which aspects of tool
use are governed — the way a SIEM reports MITRE ATT&CK coverage.

```typescript
rule no_curl_pipe_shell {
  CATEGORY code-execution
  TAGS attack.t1059, d3f.io-restriction, cwe-78
  IF command CONTAINS "curl"
  DENY execution
  MESSAGE "Piping remote content into a shell is blocked."
}
```

### `CATEGORY <id>`

A single fixed-vocabulary id. Optional — when omitted, the dashboard infers a
best-effort category from the rule name and file name, but an explicit
`CATEGORY` is authoritative and always wins.

| Category id | Governs | MITRE ATT&CK tactic |
|-------------|---------|---------------------|
| `destructive-ops` | Deleting / overwriting / truncating files, data, infra | TA0040 Impact |
| `privilege-escalation` | sudo, permission / ownership changes, setuid | TA0004 Privilege Escalation |
| `code-execution` | Piping remote content to a shell, dynamic interpreters | TA0002 Execution |
| `credential-access` | Reads of secrets, keys, tokens, `.env` files | TA0006 Credential Access |
| `network-egress` | Outbound calls, uploads, reverse shells, exfiltration | TA0010 Exfiltration |
| `supply-chain` | Package installs, lockfile edits, registry changes | TA0042 Resource Development |
| `process-control` | Killing processes, daemonizing, service control | TA0003 Persistence |
| `version-control` | Force pushes, history rewrites, branch deletion | TA0005 Defense Evasion |
| `source-integrity` | Edits to protected, generated, CI/CD, governance files | TA0003 Persistence |
| `data-handling` | Database mutations, PII handling, output redaction | TA0009 Collection |
| `agent-hygiene` | Tool-use best practices, token efficiency (operational) | — |

### `TAGS <a, b, c>`

A comma-separated list of free-form labels. Charset: letters, digits, and
`. _ : -`. Use them to cross-reference detection/defense frameworks — the
convention mirrors Sigma's `tags`:

- `attack.t1485`, `attack.ta0040` — MITRE ATT&CK technique / tactic ids
- `d3f.io-restriction` — MITRE D3FEND defensive technique
- `cwe-78`, `owasp-llm01` — CWE / OWASP references
- `path:real` — a semantic tag. It changes how the engine reads the rule. See [Real paths for Write/Edit exemptions](#real-paths-for-writeedit-exemptions).

`CATEGORY` drives the coverage matrix; `TAGS` are advisory metadata surfaced in
the dashboard and `ssg coverage --json`. The `path:real` tag is the only exception.
It changes the engine. Only the Go engine reads it.

Inspect coverage from the terminal with `ssg coverage` (add `--json` for the
machine-readable form), or scaffold a categorized rule with
`ssg new --name=<name> --category=<id> --tags=<a,b>`.

## Decision Types

| DSL Keyword | Runtime Value | Behavior | Use Case |
|-------------|---------------|----------|----------|
| `DENY` | `block` | Block tool call | Dangerous operations |
| `ALLOW` | `allow` | Permit tool call | Safe operations |
| `LOG` | `log` | Log but allow | Monitoring only |
| `SHADOW` | `shadow` | Allow but log | Stealth monitoring |
| `ASK` | `ask` | Require approval | Uncertain cases |
| `FORCE` | `force` | Block with substitute suggestion | Redirect to better tool/pattern |

> **Note:** Use uppercase keywords (`DENY`, `ALLOW`, etc.) in `.rules` files. These map to lowercase runtime decisions (`block`, `allow`, etc.) in the audit log and JSON output.

## Target Types

| Target | Matches Tools | Use Case |
|--------|---------------|----------|
| `execution` | `Bash` | Command execution rules |
| `read` | `Read` | File reading rules |
| `write` | `Write`, `Edit` | File modification rules |
| `edit` | `Edit` | Edit-specific rules |
| `any` | All tools | General rules |

## Condition Operators

| Operator | Syntax | Example | Description |
|----------|--------|---------|-------------|
| `CONTAINS` | `field CONTAINS "value"` | `command CONTAINS "rm"` | String substring |
| `EQUALS` | `field EQUALS "value"` | `tool EQUALS "Bash"` | Exact match |
| `STARTS_WITH` | `field STARTS_WITH "value"` | `path STARTS_WITH "/etc"` | Prefix check |
| `ENDS_WITH` | `field ENDS_WITH "value"` | `path ENDS_WITH ".env"` | Suffix check |
| `GLOB` | `field GLOB "pattern"` | `path GLOB "*.env*"` | Glob pattern |
| `REGEX` | `field REGEX "pattern"` | `command REGEX "^rm -rf"` | Regular expression |
| `WORD` | `field WORD "value"` | `command WORD "ssg"` | Word-boundary match (no regex, O(n)) |
| `LINE_CONTAINS` | `field LINE_CONTAINS "value"` | `content LINE_CONTAINS "console.log"` | Substring match; strips `//` comments per line |
| `LINE_REGEX` | `field LINE_REGEX "pattern"` | `content LINE_REGEX ": *any\\b"` | Regex match; strips `//` comments per line |
| `LENGTH_GT` | `field LENGTH_GT "N"` | `content LENGTH_GT "60000"` | Numeric: field UTF-8 **byte** length > N |
| `LENGTH_LT` | `field LENGTH_LT "N"` | `content LENGTH_LT "10"` | Numeric: field UTF-8 byte length < N |
| `TOKENS_GT` | `field TOKENS_GT "N"` | `content TOKENS_GT "15000"` | Numeric: estimated tokens (bytes/4) > N |
| `TOKENS_LT` | `field TOKENS_LT "N"` | `content TOKENS_LT "100"` | Numeric: estimated tokens (bytes/4) < N |

> **Numeric operators** take a decimal-integer value (quoted). They measure the
> field's UTF-8 byte length — `TOKENS_*` divides it by 4 for a deterministic
> ~4-chars/token estimate. A non-numeric value never matches (fail-open). They do
> **not** compile to regex, so the native pattern-length / repetition cap does not
> apply — use them for size and token budgets (e.g. an oversized-write guard).
> They are evaluated by the default in-process engine (TS + Go), not the
> deprecated native sidecar wire.

### Owned-domain operators (Go engine only)

| Operator | Syntax | Description |
|----------|--------|-------------|
| `OWNED_EGRESS` | `command OWNED_EGRESS "example.com"` | The command is ONE fetch (curl, wget, xh, http, https) with any options. Every URL host is the domain or a subdomain. |
| `OWNED_EGRESS_PIPE_SHELL` | `command OWNED_EGRESS_PIPE_SHELL "example.com"` | The same, with one pipe into a shell or an interpreter. The fetch saves no file. |

Only the dashboard allow route (the Owned domain box of the dashboard Network tab) writes
these operators. The CLI cannot prove that a human runs it, so `ssg allow` has no
owned mode. Use them in an `ALLOW` rule only. The TS parser and the native engine do not know them.

Every other writer of a rule refuses a rule that uses them, with the text
"owned-domain rules can be added only from the dashboard Network tab": `ssg import`,
`POST /api/rules/upsert-block` (both scopes), a hub install, a starter pack, the
config-import reconcile, rule sync, `ssg_apply_rule`, and the rules DB itself
(`db.UpsertRule`). The dashboard route has a human gate that reads request headers.
It stops a labelled agent and the remote listener. It is not proof of a human, so
the dashboard token stays secret. An owned domain is never a public suffix or a
shared-hosting suffix (for example `raw.githubusercontent.com`, `s3.amazonaws.com`).

- The TS parser fails the WHOLE file at the first operator that it does not know
  (`Invalid operator`, `src/engine/parser.ts`). This is fail-closed: the Bun
  escape-hatch build reads no rule of that file.
- Never put an owned operator in an `ASK` or a `DENY` rule file. An `ASK` or a
  `DENY` rule that a build cannot read gives no ask and no deny. Keep the operators
  in the file that holds the owned `ALLOW` rules (`allowlist.rules`), and keep every
  `ASK` and `DENY` rule in files that all builds read.
- A plain `ssg allow DOMAIN` (and the dashboard) refuses a domain that has an owned
  rule. It never replaces the owned rule with the narrower form.
- The Go engine has a built-in owned allow for `sigmashake.com` and its subdomains. It
  covers curl, wget, xh, http and https in Bash, and the WebFetch tool. It needs no
  dashboard row. A user-content host (for example `clip.sigmashake.com`) gets reads only.
  The built-in rule is not loaded when the dashboard has an owned rule for the domain.
  An enabled older dashboard rule with the same id, but with no owned operator, does not
  stop the built-in rule. A dashboard rule with one of these ids that is switched off
  does stop it. Set `[network] builtin_owned = false` in `config.toml` to turn it off.

### Pattern limits

A `REGEX` / `LINE_REGEX` pattern may have at most **500 bytes**. The engine does not run a longer pattern. It does not run an invalid pattern either, nor an unsafe shape: a group that holds a quantifier or an alternation and is followed by `+`, `*` or `{` (for example `(a|b)+`, `(a+b)+`; a trailing `?` is fine). The rule then **fails secure**, in the direction of the rule, not of the pattern: a `DENY`, `ASK` or `FORCE` rule fires on that condition, whatever its `NOT`; an `ALLOW`, `LOG` or `SHADOW` rule never fires, and neither does an exception or waiver that holds the pattern. The other conditions of the rule still apply. A blocking rule that fired through an OR group that holds such a pattern adds `[unsafe pattern: rule fails secure]` to its reason (a rule that fired through another, clean OR group does not), and every hit counts in the fail-secure counter. `ssg lint` reports the pattern as an error, with the byte count and the limit (`pattern is 501 bytes, limit 500`) or the unsafe shape. The rule inbox install, rule generation, `POST /api/save-rule` and the human `ssg rule` sync refuse it, with the same text as lint (the sync refuses each file that holds such a pattern, keeps the last-good rows of that file, syncs the other files, and exits with code 1); the daemon auto-reconcile still loads such a rule, and it fails secure. A rules file that you write by hand is not checked until you run `ssg lint`. The Bun/TS engine (escape-hatch build) has the same direction; it does not add the reason marker. Split a long pattern into several rules, or use `CONTAINS`, `WORD` or `GLOB`.

### Operator Selection Guide

| Use case | Recommended operator | Why |
|---|---|---|
| Command starts with a known prefix | `STARTS_WITH` | Fastest; anchors to start |
| Exact word in a command | `WORD` | Word-boundary without regex; no ReDoS risk |
| TypeScript content — avoid comment FPs | `LINE_CONTAINS` or `LINE_REGEX` | Strips `//` per line before matching |
| Complex pattern with alternation | `LINE_REGEX` | Strips comments + full regex power |
| File path matching | `GLOB` | Purpose-built for path patterns |
| Whole-string substring | `CONTAINS` | Simple and fast; use when comments aren't a concern |
| Avoid REGEX when possible | — | REGEX carries ReDoS risk; prefer WORD, STARTS_WITH, LINE_REGEX |
| Size / token budget on written content | `TOKENS_GT` / `LENGTH_GT` | Numeric size compare; no regex, no ReDoS, no pattern-length cap |

### NOT Modifier

Any operator can be prefixed with `NOT` to invert the match:

```
IF command NOT CONTAINS "safe-prefix"    # Matches if "safe-prefix" is absent
IF path NOT GLOB "test/**"               # Matches if path is outside test/
IF tool NOT EQUALS "Read"                # Matches any tool except Read
```

`NOT` works with AND/OR logic:
```
IF tool EQUALS "Bash" AND command NOT CONTAINS "safe-prefix"
```

This enables "block everything EXCEPT approved patterns" — a capability required for allowlist-style rules.

## Field Types

| Field | Accesses | Example |
|-------|----------|---------|
| `command` | `input.command` | Bash commands |
| `path` | `input.file_path` or `input.path` | File paths |
| `content` | `input.content` or `input.new_string` | File content |
| `tool` | `tool` field | Tool name |
| `input.<key>` | `input[key]` (any key) | Generic input field access |

### Agent Context Fields

The hook adds five fields. Four tell a rule who made the call. One tells a rule whether the operator streams live. A rule reads them as `input.<name>`. A field that has no value reads as an empty string.

| Field | Source | Value |
|-------|--------|-------|
| `input.ssg_agent_id` | `agent_id` in the hook payload | Set only when the call comes from a subagent. Empty on the main loop. |
| `input.ssg_agent_type` | `agent_type` in the hook payload | The subagent type. Empty on the main loop. |
| `input.ssg_seat_role` | `SSG_SEAT_ROLE` in the hook process environment, and the `.wt-seat.json` file of the worktree | The seat role, `coder` or `manager`. Empty when neither source names a seat. |
| `input.ssg_seat_id` | `SSG_SEAT_ID` in the hook process environment | The seat id. Empty when the variable is not set. |
| `input.ssg_stream_live` | The `stream-live.json` state file in the data dir, written by the stream-state service every 4 s | `true` while the operator streams live. The key is absent otherwise, so a rule that tests `EQUALS "true"` does not match. Go build only. |

The seat role also comes from the `.wt-seat.json` file that `wt switch -c --seat <role>` writes in the seat worktree. The hook looks for the file in the cwd of the payload, in the cwd of the hook process and in `CLAUDE_PROJECT_DIR`. For each of them it reads the file in that dir and in every parent dir, up to the root of the filesystem. A seat that starts a nested `claude`, a tmux pane or `env -u SSG_SEAT_ROLE` loses the variable but not the file. The merge is one-way:

- A coder file gives `coder`, whatever the variable says. The variable cannot lower it to `manager`.
- A variable with `coder` gives `coder`, whatever the file says.
- A manager file with no variable gives `manager`.
- A file that the hook cannot trust gives `coder`: it is not a regular file (a dir or a symlink), it cannot be read, it is larger than 64 KiB, it is not JSON, or its `role` is not `coder` or `manager`. The hook still answers, and the stricter seat rules apply. A refusal would lock the session out.
- If the dirs hold more than one seat file, any `coder` file wins. A seat cannot hide behind a `manager` file that it writes into a sub dir or a nested git repo.

This covers `ssg hook eval`, `ssg hook codex` and the grok, cursor, copilot, opencode, antigravity and grok-bot hooks. They all use the same evaluation path. The Zig `evald.sock` hook does not send the agent context (follow-up E8). It does get `input.ssg_stream_live`, because the daemon reads the state file itself.

The dry-run paths give a rule the same fields:

| Path | How to set the context |
|------|------------------------|
| `ssg probe hook` | `--agent-id`, `--agent-type`, `--seat-role`, `--seat-id`. Without a seat flag the probe reads the env and the seat file, as the hook does. `--stream-live` and `--stream-live=false` set the live flag. Without it, the probe reads the state file. |
| `ssg test-rule` | The same five flags. `agent_id` and `agent_type` of the payload are the default. `--explain` uses the same live flag. |
| `ssg eval`, MCP `ssg_evaluate` | The env and the seat file only, as the hook. A tool argument cannot set a seat. The live flag comes from the state file. |
| `POST /api/json/eval-dry-run`, MCP `gov_eval_dry_run` | The top-level body keys `agent_id`, `agent_type`, `seat_role`, `seat_id`, and `stream_live` (a boolean). A request without them has no seat and is not live: the dashboard is not a seat. |
| `ssg certify` | The step keys `agent_id`, `agent_type`, `seat_role`, `seat_id`. A step has no seat unless it names one. |

Claude Code sends `agent_id` and `agent_type` only inside a subagent. A client that sends no such field gives an empty value. Each value keeps at most 256 bytes.

The hook and the daemon remove any `ssg_*` key that the tool input already has. A model cannot forge these fields. A tool input that is not a JSON object has no readable fields, so these fields are empty for it.

These rules apply to `input.ssg_stream_live`:

- The daemon and the hook read the state file. A client cannot send the flag. The wire request has no field for it.
- A missing file, a file older than 30 s, a file that is not a regular file, a file over 4 KiB and a file that is not valid JSON all mean "unknown". The key is then absent. The rule does not fire (fail open). Keep the existing ASK rule as the backstop.
- The TS escape-hatch build never sets the key. A rule that tests it never matches there. The rule still parses.
- Use `EQUALS "true"`. Do not use `NOT EQUALS "false"`: a missing key reads as an empty string, so a `NOT` test would match off-air.
- The state file is write-protected against a shell command or a write tool of an agent. A read stays allowed. A script file can still write it (the check reads shell commands, not script files).
- This is an accident guard. It is not an adversarial guarantee. A stop of the stream-state service makes the file stale after 30 s, and the key is then absent. Pair the flag with a rule that denies a stop of that service while live.

```
rule coder-no-full-suite {
  enabled true
  priority 85
  severity error
  DENY execution
  IF input.ssg_agent_id REGEX "." AND command CONTAINS "test:all"
  OR input.ssg_seat_role EQUALS "coder" AND command CONTAINS "test:all"
  MESSAGE "A coder agent must not run the full suite."
}
```

Deny a build only while the operator streams live:

```
rule no-cargo-build-while-live {
  enabled true
  priority 97
  severity error
  DENY execution
  IF input.ssg_stream_live EQUALS "true" AND command REGEX "^cargo\\s+build\\b"
  MESSAGE "The operator streams live. Run this in a terminal off-air."
}
```

### Generic Input Fields

Use `input.<key>` to match any field in the tool's input object. This is useful for matching fields specific to certain tools (e.g., Agent's `subagent_type`, `description`, `run_in_background`).

```
rule log-explore-agents {
  enabled true
  priority 50
  severity info
  LOG agent
  IF input.subagent_type EQUALS "Explore"
  MESSAGE "Explore agent spawned."
}
```

Non-string values are JSON-serialized before matching (e.g., `true` becomes `"true"`, `5000` becomes `"5000"`). A missing key reads as an empty string (`""`). It is not an error, and it does not skip the condition. Each operator runs against `""`: `EQUALS ""` and `REGEX "^$"` match, but `EQUALS "x"`, `CONTAINS "x"`, `STARTS_WITH "x"`, and `REGEX "x"` do not. A `NOT` modifier inverts the result, so `NOT EQUALS "x"` and `NOT CONTAINS "x"` match a missing key.

## Real paths for Write/Edit exemptions

A rule can exempt a directory with a `NOT` condition on `path`. For example,
`path NOT REGEX "^/tmp/"` exempts a scratch directory. The text of a path does
not show where a write lands. A link in the scratch directory can point into a
repository.

Add the tag `path:real` to a rule. The engine then reads the negated `path`
conditions of that rule against the **real path** of the target. The real path
is the path with its links resolved, as `realpath(3)` resolves it. A positive
`path` condition still reads the raw path.

```
rule scratch-write-exempt {
  enabled true
  priority 80
  severity error
  CATEGORY source-integrity
  TAGS path:real
  IF path NOT REGEX "^/tmp/"
  DENY write
  MESSAGE "Writes outside the scratch directory are blocked."
}
```

### When the tag applies

The engine reads the tag only when all of these hold. Otherwise it reads the raw path:

- The engine mode is on. This is the default. See [Configuration](#configuration).
- Every decision of the rule is `DENY`, `FORCE` or `ASK`. Each branch counts.
  If one branch has an `ALLOW`, `LOG` or `SHADOW` decision, the tag has no effect
  on the whole rule.
- At least one branch targets `write`, `edit` or `any`.
- The rule has at least one negated `path` condition. A rule with no such
  condition never resolves a path.

A rule with target `any` qualifies, because `any` covers the write capability.
In a rule with no branches, the negated `path` conditions read the real path for
every capability that the rule covers, not only for writes. In a rule with
branches (version 2), only the branches that cover write read the real path. A
branch that does not cover write keeps the raw path. The engine resolves a real
path only for a call of a capability that such a branch covers.

`ssg lint` reports `LINT_PATH_REAL_PERMISSIVE` and `LINT_PATH_REAL_NO_WRITE` as
errors. It reports `LINT_PATH_REAL_NO_NEGATED_PATH` as a warning.

The tag never makes a permissive rule match more calls.

The tag `scope:code` is not supported. The engine ignores it, and `ssg lint`
warns with `LINT_SCOPE_CODE_IGNORED`. An unknown `path:` or `scope:` tag gets the
warning `LINT_UNKNOWN_SCOPE_TAG` and is ignored.

### Unknown real path

The real path is the empty string `""` when the engine cannot say where a write
lands. A `NOT` condition is true on `""`, so the rule fires. An unknown real path
never exempts a call. The engine gives `""` in these cases:

- The path is relative, and the working directory is not known.
- A link loop, a permission error, or another error of the resolve.
- The target exists, and it is not a regular file or a directory. This covers a
  FIFO, a device, and a socket.
- The target is a regular file with more than one hard link.
- The target, or a parent directory, holds a `.git` file or directory. A real
  checkout under a scratch root is not exempt.
- The path has more than 64 parent directories, or more than 64 `..` components.
- A `..` follows a component that is missing or is not a directory.
- The platform is not unix. This is every build without the `unix` build tag,
  for example Windows. The rule then stays strict.

### Limits

The real path is one view at one moment. It is not a proof.

- **Race (TOCTOU):** A parallel call can replace a path component with a link
  after the check and before the write.
- **Bind mounts:** A bind mount looks like a plain directory. The real path does
  not show where the data is stored.
- **Case-insensitive file systems:** Two spellings of one name give two real
  paths. The exemption reads the spelling that the resolver returns.

The tag does not change the hard-block floor. The floor reads its own forms of
the path.

### Other readers

- **Go engine:** Reads the tag when the rule loads from the rules database.
- **Bun/TS escape-hatch engine:** Does not read the tag. It reads the raw path.
- **Wire format and compiled bundles:** Carry no tags. They read the raw path.
  See `go/internal/serialize/DIVERGENCES.md`, D5.
- **Older binaries:** Read the raw path. A rule that exempts `^/tmp/` can then
  allow a write through a link that this binary blocks. This is an inference
  from the rule semantics. It is not measured.

### Configuration

Set the mode in `config.toml`:

```
[engine]
path_real = off
```

- **Key:** `[engine] path_real`. The default is `on`. Only `off`, `false`, `0` and
  `no` turn the mode off. The match ignores case, surrounding spaces and quotes. An absent
  key, an empty value or a typo keeps the mode on.
- **File:** `<project root>/.sigmashake/config.toml`. In a Desktop build (`SSG_DESKTOP`
  set), the file is `config.toml` in the SSG home directory.
- **Environment:** No environment variable sets the mode. `SSG_PATH_REAL` has no effect.
- **Readers:** Every engine instance reads the key when it is built, before its
  first rule load. All of them are built with `goengine.NewConfigured` or
  `goengine.NewConfiguredGoEvalAdapter` (`go/internal/goengine/configured.go`).
  The daemon engine reads the key once, when the daemon starts. A change needs a
  daemon restart. The other engines read the key each time the code builds them:
  the session overlay of the daemon, the dashboard dry-run (on its first use), the
  tokenomics evaluator, the hook local fallback, `ssg probe`, `ssg eval`,
  `ssg test-rule`, `ssg check`, `ssg demo`, `ssg certify` and the workflow gate.
- **Go API:** `Engine.SetPathRealMode` sets the mode in code.

## Condition Groups

### AND Logic (same group)
All conditions must match:
```typescript
IF command CONTAINS "rm" AND path CONTAINS "/var"
```

### OR Logic (different groups)
Any group must match:
```typescript
IF command CONTAINS "rm"
OR command CONTAINS "git push --force"
```

### AND after OR (every pending group)
An `AND` line applies to EVERY OR group that is pending at that point. The parser does this on purpose (`applyAnd` in `parse.go` calls `crossProduct`). The TS parser does the same. Example:
```typescript
IF a
AND b
OR c
AND d
```
This gives two groups: `[a, b, d]` and `[c, d]`. The clause `d` is added to the first group too.

To keep the groups independent, write each OR group with several clauses on one line:
```typescript
IF a AND b
OR c AND d
```
This gives the groups `[a, b]` and `[c, d]`. `ssg lint` does not warn about the first form, because existing rules can depend on it.

## Complete Examples

### 1. Destructive Command Block
```typescript
rule no-destructive-ops {
  enabled true
  priority 100
  severity error
  DENY execution
  IF command CONTAINS "rm -rf"
  OR command CONTAINS "git push --force"
  OR command CONTAINS "drop table"
  MESSAGE "Destructive command blocked."
}
```

### 2. Secret File Protection
```typescript
rule no-secrets {
  enabled true
  priority 95
  severity error
  DENY read
  IF path GLOB "*.env*"
  OR path GLOB "*credentials*"
  OR path GLOB "*private_key*"
  MESSAGE "Secret file access blocked."
}
```

### 3. Production Deployment Approval
```typescript
rule require-approval-deploy {
  enabled true
  priority 90
  severity error
  ASK execution
  IF command CONTAINS "deploy"
  OR command CONTAINS "kubectl apply"
  MESSAGE "Deployment detected."
  PROMPT "Allow deployment to production?"
}
```

### 4. Safe Command Allow
```typescript
rule allow-safe-commands {
  enabled true
  priority 10
  severity info
  ALLOW execution
  IF command CONTAINS "ls"
  OR command CONTAINS "cat"
  OR command CONTAINS "grep"
  MESSAGE "Safe command allowed."
}
```

### 5. Multi-Condition Rule
```typescript
rule require-approval-large-write {
  enabled true
  priority 80
  severity warning
  ASK write
  IF path ENDS_WITH ".js"
  AND content GLOB "import * as *"
  MESSAGE "Large JavaScript import detected."
  PROMPT "Allow large import?"
}
```

## Special Rules

### Priority System
- Higher priority = checked first
- Short-circuit: first match wins
- Default priority: 50
- Example ordering: 100 → 95 → 90 → 50 → 10
- The decision does not change the order. The network gates `gate-unlisted-domains` and `gate-unlisted-ips` ASK at priority 20 and match a Bash command that holds an http(s) URL, so they outrank a BLOCK or DENY rule below 20 on such a command. Keep a BLOCK or DENY rule for network commands at priority 20 or higher (the default is 50). A listed DOMAIN rule is `ALLOW any` at priority 70, so it outranks the gates for a plain curl to that domain. A listed IP rule is `ALLOW network` and does not match a Bash command, so a curl to a listed IP asks at `gate-unlisted-ips`.

### Reserved built-in block ids

A block that no rule made (a hard block or a guard of the engine) has a built-in id in the `rule_id` of the audit row, in `ssg blocked --json` and in the daemon reply. The ids start with `ssg_hardblock_` or `ssg_guard_`. A rule file, `ssg_apply_rule`, the dashboard upsert and a hub pull refuse a rule with one of these prefixes. The ids are: `ssg_hardblock_tamper_protect`, `ssg_hardblock_rule_protect`, `ssg_hardblock_rule_sync_floor`, `ssg_hardblock_symlink_unresolvable`, `ssg_guard_input_limit`, `ssg_guard_path_overflow`, `ssg_guard_loop`, `ssg_guard_rate`, `ssg_guard_thrash` and `ssg_guard_agent_budget`. They have no row in the rules table, so a rule lookup by one of them finds nothing.

## Governance Rule Files

Rule files follow **Sigma-style naming**: `{technology}_{capability}_{description}.rules`
- **technology**: the domain (`ts`, `bash`, `git`, `npm`, `agent`, `cicd`, `fs`)
- **capability**: the SSG target (`exec`, `write`, `read`, `any`)
- **description**: kebab-case intent summary

This makes the rule category machine-readable from the filename. `ssg dedupe --search` and `ssg dedupe` output group results by technology prefix.

| File | Rules | Purpose |
|------|-------|---------|
| `ts_write_safety.rules` | 6 | TypeScript type safety (`any`, `@ts-ignore`), SQL injection, XSS via `raw()` |
| `ts_write_gts_style.rules` | 6 | Google TypeScript Style at write-time (LOG only) |
| `ts_write_json_safety.rules` | 1 | Wrap `JSON.parse` in `Validator<T>` functions |
| `git_exec_trunk_workflow.rules` | 4 | Trunk-based development — no PRs, push to main, worktree advisory |
| `git_exec_no_debug_artifacts.rules` | 2 | Block staging temp/debug files |
| `bash_exec_destructive_ops.rules` | 1 | Block `rm -rf`, force-push, `reset --hard` |
| `bash_exec_agent_constraints.rules` | 3 | No stderr redirect, `git add -A`, binary staging |
| `agent_exec_oracle_redirect.rules` | 5 | FORCE oracle/docs tools over raw `grep`/`curl` |
| `agent_any_efficiency.rules` | 7 | Tool bypass prevention (`cat`, `find`, `head`, `sed -i`) |
| `cicd_any_ban_automation.rules` | 2 | CI/CD automation banned (GitHub Actions, Jenkins, etc.) |
| `npm_write_exact_pins.rules` | 2 | Exact version pins; no hand-editing `bun.lock` |
| `fs_read_secret_files.rules` | 1 | Block access to `.env` and credential files |

### Hot Reload

Rules from `.sigmashake/rules/` files are loaded fresh on every `ssg eval` invocation. Adding, editing, or removing a `.rules` file takes effect on the very next tool call — no restart needed.

**Important:** If rules were loaded into SQLite via `ssg sync`, file changes are ignored until you re-run `ssg sync`. The eval command checks SQLite first and only falls back to `.rules` files when the database has no rules.

### Enabled/Disabled
```typescript
rule temp-disabled {
  enabled false
  DENY execution
  IF command CONTAINS "test"
  MESSAGE "Temporarily disabled rule."
}
```

## Common Patterns

### File Path Patterns
```typescript
path GLOB "*.env*"          # All env files
path GLOB "**/.git/*"       # Any git directory
path STARTS_WITH "/etc"     # System config files
```

### Command Patterns
```typescript
command CONTAINS "rm"       # Contains rm
command REGEX "^rm -rf"     # Starts with rm -rf
command ENDS_WITH " --force" # Ends with --force
```

### Content Patterns
```typescript
content CONTAINS "password" # Contains password
content REGEX "AKIA[0-9A-Z]{16}" # AWS access key
content GLOB "import * as *" # Large imports
```

## Error Cases

### Missing Required Fields
```typescript
rule bad-rule {
  enabled true
  # Error: Missing MESSAGE
  IF command CONTAINS "test"
}
```

### Missing Conditions
```typescript
rule bad-rule {
  enabled true
  MESSAGE "No conditions"
  # Error: Missing IF/OR conditions
}
```

### ASK Without Prompt
```typescript
rule bad-rule {
  enabled true
  ASK execution
  IF command CONTAINS "test"
  # Error: ASK requires PROMPT
}
```

### Invalid Syntax
```typescript
rule bad-rule {
  enabled true
  DENY  # Error: Missing target
  IF command CONTAINS "test"
}
```

## Version 2 (`# version 2`)

Write `# version 2` as the first line that is not blank to use version 2. The Go engine reads it. A file without the header, or with `# version 1`, uses the version 1 grammar. Its rules do not change. `# version 02` also reads as version 2.

Declare named data at file scope, above the first rule that uses it:

- `domains NAME { "sigmashake.com" }`: the host equals an entry, or is a subdomain of one.
- `set NAME { "a" "b" }`: an exact string.
- `prefixes NAME { "/home/dev/tmp/" }`: a path prefix on a segment boundary, after the path is cleaned.
- `map NAME { "key" = "value" }`: a key to value map.

A name starts with a lowercase letter. It contains lowercase letters, digits and `_` only.

Data operators:

- `field IN @set`
- `field HOST_IN @domains`: true only when the field holds at least one `scheme://authority` URL and every URL host is a listed domain or a subdomain of one. For WebFetch, the field is `input.url`.
- The engine does not see a scheme-less host, such as `curl sigmashake.com` or `git@host:path`. `HOST_IN @bad` misses those. `NOT HOST_IN @ok` treats them as foreign, which is the safe direction. Pair `HOST_IN` with `STARTS_WITH`, `CONTAINS` or `REGEX` when scheme-less forms matter.
- A URL is unreadable when its authority holds any byte other than a letter, a digit, `.`, `-` or `:`, or when it has an IP address, a bad port, or an empty or invalid host. A quote that ends the host must close an earlier quote, and a space or a shell operator must follow it.
- An unreadable URL is fail-secure. A `DENY`, `ASK` or `FORCE` branch matches it, whatever the `NOT`. An `ALLOW`, `LOG` or `SHADOW` branch does not match it.
- `field UNDER @prefixes`: needs an absolute path; a relative path never matches. The path is cleaned (`..` and `.` resolved, trailing slash removed). Whole segments only, so `/tmpx` is not under `/tmp`. Symbolic links are not followed. Case matters, except Windows drive paths (`C:/...`), which are lowercased on both sides. A backslash counts as a slash. A prefix that cleans to `/` is refused.
- `field MAP @map <OP> "value"`: a key that the map does not hold gives `""`. A data operator after `MAP` fails with `V2_MAP_OPERATOR_INVALID`, including `OWNED_EGRESS` and `OWNED_EGRESS_PIPE_SHELL`.

`NOT` works as in version 1. `EXCEPTION` blocks use the version 1 grammar and take no data operators.

Branches: `IF`, then `ELSE IF` for each later branch, then an optional `ELSE`. `END` is required before `}` when the rule has `ELSE IF` or `ELSE`. The target defaults to `any`. `ASK` needs `PROMPT`. `FORCE` needs `SUBSTITUTE`.

Semantics:

- The first branch whose condition holds decides. If its target does not cover the call, the rule does not apply.
- If no branch holds, the rule does not apply.
- Across rules, `ALLOW`, `LOG` and `SHADOW` branches wait. Only a `DENY`, `FORCE` or `ASK` of another rule beats them. The version 1 priority order does not change.
- `ssg rule sync` refuses a file rule with an `ALLOW` or `FORCE` branch.

Limits:

- 4096 entries per data block, and 2 MiB of entry text in all data blocks of one file (`V2_DATA_TOO_LARGE`).
- 512 bytes per entry.
- 64 data blocks per file.
- 16 branches per rule.
- 16 levels of parentheses.
- 8192 groups and 65536 conditions per file, shared by all its rules (`V2_TOO_COMPLEX`).
- 16 MiB of referenced data per file, where each rule counts a copy of each data block that it uses (`V2_TOO_COMPLEX`).

Grammar (from `v2parse.go`):

```
file        = [ "# version 2" nl ] { blank | comment | data | rule } ;
data        = ( "set" | "domains" | "prefixes" | "map" ) name "{" entries "}" nl ;
name        = lower { lower | digit | "_" } ;
entries     = { string } | { string "=" string } ;      (* a map uses pairs *)
rule        = "rule" id "{" nl { header | branch } "}" nl ;
header      = "enabled" ("true"|"false") | "priority" digits
            | "severity" ("error"|"warning"|"info") | "CATEGORY" id
            | "TAGS" tag { "," tag } | "RUN" string | "WEBHOOK" string
            | "CONTEXT" string | "AMBIENT" | exception ;
branch      = if-part { else-if-part } [ else-part ] [ "END" ] ;
if-part     = "IF" cond { "OR" cond | "AND" cond } body ;
else-if-part= "ELSE" "IF" cond { "OR" cond | "AND" cond } body ;
else-part   = "ELSE" body ;
body        = decision { "MESSAGE" string | "PROMPT" string | "SUBSTITUTE" string } ;
decision    = ( "ALLOW"|"DENY"|"ASK"|"FORCE"|"LOG"|"SHADOW" ) [ target ] ;
cond        = version 1 expression, plus these atoms:
              [ "NOT" ] field [ "NOT" ] "IN" "@" name
            | [ "NOT" ] field [ "NOT" ] "HOST_IN" "@" name
            | [ "NOT" ] field [ "NOT" ] "UNDER" "@" name
            | [ "NOT" ] field [ "NOT" ] "MAP" "@" name operator string ;
```

Each error has a code in brackets, such as `[V2_MISSING_END]`. For the codes and their fixes, see the Rule Errors page at docs.sigmashake.com/rule-errors.

## Exceptions (per-rule waivers)

Exceptions whitelist specific inputs from a rule. They use an industry-standard
reason taxonomy (Wiz / Prisma Cloud / SOC 2 / NIST 800-30), carry mandatory
audit metadata (who, why, when), and support automatic expiry so stale waivers
cannot accumulate silently.

### Reason taxonomy

| Reason code | Meaning | Expiry | Approver |
|---|---|---|---|
| `false_positive` | Rule misfires; not a real violation | optional | optional |
| `accepted_risk` | Known violation; business chose to accept | **required** | **required** |
| `compensating_control` | Alternative control mitigates the risk | **required** | **required** |
| `mitigated` | Risk reduced by other means | **required** | optional |
| `not_applicable` | Rule scope doesn't fit this context | optional | optional |
| `wont_fix` | Acknowledged, no remediation planned | optional | optional |
| `temporary` | Time-boxed bypass while remediation in flight | **required** | optional |
| `deprecated_path` | Code/asset slated for removal | **required** | optional |
| `maintenance_window` | Active during a defined operational window | **required** | optional |
| `vendor_dependency` | Upstream/transitive — can't fix locally | **required** | optional |

### EXCEPTION block syntax

```
rule block-curl-insecure {
  priority 100
  DENY execution
  IF command CONTAINS "curl --insecure"
  MESSAGE "blocked — TLS verification disabled"

  EXCEPTION internal-mirror {
    REASON false_positive
    JUSTIFICATION "Internal mirror uses self-signed cert by design"
    CREATED_BY "alice@example.com"
    IF command CONTAINS "internal-mirror.example"
  }

  EXCEPTION q4-migration-window {
    REASON accepted_risk
    JUSTIFICATION "Vendor SDK 2.x relies on legacy CA chain; SDK 3.x lands Q1 2027"
    CREATED_BY "ops@example.com"
    APPROVED_BY "vp-eng@example.com"
    EXPIRES "2027-03-31T00:00:00Z"
    IF command CONTAINS "legacy-sdk-cli"
  }
}
```

**Fields:**
- `REASON` — one of the codes above (required)
- `JUSTIFICATION` — free text, min 10 chars (required)
- `CREATED_BY` — actor identity (required)
- `CREATED_AT` — ISO-8601 date (optional; defaults to file load time)
- `EXPIRES` — ISO-8601 date OR relative duration like `30d`, `6M`, `1y`
- `APPROVED_BY` — required for `accepted_risk` and `compensating_control`
- `LAST_REVIEWED` — optional ISO-8601 review timestamp
- `SOURCE` — set automatically when ingested from a remote feed
- `NOTE` — optional Claude-readable rationale
- `IF` / `OR` / `AND` — match conditions using the same DSL as rules. **Omit
  all conditions for a rule-wide waiver** (suppresses every match of the rule).

### CLI

```
ssg exceptions list [--rule=ID] [--json]
ssg exceptions reasons [--json]
ssg exceptions add <rule-id> --reason=R --justification=TXT
                  [--expires=30d] [--approved-by=NAME]
                  [--match-field=command --match-op=CONTAINS --match-value=…]
ssg exceptions revoke <rule-id> <exception-local-id>
ssg exceptions extend <rule-id> <exception-local-id> --expires=30d
ssg exceptions review <rule-id> <exception-local-id>
ssg exceptions expire-check [--json]
ssg exceptions audit <rule-id> [--limit=N] [--json]
```

### Remote exception sources

A source-of-truth feed can push exceptions into SSG over HTTPS. Useful for
fleet-wide compliance team mandates, vendor advisories, and break-glass
workflows. The feed returns JSON of shape `{"exceptions": RuleException[]}`
or a bare array; each item must include `rule_id`.

```
ssg exceptions sources add corp-waivers https://compliance.example/exceptions.json \
  --auth=bearer:$(cat ~/.config/sigmashake/feed.token) \
  --interval=3600
ssg exceptions sync               # pull every configured source now
ssg exceptions sync --source=corp-waivers --json
```

Auth strategies:
- `bearer:<token>` → `Authorization: Bearer <token>`
- `header:<Name>=<Value>` → arbitrary single header
- omit for unauthenticated feeds

ETag is recorded and replayed (`If-None-Match`) — feeds returning 304 are a
no-op. Each ingested exception is recorded in the audit log with
`action=imported` and `source_id=<feed-id>`.

### Audit trail

Every create / extend / revoke / review / import / expire event appends a row
to `exception_audit` keyed by `rule_id` + `exception_id`. Query it via:
```
ssg exceptions audit <rule-id> --json
```

The evaluator surfaces suppressions via `EvalResult.exception_applied` so the
top-level audit log captures **which rule was bypassed and why** every time a
waiver fires:
```json
{
  "decision": "allow",
  "exception_applied": {
    "rule_id": "block-curl-insecure",
    "exception_id": "block-curl-insecure/internal-mirror",
    "reason": "false_positive"
  }
}
```
