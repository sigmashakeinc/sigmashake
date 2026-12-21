# Go Engine vs Sidecar — Intentional Divergences

This document records the known, intentional divergences between the Go in-process
evaluation engine (`internal/goengine`) and the Rust/Zig sidecar
(`ssg-eval-server`). All are structural — none are bugs.

Verified against: `diff_sidecar_test.go` (goengine package, 21 operator cases),
`diff_production_rulesets_test.go` (serialize package, production rule sets).
Last run: 2026-06-10. Result: 0 unexpected divergences across all test sets.

---

## D1 — Go engine enforces rules excluded from sidecar wire format (coversAll=false)

**Status**: Has been observed in production (a rule with 9 AND-conditions in one
group exceeded `maxConditionsPerGroup`, see `serialize.MaxConditionsPerGroup`);
corrected in the corpus, but the mechanism below applies whenever it recurs.

**Cause**: `serialize.BuildWire` serializes only rules whose operators, field
references, and per-group AND-condition counts are representable in the retired
Zig/Rust binary wire format. Rules that use natively-incompatible operators or
exceed `maxConditionsPerGroup` (8) in one OR-group are excluded and `coversAll`
is set to `false`. A rule with a version 2 branch tag (`IF / ELSE IF / ELSE`,
`group.branch` in the Groups JSON) is excluded too: the retired loader ignores the
tag, so it would join all branches into one decision. Under the old sidecar-default regime, the excluded rules fell
through to allow — a fail-open hole.

**Go engine behavior**: The Go engine loads and parses every rule directly from
`[]db.Rule` via `GoEvalAdapter.LoadRulesFromDB` (`daemon.loadRulesIntoSidecar`,
`internal/daemon/daemon.go`) — it never consults `BuildWire`'s wire blob at
evaluation time, so wire-format compatibility is irrelevant to what the Go
engine actually enforces. `coversAll` / a `BuildWire` error on this path are
now **informational telemetry only**: logged (rule IDs included via
`serialize.ExcludedRuleIDs`) but they do NOT latch the daemon's `degraded`
kill-switch. `degraded` on the Go-engine path is reserved for genuine failures:
`LoadRulesFromDB` returning an error, or zero effective enabled rules loaded.
(The wire-format interface-fallback loader path — test doubles and any future
non-Go-engine loader — is unaffected: a coverage gap there is a real dropped
rule and still degrades, per its original semantics.)

**Classification**: EXPECTED. This is the primary security improvement of the
Go engine: it closes the fail-open hole on natively-incompatible rules, AND it
does so without needlessly fail-closing the whole daemon over a wire-format
detail the Go engine doesn't depend on. These divergences are logged as
`D1-coversAll` in the diff test output and never counted as failures.

---

## D2 — nfaregex dialect differences (Zig parity notes)

The `internal/nfaregex` package documents 8 verified Zig behavioral parity notes
in `internal/nfaregex/PARITY-NOTES.md`. The Go engine matches the Zig NFA dialect
exactly for all 52 parity corpus cases. Key notes:

- **Note #1**: `\digit` inside a character class is a literal byte (not a
  backreference). `(\w)\1` matches `"a1"`, not `"aa"`.
- **Note #2**: Dialect rejection (anything after `(?` except `=`/`!`/`:`) is
  fail-secure-to-MATCH in both engines. Invalid regex fires the rule.
- **Note #5**: `\s` includes `\v` and `\f` in the Zig NFA (POSIX-ish, not ECMAScript).
  The Go nfaregex engine matches this behavior.

None of these produce divergences in the differential tests because both engines
implement the same dialect.

---

## D3 — STARTS_WITH winning-match native segfault (pre-existing; mitigated)

**Status**: RESOLVED as of 2026-06-02 rust-sidecar FFI rebuild. A STARTS_WITH
condition that is the winning match previously segfaulted `libssg_eval.so` (exit 139)
when recording the result buffer. The rebuilt sidecar now returns a clean decision.
See `TestStartsWithWinningMatchNoSegfault` in `diff_sidecar_test.go`.

This was a native-engine bug, not a Go/wire divergence. The Go engine handles
STARTS_WITH correctly on all inputs.

---

## D4 — Live operator rules with pre-existing lint issues (shakedown-hardening.rules)

**Status**: Observed during test runs. Not a parity divergence.

The live operator rule file `~/.sigmashake/rules/shakedown-hardening.rules`
contains `shakedown-ask-system-shutdown` with decision `ASK` but no `PROMPT`
directive. The Go parser rejects this (enforcing the DSL invariant that ASK rules
must supply a prompt). The sidecar path bypasses the parser and reads directly from
SQLite where the rule was seeded without validation.

**Classification**: Pre-existing lint issue in the operator file, not an engine
divergence. The `diff_production_rulesets_test.go` live-mono-rules test logs this
as a warning and skips the file, which is correct behavior. Fix: add a PROMPT to
the rule or mark it disabled.

---

## D5 — Wire and compiled-bundle readers ignore path:real and read the raw path

**Status**: Known as built. No test in this tree covers it.

**Cause**: The `path:real` tag (see `RULE_SYNTAX.md`, section "Real paths for
Write/Edit exemptions") is applied only by the Go engine at rule load
(`goengine.Engine.LoadRules`, `applyPathReal`). Two other readers do not carry the
tag:

- The wire format from `serialize.BuildWire` has no tag field. The retired
  sidecar reads the wire blob, so it reads the raw path.
- The compiled-bundle reader (`internal/rulesync/compiled_bundle.go`) builds each
  rule with no tags. The rule then reads the raw path.

**Go engine behavior**: The Go engine loads rules from `[]db.Rule`, as D1 says. It
reads the tag. A path condition with `path:real` reads the real path there.

**Impact**: A rule that exempts a scratch directory with a `NOT` path condition
can exempt a link into a repository on a reader that does not carry the tag. The
Go engine is the enforcing path (D1). This divergence matters only where a
wire or bundle reader still decides a call. Treat it as a known gap, not a
fix target, until those readers are retired.

**Classification**: KNOWN GAP. It is not a parity failure. It is also not
covered by the differential tests.

---

## Verification

Run the differential suite to reproduce these findings:

```bash
# Basic operator coverage (goengine package, 21 cases)
SSG_EVAL_SERVER_BIN=native/zig-out/lib/linux-x64/ssg-eval-server \
  taskset -c 32-47 go test -tags sidecar -p 2 \
    -run TestEngineDifferential ./internal/goengine/ -v

# Production rule sets (serialize package, baseline + mono + combined)
SSG_EVAL_SERVER_BIN=native/zig-out/lib/linux-x64/ssg-eval-server \
  taskset -c 32-47 go test -tags sidecar -p 2 \
    -run TestDifferentialProductionRulesets ./internal/serialize/ -v
```

Expected output: all `AGREE`, zero `UNEXPECTED`.
