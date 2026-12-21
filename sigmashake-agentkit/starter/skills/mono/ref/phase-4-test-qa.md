# /mono — Phase 4 Test + QA (full detail and gate)

SKILL.md keeps a short summary. This file holds the full text and the gate list. Load it at the start of Phase 4.

### 4. Test + QA
Emit at start: `ssg mono progress --run <work-id> --phase 4 || true`.
**Final loop (the test runs of the run, all in this phase).** Slices wrote tests and ran the slice check only (Phase 3). The final loop is three named runs: (a) ONE `<project test command>` pass over the whole run diff (diff-selected); (b) the coverage command of each affected package that has one, gate-wrapped (below); (c) the repro proof of each bug-fix on the old code (a scratch copy). Also run `npx gts fix`, and (if a `package.json` dependency changed) `pnpm audit --audit-level=high` in one message. They are independent. `gts fix` runs check internally. Do not run `gts check` separately.
- **Budget: 120 s wall.** The runner runs the selected groups in parallel by project. The run waits for every result. Never skip a group.
- Run (c) proves each bug-fix repro: it fails on the old code and passes on the new code. Run (b) measures coverage when an affected package has a coverage command.
- A failure goes back to the owning slice as a `FIX-NOW` row.
- Before the pass, bring in each project that a selected test reads. In a `--project` worktree run `wt widen <project>`, one call for each project (a partly present project too). A case that fails on a missing path of another project is an environment failure: bring in that project, run the pass again, and give no `FIX-NOW` row.
- Run the full test suite only for paths that the changed-file selector cannot map.

A narrower run (`bun run <x>:test`, a coverage pass) is **not** gated internally. **Capture only the pass/fail summary line into the context, not the full log** (Token Discipline). Give any narrower run a quiet reporter (`--reporter=dot`, `-q`, `--silent`) inside its gate wrapper. Give a genuinely verbose job to a subagent, so that only the verdict returns. `BASH_MAX_OUTPUT_LENGTH` is the backstop, not the plan.
Triage paths (REQUIRED before you search the code):
- After the 3 probes of the Debug Budget: write ONE hypothesis, then instrument (`ssg debug follow`). Do not guess further. See `ref/trace-debug.md` §§2–4 for runtime-vs-trace forensics. `inconclusive` or wrong-surface is not a pass. If verification fails, suspect the observation method first.

**Coverage — test-value ladder + no regression (when the package has a coverage command).** In the final-loop pass (not per slice), run the coverage command of the affected package **gate-wrapped and serially** per `ref/coverage.md`. Pass = the package's own configured threshold passes AND the total is not lower than the Phase 1 baseline (when Phase 1 recorded one). Read only the `total:` line. A drop or a failed configured threshold is a `FIX-NOW` item (Phase 5.5). A package with no coverage command: record `coverage: no command — ladder proof only`. This is not a gate failure. Report `BLOCKED` (reason 7) only at the anti-loop cap, with the package and both totals (no fake green).

**Test admission (advisory in the report period).** The command has no root script, because a change of the root `package.json` selects tests in every project. Record the last line (`admit: <n> finding(s) ...`) as the verdict. Give each finding line to the reviewer of the slice that wrote the test. A TA-2 or TA-3 finding with no reason is a BOUNCE to Phase 3. A TA-1 or TA-4 finding needs one sentence of reason in the Final Report. Exit 2 = record `admit: cannot check — <reason>`. When the user starts the ratchet, run it with `--strict`: exit 1 is then a gate failure.

**Over-engineering diff review (ponytail-review — `full`/`ultra`, `ref/minimal-code.md`).** Scan the diff of this run (`git diff --stat origin/main -- <paths of this run or wave>`, plus `git status --short -- <paths>` for new files, and targeted reads of new files only). Record a one-line **verdict**. Bounce the run back to Phase 3 if you flag any of these:
- a new dep that an installed dep, stdlib, or native code already covers;
- a new file/wrapper/adapter/util that duplicates existing code (rung 2 missed);
- a speculative abstraction for a need that does not exist yet (YAGNI);
- multi-line code that collapses to a clear one-liner without a loss of readability.

This review is advisory (over-engineering is judgment, not binary). But a flagged item with no justification is a Phase-3 bounce. It is not a ship. Never trade a requirement to clear a flag. Note "kept: <requirement>" instead.
**Code-quality ratchet.** Use the pack of Stage B again when `<project slice check command> --verify <dir>/slice-check.json --complete` exits 0 on the same tree. Run the command again only when that exits 1: run `<project slice check command> --out <dir>` one time on the merged run diff and read its verdict. The Phase 4 gate needs a complete pack: widen the tree with the printed `wt widen` command, run it again, and the `--complete` verify must exit 0 (exit 1 for a partial pack). Exit 1 goes back to Phase 3 and exit 3 records `incomplete`, as in the rules below. Read `ref/code-quality.md` for the flags, the exit codes, and the bounce rule.
**STE review (`ref/simple-english.md`).** Review the new or changed docs in the diff against the STE rule card. Record a one-line **verdict**. This is a checklist item, not a script.
**Gate:**
- The final-loop changed-file test pass reports 0 failures, every group result is in, and each bug-fix repro failed on the old code and passed on the new (plus the full test suite 0 failures for any path the selector cannot map). **OR** the diff has only docs/skills files plus dependency-leaf packages. A leaf package has no cross-package importers: its own suite is its full regression gate. In that case:
  - run the own suite of each touched package;
  - record the leaf justification in the report;
  - if there is any cross-package doubt, run the full test suite.
- **The over-engineering diff review is run** (`full`/`ultra` intensity). A one-line verdict is recorded for the report. Any flagged item is either justified or bounced back to Phase 3 (no requirement is traded for brevity).
- **Run the code-quality ratchet** (`ref/code-quality.md`). If the exit code is 1, bounce to Phase 3 and run it again. If the refactor cannot fit the scope, make a Phase 5.5 follow-up. If the exit code is 3, record `incomplete`. Record a one-line verdict.
- **Run the STE review of the new or changed docs in the diff.** Record a one-line verdict for the report (`ref/simple-english.md`).
- **The format check of the changed files passes, before the land.** Run the project formatter in check mode on the changed files. Fix the files (`--write`), then commit them. The land verify runs a format ratchet on the same files. A format miss fails the land with exit 5 after a long queue wait.
- `npx gts fix` produces an empty diff after one run.
- If applicable, `pnpm audit --audit-level=high` exits 0.
- The root-cause report `id` is recorded if a failure was triaged. The background `ssg debug follow` is stopped (`pgrep -f "[s]sg debug follow"` is empty). A `pgrep -f` pattern must use the bracket trick, `pgrep -x`, or a pid file, or it matches its own shell and the watcher loop never exits. Never use `pkill -f`: stop a process by its exact pid.
- *(Package has a coverage command)* The coverage run passes its configured threshold, and the total is not below the Phase 1 baseline. The before→after total is recorded for the Phase 5 commit and the final report. Each behavior change has one proof by the test-value ladder (`ref/coverage.md`); a proof that is a test was staged first. No existing test is deleted, skipped, or weakened (exception: an exact duplicate, rule TA-2). If a drop remains at the anti-loop cap, report `BLOCKED` (reason 7). Do not lower a threshold.
- **The evidence ladder is recorded.** Every verdict that this phase produced (fixed / passes / root-caused) carries a pointer at rung ≥4: a command and exit code, a root-cause report `id`, or a test path. Or it is explicitly labelled `unproven`.
