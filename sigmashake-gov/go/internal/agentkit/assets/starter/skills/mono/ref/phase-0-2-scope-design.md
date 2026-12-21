# /mono — Phases 0, 1, 2, 2.5 (full detail and gates)

SKILL.md keeps a short summary of each phase. This file holds the full text and the gate lists. Load it at the start of Phase 0.

## Phases (Gates Must Pass)
### 0. Signal Capture *(before Phase 1; skip if fresh session with no prior failures)*
Emit at start: `ssg mono progress --run <work-id> --phase 0 || true`.
*(bug-fix / regression / crash / flaky / perf-diagnosis run)* Reproduce the failure yourself on the matching control surface before Phase 1. Never hand the repro to the user (`ref/trace-debug.md` §1).
**Gate:**
- Signal capture is run. The pack/probe output is recorded (or noted as null/empty).
- *(bug-fix / regression / crash / flaky / perf-diagnosis run)* `repro: <command>` and the observed failure are recorded (rung 5). Or `repro: NOT-REPRODUCED — <what was tried>` is recorded. In that case the run does diagnosis only, until the repro fires.
### 1. Scope & Risk
Emit at start: `ssg mono progress --run <work-id> --phase 1 || true`.
**Dispatch a read-only scope subagent.** Use an `Explore`/cartographer in portfolio tranche `Claude Haiku`, unless the risk profile needs the implement/lead tranche. It first queries Agent OS (`freshness` + `search-route`). Agent OS is the front door to SSG context, before graphify/oracle. If the daemon is down, record `agent-os: unavailable — <reason>`. Then the subagent maps the impact set and returns a compact blast-radius map. Do not open the impact set yourself (Token Discipline). The orchestrator opens at most ~2 pivotal files. The impact set is the files whose symbols or text the diff will touch. List the transitive dependents. Do not open them, unless you suspect a type break.
**Gate:**
- `AFFECTED_SUBPROJECTS: [...]` is enumerated.
- **The hard spec is classified.** The scope subagent returns `hard_spec: yes` or `hard_spec: no`. `yes` means that the change spans 3 or more packages or services, or changes a core state or concurrency schema.
- **Agent OS is consulted first.** The scope subagent ran `freshness` + `search-route` (the front door to SSG context) and recorded the index freshness in the blast-radius map. Or it recorded `agent-os: unavailable — <reason>` (honest, non-blocking).
- The orchestrator opened ≤2 pivotal files.
- The blast-radius table is written with `file:line` anchors.
- The test surface is enumerated as test file paths.
- **Test surface and coverage baseline are determined (when the package has a coverage command).** Record the test surface of the impact set. Load `ref/coverage.md`. Record the coverage command of each affected package. Capture its **baseline** total for the Phase 4 no-regression check and the Phase 5 before→after report. If the package has **no** coverage command, record `coverage: no command — ladder proof only`. The team need not wire one.
- **A `sources_consulted:` line is appended to the blast-radius map.** It has one entry for each evidence category (agent-os · graphify/oracle · git history · root-cause report · logs), marked found / empty / skipped-with-reason. A null result is a finding. A skipped search is never evidence of absence.
### 2. Interview & Architecture
Emit at start: `ssg mono progress --run <work-id> --phase 2 || true`.
Batch all open questions (the Open-questions field of the meta-prompt) into a single `AskUserQuestion`. Show the design and the FMEA together in the same turn. Skip worktree isolation (part of Phase 5) if the diff is <100 LOC or frontend-only.
**Gate:**
- Exactly one `AskUserQuestion` is emitted, and it holds every open question.
- The FMEA table is present with the columns `Mode | Effect | Detection | Mitigation`.
- The user response is received and acknowledged.
- **The agent team is named** (Prerequisite 4) by the routing precedence. The lead of each `AFFECTED_SUBPROJECT` is the owning agent of the project. Or a specialized agent is newly authored under `.claude/agents/` (file ≤15k tokens, description ≤180 bytes). State the exact `subagent_type` for each slice. Do not use `general-purpose` / `claude`.
- **The bounded dispatch contract is recorded** for every slice. It holds: role, `portfolio_tranche` (`Claude Haiku`/`Claude Sonnet`/`Claude Opus`), model/model override (or the honest reason that it is unsupported), task class (`explore`/`implement-small`/`implement`/`review`/`lead`), task, scope, edit policy, constraints, expected output, and return shape.
  - Record the projected specialized-agent portfolio by family tranche for each slice. The implement tranche is Claude Haiku for an implementation slice that meets the Haiku criteria, and Claude Sonnet otherwise. Every Haiku slice gets a Sonnet review. The named leads are dispatch/integration-only standing exceptions (Claude Opus). Architecture slices use Claude Sonnet. The explore tranche (Claude Haiku) is for Explore/search/scope.
  - Edit-capable slices have disjoint write scopes before Phase 3.
### 2.5 Deep research *(mandated when the plan rests on an external fact)*
Emit at start: `ssg mono progress --run <work-id> --phase 2.5 || true`.
Load `ref/external-review.md` before you dispatch the research subagent. Dispatch `haiku` (explore tranche), or `sonnet` if the task needs judgment. The subagent uses WebSearch/WebFetch. It returns each fact with its source URL. A fact without a URL is `UNVERIFIED`.

**Deep research is not optional when the plan depends on a fact about the outside world.** Examples: an upstream version/release, a vendor or store policy, a CVE, an SDK/API surface after the knowledge cutoff, or "is this still the recommended approach". Do not assert the fact from memory. A stale external assumption in a plan is the failure that this step prevents.
Phase 3 dispatch never waits on this phase.
**Gate:**
- **Any external fact on which the plan depends carries its source URL into the report. Or it is labelled `UNVERIFIED`.** Never turn an uncited research claim into a confident assertion.
