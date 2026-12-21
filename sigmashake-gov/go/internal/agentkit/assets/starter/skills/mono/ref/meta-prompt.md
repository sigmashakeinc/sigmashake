# Meta-Prompt Synthesis (Prerequisite 2)

Load this file when you synthesize the meta-prompt. This is **every goal-driven `/mono` run**. The
typical workflow has these steps:
1. The user gives `/mono <initial goal prompt>`.
2. You expand the raw prompt into a compact, structured **meta-prompt**.
3. You adopt it as your binding self-enforced goal.
4. You run the gated pipeline (Phases 0-7) against it.

You do **not** arm `/goal`. It is a UI command, not a skill. If you call it through the Skill tool, it
gives an error. Only the user can type it. The meta-prompt binds you in the same way in all cases
(see SKILL.md Prerequisite 3). The meta-prompt is the single source of truth of the run. Phase 1 scope,
Phase 2 design + FMEA, and the Requirement of the final report all come from it.

## Procedure
1. **Pre-flight the raw goal (optional).** If your project has a prompt linter, run it on the raw goal. Its output is an input. It is not the spec. Fail open.
2. **Read the raw goal once.** Capture the intent. Do not open impact-set files. That is the work of the
   read-only scope subagent of Phase 1.
3. **Take constraints from the context that you already hold.** These are the invariants of this skill,
   `CLAUDE.md`, and the apparent surface. Do **not** spend reads to derive them again.
4. **Fill the 10 fields below**, compactly. If a field has nothing to say, write an explicit `none`.
5. **Emit it, adopt it automatically, and go straight into Phase 0.** There is no separate approval
   gate. The single Phase 2 `AskUserQuestion` (from the Open-questions field) is the one human
   checkpoint. If a field is really uncertain and the answer changes what you build, put it in Open
   questions. Otherwise, pick the obvious default and record it.
6. **If the scope changes during the run, update the meta-prompt** (and any `/goal` that the user
   armed). Then the durable state stays true.

## Template
```
META-PROMPT
Objective:            <one sharpened sentence — the goal, de-fuzzed>
Acceptance criteria:  <testable bullets; what "every gate green" means FOR THIS goal>
  - <criterion 1>
  - <criterion 2>
Likely affected:      [<a>, <b>]   # initial guess; Phase 1 refines
Invariants in play:   [tdd-no-regression · <project invariants> · …]
Risk hotspots:        <FMEA seeds — what could break, specific to this change>
Out of scope:         <explicit non-goals; the fence against scope creep>
Open questions:       <uncertainties → fold into the single Phase 2 AskUserQuestion>   # or: none
Assumptions:          <first item: the run work-id `run-<yyyymmddThhmm>-<6hex>` (SKILL.md Phase 5.5). Then the `preflight:` line and the `route:` line (if step 1 ran). Then the forks you resolved yourself — the reading the wording + surrounding code most directly support; state each, don't build for the other readings>
Follow-ups:           <closure-queue seed: pre-existing bugs / perf / behaviour the Objective doesn't need — Phase 5.5 fixes each one after the primary land unless a closed-list blocker applies; never fixed or dropped silently>   # or: none
/goal string:         <the directive the user COULD type as /goal; you self-enforce it regardless — never invoked>
```

## Synthesis rules
- **Clarify. Never invent.** Expansion means that you sharpen the intent and show the constraints that
  are already in force. Do not add features, surfaces, or "nice-to-haves" that the user did not ask
  for. Each acceptance criterion must trace to the raw goal or to an invariant that is in force.
- **Out-of-scope is mandatory** when the goal is broader than one change can land. Name what you do
  *not* do. Then scope creep is visible. Mark each entry `(user: "<quote>")` or `(inferred)`. Only user-quoted entries can justify `BLOCKED` reason 6.
- **Stay lean.** The meta-prompt is a spec, not an essay. It stays in the context of the orchestrator
  as the standing directive (Token Discipline). Keep it to the 10 fields.
- **Invariants are a checklist, not prose.** List only the guardrails that this goal touches. Then the
  coverage and release checks of Phase 6 are expected, not found late.
- **Test surface goes here.** If the Objective changes behavior, say so in Invariants
  (`tdd-no-regression`). Phase 1 loads `ref/coverage.md` when an affected package has a coverage command.

## Standing directives every meta-prompt binds
These directives also bind the `constraints` of every dispatched slice. The main loop is never a dispatched slice.
- **Completion.** The run is autonomous. The user cannot answer during the task. Thus "Shall I…?"
  blocks the work. If an action is reversible and the Objective already covers it, do it. Stop only at the Phase 2 `AskUserQuestion`. An outward or irreversible action that the user did not ask for is a `BLOCKED` reason 2 item: skip that item and do the rest. Before you end a turn, a plan or an unasked question means that the work is not done.
  Act with tool calls instead. The run does not end while a `FIX-NOW` follow-up is open (Phase 5.5). The run ends only at the Final Report with `FIX-NOW` open = 0. Each leftover item is `BLOCKED` with a closed-list reason and a pointer. A command
  that changes state needs evidence for that action.
