# ref: Trace-Debug Discipline — reproduce/instrument/prove playbook

Load this for: a bug-fix, regression, crash, flaky, or perf-diagnosis run; a Phase-4 test failure that needs
diagnosis; or any forensics (live or post-hoc).

## 1. Reproduce first
You cannot verify a fix that you cannot reproduce. Reproduce **yourself** on the matching control surface
(the running service or the shipped app). Never
give the repro to the user. Record `repro: <command>` + the observed failure (rung 5). Does it not fire on the first
try? Force it: synthesize the trigger, tighten the timing, ordering, or load, and instrument until it fires. Only
after a genuine attempt: `repro: NOT-REPRODUCED — <what was tried>` ⇒ **diagnosis-only** until it fires.
Never make a blind fix. Put this block on every
bug/regression/crash/flaky/root-cause dispatch prompt.

## 2. Hypothesis bisect
Start the first hypothesis from real signal, not a guess: `ssg debug rca --markdown`, `graphify query
"<symptom>"`, Agent OS `diagnose`, or git history (`git log -p --follow`/`git blame`) on the implicated
`file:line`. Ask "why" until you name the *mechanism*. A plausible but unconfirmed cause can be
unanimously wrong while the real cause is one subsystem away. Confirm the mechanism before any
redesign. Eliminate with runtime evidence, not by re-reading harder. After the 3 probes of the Debug Budget,
write ONE hypothesis and test it directly (patch + rerun, or a targeted probe). **Refuted ⇒ revert what
it motivated.** A guard, nil-check, or retry that you keep to test a wrong hypothesis is a hedge, not a fix.

## 3. Instrument, don't guess
| Tool | Yields | Token rule |
|---|---|---|
| `ssg debug rca --markdown` | root-cause report: hypotheses+evidence+`trace_id` | record `id`+verdict, drop body |
| `ssg debug follow` (bg) | streaming JSONL frames, live eval path | verdict line only; kill before Phase 5 |
| `ssg debug snapshot ssg://frames/<trace_id>` | per-stage timeline | pull only the failing stage |
| `ssg debug analyze-sessions --last=24h` | retry-loop/blind-build/state-speculation flags | act before the 3rd retry |
| Agent OS `diagnose` | pre-computed codebase diagnosis | front door before graphify/oracle |
| graphify `query`/`path`/`explain` | scoped subgraph | prefer over raw grep |
| `ssg debug profile --seconds N --json` | Bounded profile of a live app: slow routes, Go hot functions, SPA main-thread lag, poll findings | Read the summary JSON. Do not read the trace file. |
| `ssg debug profile compare <A> <B> --json` | Before/after deltas per route, Go function, and client | Read the deltas only. |

## 4. Runtime forensics vs trace forensics
**Runtime (live):**
1. Capture a real artifact (profile/heap/trace) while the app runs. For slowness, capture with `ssg debug profile`. Open the trace file (see `trace_path` in the summary) in the Firefox Profiler by drag and drop. The file stays local. Never upload it.
2. Reduce it to the smoking gun.
3. **Prove** the mechanism with a live probe or hotfix before you believe it.
4. When it is confirmed, hand back to §2.

**Trace (post-hoc):** the capture already exists. Never run it again.
1. Identify its format.
2. Dump it to a queryable form (use the own reader of the tool).
3. Query the hottest frames, the retainer chain, or the blocked thread.
4. Attribute it to `file:symbol:line` with the own symbols of the artifact. If it is unmapped, say so plainly.
5. Confirm it against a paired before/after capture. If there is none, label it the "strongest hypothesis supported."

## 5. Evidence ladder
| Rung | Meaning | Here, concretely |
|---|---|---|
| 1 | You said so | A claim with no pointer — worthless alone |
| 2 | Pointed at file:line | Cited the code, didn't run anything |
| 3 | Walked the failure step-by-step | Traced the call/data path by reading, not executing |
| 4 | Ran it | Gate-wrapped test/command with an exit code — `<project test command>`, `go test`, a root-cause report `id` |
| 5 | Reproduced live | Fired in the running app/daemon — `ssg debug follow` frames, a live probe, a confirmed hotfix |
A "verified", "fixed", or "passes" claim needs a rerunnable pointer at rung ≥4. Otherwise label it `unproven`.

## 6. Confidence tiers + mandated phrasing
| Tier | When | Phrasing |
|---|---|---|
| Direct citation | Read the exact code/log/doc stating it | "because…", "designed to…" |
| Convergent indirect evidence | ≥2 independent signals agree | "the evidence indicates…" |
| Inferred, explicit chain | Reasoned from adjacent facts, chain stated | "appears to…", "likely…" |
| Speculative | One weak signal or none | "possibly…" — flagged explicitly |
| Unknown | Not established | say so — never round up |
Code is never evidence of its own intent (a function named `validateX` is not proof that it validates). A
skipped search is never evidence of absence. A null result from a search that you DID run is a finding.

## 7. Verification
Verify the real artifact, never a proxy. "It compiles", "the function exists", and a self-report are not
verification. If verification fails, suspect the **observation method** first (wrong probe, stale cache,
wrong control surface). Do this before you conclude that the fix failed. Script the check so that a reviewer can rerun it
verbatim. A passing unit test shows that the tested branch behaves as coded. It is not proof that the bug is absent
elsewhere. State that difference. Do not overclaim "the bug is fixed."

## 8. Delivery
Stage the failing repro **before** the fix, so the diff tells the story (it fails for the intended reason →
fix → it passes). Sequence verifiable units: the smallest diff that you independently showed to work. Do not make one large
unverifiable patch. Skip a bad test (mocks-only, timing-dependent, expensive infra) and say so:
`no-test: <why>`. A bad test that passes trivially is worse than an honest gap.
