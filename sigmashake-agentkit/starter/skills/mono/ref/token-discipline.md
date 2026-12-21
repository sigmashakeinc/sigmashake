# /mono — Token Discipline (full detail)

SKILL.md keeps a short summary. This file holds the full text. Load it when you tune context, tool output, compaction, or cache use.

## ⚡ Token Discipline — keep the orchestrator LEAN *(this is what makes the pipeline cheap; honor it every phase)*
The cache_read of the persistent context is the dominant cost. Every turn re-reads the whole context. So **the orchestrator must hold decisions, anchors, and gate verdicts. It must never hold raw material.** Raw file contents and full command logs belong in disposable subagent contexts, not in yours.
- **Delegate reading.** Do not open the impact set yourself. A read-only scope subagent returns a compact blast-radius map: `AFFECTED_SUBPROJECTS`, `file:line` anchors, and the test surface. It does not return the file bodies. Use an `Explore`/cartographer in portfolio tranche `Claude Haiku`, unless the risk profile needs the implement/lead tranche. You open **at most ~2 pivotal files** on which the design depends.
- **Delegate implementation. Gate on the return. Do not re-read.** Engineers edit in their own context. They return a **structured summary** (files changed, typecheck exit; the test and coverage `total:` results come from the Phase 4 final loop). Gate on that summary and the exit code. **Never re-read a file that a subagent reported as changed** to "verify" it. Edit/Write already give an error on failure, and the harness tracks file state.
- **Lean tool output.** Big outputs never enter the context whole. For the full test run, use grep/tail on the pass/fail summary. For coverage, read only the `total:`/threshold line. For `git diff`, use `--stat`, not the full diff. For `ssg debug` snapshots, record the verdict line, hash, or failing stage, and drop the body. A log of 40k tokens that stays in context is re-read on every later turn.
- **Read once. Load refs on demand. Check the context budget.** Do not re-read to verify. Do not re-read `package.json`, `CLAUDE.md`, or any source in the run. Heavy past runs re-read files 4–8 times, which is pure waste. The integration refs below load **only** when their surface is in scope. Do not carry them in context otherwise. If your context gets near the cache ceiling, the design is wrong. You are hoarding raw material that belongs in a subagent. Summarize and discard before you continue. Do not use a 1M window to hide the hoarding.
- **Watch the context near 300,000 tokens.** Expect an automated context-threshold nudge when you get near it. Use the nudge as a prompt to summarize and discard, as above. Do not try to pre-empt it by guessing a script path. The nudge never ends the run. If the 5.5 queue has open `FIX-NOW` rows, summarize, discard, delegate, and continue the waves. Hand off only when `FIX-NOW` open = 0 or every remaining row is `BLOCKED` with a closed-list reason.
- **Protect the prompt cache. It is the cheapest token in the run.** A cached_read costs about **0.1×** the input price. Output costs about **5×**. A preserved cache is worth more than any one trimmed read. These actions break the cache and force a full re-prefill of the *whole* conversation: `/model`, `/effort`, toggling **Fast mode**, `/compact`, and expiry (**1h** on a subscription session; 5min on an API-key session, which `ENABLE_PROMPT_CACHING_1H=1` can extend). So set the tier once at launch (Prerequisite 0). When turns go wrong, prefer **`/rewind`**. It drops only the final turns, keeps every earlier turn **cached**, and costs nothing. `/compact` rewrites and re-prefills everything. **`/compact` has exactly one good trigger:** you leave the keyboard and the 1h cache will expire anyway. Compact *while the cache is still live*, then walk away. Between two unrelated runs use **`/clear`**, never `/compact`.
- **Noisy commands: quiet flag, then subagent, then truncation backstop, in that order.**
  1. Make the command emit less: `--reporter=dot`, `-q`/`--silent`/`--quiet`, `--no-progress`, `git diff --stat`, `--json` piped to one `jq` field.
  2. Send a genuinely verbose job (full suite, broad audit/sweep) to a **subagent**. It has its own context, and only the verdict returns. Pin the explore tranche (`haiku`) for mechanical jobs. Pin the implement tranche (`sonnet`) where coding judgment is necessary. Use `opus` only for named leads, the spec subagent, and risky reviews. Send verbose test and build output to the log-digest subagent (haiku, `low`).
  3. `BASH_MAX_OUTPUT_LENGTH` is the **backstop, not the plan**. Output past it (~30,000 chars) goes to a file. Only a preview and the path stay in context. A quiet flag never replaces a gate. A gate never replaces a quiet flag.
- **Compaction contract for a long run.** If auto-compact starts in the middle of the pipeline, the run must survive it. Keep these items:
  - the **meta-prompt** (Objective and acceptance criteria)
  - the **current phase and every gate verdict so far**
  - `AFFECTED_SUBPROJECTS`
  - the **dispatch table** (`subagent_type` and model for each slice)
  - the coverage baseline
  - the commit SHAs
  - the follow-up queue file `<run-state-dir>/followups.md` (Phase 5.5)

  The full preservation list is in the standing directives of `ref/meta-prompt.md`. Discard file bodies, full command logs, and superseded diagnosis. State this preservation set **in the run**. Do **not** add a "Compact instructions" section to `CLAUDE.md` (rules-over-prose: that file loads in *every* session). `/autocompact 200k` starts the safety net again if it was disabled (needs Claude Code ≥ v2.1.221).
- **Tokenomics stack. Use every technique that applies.**
  - **Agent OS** is the front door for SSG codebase context. Consult `freshness` → `search-route` → `search`/`explain`/`diagnose` before graphify/oracle. MCP: `agent_os_freshness`/`agent_os_search_route`/`agent_os_search`/`agent_os_explain`/`agent_os_diagnose`. If the daemon is down, record `agent-os: unavailable — <reason>` and continue. Never fake a consult. Never block on it.
  - **Graphify.** For any codebase question, run `graphify query|path|explain` first (a scoped subgraph is much smaller than raw grep/Read).
  - Prefer it over grep/find/Glob for TS symbol lookups.
  - **Ponytail / minimal-code ladder** (`ref/minimal-code.md`): the fewest tokens is the code that you never write.
  - Every token of a `/mono` run is tracked.
  - **Cost-impact priority (spend attention in this order): model selection → tokens in context → turn count/session length → prompt-cache management.**
