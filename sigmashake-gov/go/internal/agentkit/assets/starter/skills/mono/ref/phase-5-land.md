# /mono — Phase 5 Git Lifecycle, land by changeset (full detail and gate)

SKILL.md keeps a short summary. This file holds the full text and the gate list. Load it at the start of Phase 5.

### 5. Git Lifecycle — LAND by changeset every run (no orphaned WIP)
Emit at start: `ssg mono progress --run <work-id> --phase 5 || true`.
Phase 5 lands the primary deliverable. Phase 5.5 lands the follow-up waves. A run is not done after the first land.
**A /mono run is NOT done until the work of this run is on `origin/main`.** Your own changes that stay uncommitted in the working tree are a FAILED run. This is the #1 cause of WIP rot on this shared checkout. "It builds/tests" is not done. *Land it*. Invoking `/mono` is the user ask to land on `origin/main` through the gated land. A contended dirty tree is the NORM (often 50–800 foreign files). `scion` makes a changeset from the explicit paths of this run, rebases it on the server (3-way text merge), runs the verify step and the gated push, and verifies the land. Do not build `C` by hand (`GIT_INDEX_FILE`, `commit-tree`). Do not run `git push` to `main` yourself. A local `git commit` in a `wt` worktree stays allowed. If `scion` is missing, run `ssg devkit install`. It lands through the `scion` flow below in its own worktree.
1. **Record `BASE` at run start, before the first edit.**
   - Run `BASE=$(git rev-parse HEAD)`.
   - Run `git fetch origin`. `HEAD` of the primary moves under you, so a later `HEAD` is not your base.
   - Use the same `BASE` for every changeset of the run, except after exit 3 (step 4).
2. **Isolate the paths of THIS run.**
   - Run `git status`. Run `git diff --stat`. Use `--stat` only.
   - Separate the files of this run from the WIP of concurrent sessions.
   - **Never** run `git add -A` / `git add .`.
   - **Never** list a compiled binary (`no-commit-binaries`).
   - Foreign WIP stays dirty and unstaged.
3. **Make the changeset.** `BOARD_GROUP=<work-id> scion change create --base <BASE> -m "<message with trailers>" <explicit paths of this run>` prints the changeset id. In a `wt` worktree with local commits, use `scion change create --from-git <BASE>..HEAD`. `<BASE>` is the run base: `git merge-base origin/main HEAD`, the commit the worktree started from. Do not use `origin/main..HEAD`: when origin/main moved after the worktree base, the changeset reverts the newer files. Before you land, check that the changeset file count equals `git diff --name-only <BASE> HEAD | wc -l`.
   - The message ends with the co-author footer that the instructions of the session give.
   - `scion land` runs with cwd = the primary checkout, never inside a slice or land tree (step 4). Scion builds its own verify tree. The land worktree is only for staging the paths and for building the changeset. Scope it: `MONO_RUN_ID=<work-id> wt switch -c land-<name> -b origin/main --project <p>[,<p>]` (`<p>` = the top-level dirs of the changed paths, for example `web,shared`). If a gated pre-step fails because a path is not in the sparse set of the land worktree, run `wt widen <dir>` in the land worktree and try again. Use `--full --reason "<why>"` only when no scope fits (a full tree is large: reap it right after its land). Hold a board claim on the land worktree path until origin/main shows the tip. The run reaps the land worktree itself (step 5). The cleanup service never removes it, because `scion land` leaves the tree dirty. Link `node_modules` from the primary (the root, and each touched project dir that has one).