- **Scope = deliverable.** The acceptance criteria are the whole deliverable. Never narrow them, widen
  them, or swap them. Keep the primary slices focused: do not widen the primary diff. Put unrequested
  bugs, performance problems, and behaviour in `Follow-ups`. Phase 5.5 fixes them after the primary land,
  unless a closed-list blocker applies. If the goal is ambiguous, use the most direct reading and
  record it in `Assumptions`. If a part is blocked, finish the rest and say what you left out.
- **Tests sized to the task.** Commit tests only where the acceptance criteria or the own convention of
  the package call for them. Size them like the neighbouring test files. Do not commit scratch checks.
  The test-value ladder (`ref/coverage.md`) decides the proof of each behavior change.
- **Surgical edits.** Make in-place edits and not whole-file rewrites when the result is the same. A
  rewrite costs about 5× the output tokens.
- **External facts.** Tag fast-moving facts with `external-fact:` in Risk hotspots and send them to the
  Phase 2.5 research. These facts are: an upstream version, a vendor or store policy, a CVE, and a
  post-cutoff SDK surface. A fact with no citation is `UNVERIFIED`. Never state it with confidence.
- **Batching.** List what you need next. Then request, in one tool-call turn, every item that does not
  depend on the result of another item.
- **Progress + prose.** State the start of each phase in one line. Close with a recap that stands on its
  own: the Final Report. Do not use mannered prose. Use direct statements, not metaphor or flourish.
- **Compaction.** If auto-compact fires, preserve these items:
  - difficulties and how you resolved them;
  - approaches that you tried or dropped, and why;
  - the exact META-PROMPT block;
  - the current phase and every gate verdict so far;
  - open or promised items;
  - details that are hard to reconstruct (SHAs, coverage %, paths, board work-id);
  - the follow-up queue file `<run-state-dir>/followups.md` (Phase 5.5).

  Keep the wording of the user verbatim. Condense your own reasoning to conclusions. (This extends
  the compaction contract of SKILL.md.)
- **STE.** Write documentation and instructions in ASD-STE100 (`ref/simple-english.md`).

## How it threads into the pipeline
- **Phase 1 (Scope):** `Likely affected` is the seed for the blast-radius map of the scope subagent. The
  subagent confirms or corrects the list. A coverage command in an affected package decides if `ref/coverage.md` loads.
- **Phase 2 (Architecture):** `Risk hotspots` are the seed for the FMEA. `Open questions` are the single
  `AskUserQuestion`. `Acceptance criteria` + `Out of scope` bound the design.
- **Phase 3 (Implement):** The standing directives and the current `Assumptions` go in the `constraints`
  of every dispatch. Each engineer returns `assumptions:` + `follow_ups:`. The orchestrator merges
  `assumptions:` back into the meta-prompt and `follow_ups:` into the follow-up queue (Phase 5.5).
- **Reporting:** The `Objective` is the **Requirement** line of the final report. The acceptance
  criteria are the pass/fail checklist that the gates attest against. `Assumptions` has its own report
  line. `Follow-ups` is the closure ledger (found · fixed with SHAs · `NOT-A-DEFECT` with evidence · `BLOCKED` with reason · `FIX-NOW` open = 0).

## Ambiguity handling
- **Underspecified goal** ("make onboarding better"): Synthesize the most defensible Objective. Put the
  real forks in **Open questions**. Let the Phase 2 `AskUserQuestion` resolve them. Do not stall before
  Phase 0.
- **Goal that violates an invariant** (for example, a default call to a host the user did not set): The meta-prompt names the conflict in Risk hotspots. The Objective
  changes to the compliant intent. If the goal *is* the violation, show it as the first Open question.
  Do not build it silently.
- **Multi-product goal:** List every product in `Likely affected`. Phase 2 gives each product a disjoint slice.

## Worked example
Raw goal: `/mono add a --json flag to the export command`
```
META-PROMPT
Objective:            The export command prints its result as JSON when the user passes --json.
Acceptance criteria:
  - `export --json` prints valid JSON with the same fields as the table output.
  - Without the flag, the output does not change.
  - The tests for both modes pass.
Likely affected:      [cli]
Invariants in play:   [tdd-no-regression]
Risk hotspots:        field drift between the table and the JSON; exit code on a write error.
Out of scope:         other output formats; a config option for the default.
Open questions:       none
Assumptions:          work-id <run id>; the JSON field names follow the table headers
Follow-ups:           none
/goal string:         add a --json flag to the export command
```
