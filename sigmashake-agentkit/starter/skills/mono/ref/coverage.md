# ref: Coverage — test-value ladder + keep existing coverage

**No percent target.** Do not add a percent gate anywhere. A package below 90% (or any percent) does not arm a backfill.

**1. Test-value ladder.** Each behavior change (feature or fix) carries ONE proof. Use the first rung that can hold the proof:
1. **Static rule.** A type, a schema, or a lint rule makes the defect impossible. Write the rule. Write no test.
2. **Existing test.** Extend a case, or add a row to a table test, in the test file that already covers the code.
3. **Property or fuzz test.** One test replaces a group of example tests.
4. **New example test.** Write one case for each behavior. Do not write one case for each branch or each input value.

A bug fix stages a failing repro first, on rung 2, 3 or 4 (`repro:` or `no-test: <why>` stays). A proof on rung 2, 3 or 4 is written before the code and fails on the old code. The proof covers the changed behavior and its error path when the change adds one. A docs-only, config-only, or deletion-only change needs no proof. State the rung of each proof in the structured return (`proof: rung <n> — <path or rule id>`).

**Test budget.** For each project in a change, the added test lines are at most `max(60, 1.5 × added source lines)`. The check is advisory until the user starts the ratchet. A finding goes to the reviewer of the slice.

**2. Keep existing coverage (no regression).** Do not delete, skip, or weaken an existing test, unless the code that it tests is deleted. One exception: a test case that the admit check reports as an exact duplicate (rule TA-2) can be removed in a reviewed land. Keep one copy. Do not lower or remove a coverage threshold that a package config already sets (a vitest `thresholds` block, `bunfig.toml` `coverageThreshold`, a Makefile or script check). Those thresholds stay in force as they are.

**Run discipline.** Slices write the proof of each behavior change (Phase 3). Coverage is measured once, in the Phase 4 final loop, only when an affected package has a coverage command (below). It is an all-core instrumented full-test pass. It is the heaviest single burst in the pipeline. Run it **serially**, wrapped in the project's build gate.

**Pass condition.** The package's own configured threshold passes AND the total is not lower than the Phase 1 baseline (when Phase 1 recorded one). A drop, or a failed configured threshold, is a Phase 5.5 `FIX-NOW` item. A package with no coverage command: record `coverage: no command — ladder proof only`. This is not a gate failure. The team does not have to wire a command.

Each package defines its own coverage command (for example `bun test --coverage`, `go test -cover ./...`, `pytest --cov`). Run that command.

**Token rule:** read only the `total:` line or the threshold-summary line of a coverage run. Never keep the full per-file coverage table in orchestrator context.

**Coverage helpers are optional.** Use a read-only coverage analyst to fix a drop or a failed threshold. Do not dispatch one to backfill. A drop that persists is `BLOCKED` only by closed-list reason 7 (per-item anti-loop cap reached), with the package and both totals as evidence. Fail closed on test results. Never fake green. Never lower a configured threshold. Never delete, skip, or weaken a test to keep a number.
