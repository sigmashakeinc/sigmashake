# /mono — Phase 6 Post-ship, Phase 7 Deploy, Final Report (full detail and gates)

SKILL.md keeps a short summary. This file holds the full text and the gate lists. Load it at the start of Phase 6.

### 6. Post-ship *(conditional on diff content — run only triggers whose paths changed)*
Emit at start: `ssg mono progress --run <work-id> --phase 6 || true`.
- **Scripts / Docs** (`package.json` or CLI commands changed): reconcile the root and subproject scripts and the docs.

**Hook audit — run it after every pipeline, unconditionally.** Run `ssg blocked --json` (the real `block`/`force`/`ask` view). Scan for decisions that blocked commands which this pipeline ran legitimately. For each false positive:
1. Propose the fix to the user as a rule change. Queue it in 5.5 as `BLOCKED` reason 1 with the pointer to the proposal.
2. Run `ssg lint` on a copy of the proposed rule file (0 errors) before you propose it.
3. Do not commit or land the proposal file. Queue the item (step 1).

If there are zero false positives, record "no hook false positives".
**Gate:**
- Each applicable trigger ran. Each change that it made (docs, script sync) is a `FIX-NOW` queue row. It lands through a 5.5 wave (`scion land`, ancestor-verified SHA), and the Phase 5 anti-rot check passes after the last Phase 6 commit. A commit that is not landed does not satisfy this gate. A new defect found here is queued and returns to 5.5.
- Inapplicable triggers are explicitly skipped in the report.
- The hook audit is run. A rule false positive is proposed to the user and queued `BLOCKED` reason 1. The proposal is not landed. Other false positives are fixed and landed. Or "none" is noted.
### 7. Deploy *(only if asked)*
Emit at start: `ssg mono progress --run <work-id> --phase 7 || true`.
Run the project's deploy command. Verify with a live probe (`curl` or the project's probe), not only exit 0.
**Gate:**
- The deploy command exited 0 **and** was verified live (curl/probe).

## Reporting
**Final Report.** The fields are in SKILL.md (**Final Report**), in the same order. Requirement is the Objective of the meta-prompt. Assumptions is the final state of that field. Follow-ups is the closure ledger (found N · fixed N with SHAs or applied-state evidence · NOT-A-DEFECT N with evidence · BLOCKED N with closed-list reason + pointer · `FIX-NOW` open = 0). Report every item. Never fix or drop one silently. Agent team is the `subagent_type`, the model, and the task class of each slice.

If you emit this report with every gate green, you satisfy the binding meta-prompt goal (Prerequisite 2). If the user armed a `/goal` Stop hook, it clears itself on completion. Do not tell the user to clear it. **Close the session cleanly.** After you emit the report and Phase 5 has pushed, start the next unrelated task with **`/clear`** (after `/rename` if you can want this session back). Never use `/compact`. It keeps charging for a summary of finished work.