4. **Land it.** Run `BOARD_GROUP=<work-id> scion land <changeset-id>` with `run_in_background: true` and cwd = the primary checkout, never inside a slice or land tree, and never in a `cd <tree>` retry loop. It then runs the board-wrapped gated push of `C`, retries on a non-fast-forward reject, verifies with `git merge-base --is-ancestor`, and prints the landed `C`.
   - A bare `scion land <id>` holds no test slot. Scion holds its land token only to prepare and to push.
   - **Never pipe the output through `tail`/`grep`/`head`.** The harness keeps the output of a background run in a file. Read that file and the real exit status.
   - Exit codes:

     | Exit | Meaning | Action |
     |---|---|---|
     | 0 | Landed | Go to step 5. |
     | 3 | Merge conflict (paths are listed) | Fix the listed paths, then make a new changeset from the new base. |
     | 4 | Ref conflict | Run the same command again. |
     | 5 | Verify failed | Read the output, fix the defect, make a new changeset. |
     | 6 | Push rejected after the maximum attempts | Run the same command again. |
     | 75 | Gate deferred | See the next bullet. |
   - Gate exit 75 (`EX_TEMPFAIL`) means the gate refused or deferred 3 times. It is not an item failure.
     1. Do not add a wait or a load check. The gate already queued and deferred the job.
     2. Run the same command again. Run it at most 3 times in total.
     3. If the third run also exits 75, mark the item `BLOCKED` reason 3. The gate refusal text is the pointer. Write `tries` back to its value before the dispatch write. Test it again at the next wave.
     4. If a rerun succeeds, leave `tries` as written. The wave tried the item.
     5. Treat it as any other exit 75 (steps 2 to 4). Do not read the load yourself.
     5. A sandbox refusal: run it unsandboxed, or give the step to a subagent.
   - **Overlap notices.** `scion change create` posts the board claim `scion-<first 12 of id>`. It prints `scion: overlap: ...` when another session claims the same paths. `scion land` prints them again. A landed change sends the landed notice. Exit 0, 3, and 5 release the claim. Two claims with the same work id never conflict, so a land does not report its own changeset.
   - An overlap never blocks the land.
   - On an overlap line or a mailbox message (`board overlap: ...` or `board landed: ...`), take these steps. Read the mail.
   - Exit 3 with `(found early: origin/main moved to <sha> during verify)` means the land stopped during verify. Rebase on `origin/main`, fix the conflict, and make a new changeset.
   - `SCION_BOARD=off` turns off the board calls. `SCION_CONFLICT_PROBE_S=0` turns off the early check. Set them only when the user says so.
5. **Verify by ancestor, never by the exit code alone:** `git fetch origin && git merge-base --is-ancestor <C> origin/main` (exit 0 = landed). `<C>` is the commit that `scion land` printed. A rejected push (for example a hook failure) never gives exit 0.
   - If a `wt` command exits non-zero, keep the tree and add a `FIX-NOW` row. Never pass `-f` or `-D`.
6. **Run a mixed `git reset origin/main`** (pointer-only, **never** `--hard`) on the primary, so that local main matches origin. Do not change the files of other sessions.
7. **Anti-rot check.** The paths of this run must not be dirty in `git status`. If they are, the run failed. WIP of other sessions that stays dirty is EXPECTED.

**Never** run `reset --hard` / `git stash` / `git clean` / `git checkout -- <foreign file>`. They destroy the work of other sessions.
**Worktree branches** (`wt switch -c <branch> --project <p>` or `ExitWorktree`): commit locally, then land them with steps 1–7 (`--from-git <BASE>..HEAD`, `<BASE>` as in step 3). Never delete a worktree directory by hand. Slice worktrees (`wN-<slice>-<MMDD>`): reap each one at the end of its wave, after its work is on `origin/main`. Do not `git merge` the worktree branch onto a contended dirty tree. `wt merge` (local ff into main) is for a clean primary tree only.
**Gate:**
- The paths are listed explicitly. There is no `git add -A`/`.`. Zero files of concurrent sessions are swept in. Zero compiled binaries.
- The changeset was made with `--base <BASE>` (or `--from-git`), and its message has the co-author footer.
- The land ran through `scion land`. The pre-step ran **on `C`** (inside VERIFY) and passed before the push. Nobody built `C` by hand or ran a bare `git push` to `main`.
- The mixed reset left foreign WIP untouched.
- Every worktree of this run (land and slice) is reaped after the ancestor verify, or kept with a reason and a `FIX-NOW` row. Each path in `trees.txt` is absent from `wt list --format json`, or has a reason. No worktree directory is deleted by hand.
- The landing is verified with `git merge-base --is-ancestor <C> origin/main` (never with the exit code of the wrapper alone).
- **No orphaned WIP from THIS run (the anti-rot gate — the #1 thing that this phase exists to enforce).** After the land, **none** of your touched files remain uncommitted. List them in `git status` (WIP of other sessions that stays dirty is expected, and is not yours to touch). If any file is left dirty, the run FAILED. Land it with steps 1–7 first.
- If the pre-push check fails on drift that is NOT in your diff, you cannot bypass it. Never use `--no-verify`. Fix the check at its source (or the tooling that runs it) in a separate slice. Prove it green. Then run `scion land <id>` again.
