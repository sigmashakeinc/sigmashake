# Code-quality ratchet (Phase 4)

Goal: touched code does not get worse. The gate compares each changed function with its base version.

## Metrics

| Metric | Unit | Definition | Threshold (gate) | Source |
|---|---|---|---|---|
| `cc` | function | McCabe: 1 + decision points | > 10 | NIST SP 500-235 (secondary citation). TS: https://eslint.org/docs/latest/rules/complexity ; Go: https://github.com/fzipp/gocyclo/blob/main/complexity.go |
| `cognitive` | function | SonarSource Cognitive Complexity | > 15 | https://www.sonarsource.com/docs/CognitiveComplexity.pdf ; threshold: https://rules.sonarsource.com/c/tag/brain-overload/RSPEC-3776 |
| `maxNesting` | function | Deepest nested control structure. Function body = 0 | > 4 | https://eslint.org/docs/latest/rules/max-depth |
| Halstead V, D, E, T, B | function | Volume, difficulty, effort, time, bugs from the token stream | reported, not gated | https://en.wikipedia.org/wiki/Halstead_complexity_measures |
| `mi` | function (gated), file (reported) | Visual Studio normalized Maintainability Index, 0-100 | < 20 | https://learn.microsoft.com/en-us/visualstudio/code-quality/code-metrics-maintainability-index-range-and-meaning |
| `fanIn`, `fanOut`, `instability` | file (TS), package (Go) | Martin Ca, Ce, I = fanOut / (fanIn + fanOut) | reported, not gated | https://en.wikipedia.org/wiki/Software_package_metrics (secondary) |
| `dit` (Go: `embed_depth`) | class (Go: struct) | Length of the `extends` chain (Go: embed chain) | > 5 | https://learn.microsoft.com/en-us/visualstudio/code-quality/code-metrics-depth-of-inheritance |
| `crap` | function | `cc`^2 * (1 - cov)^3 + cc | > 30, only with coverage | https://docs.rs/crate/cargo-crap/0.4.2/source/src/score.rs (secondary) |

## Counting rules

- TS `cc`: the ESLint `complexity` rule set. Go `cc`: gocyclo.
- `cognitive`: Sonar Appendix B. In TS, the increments inside a nested function also count in the enclosing function, at nesting level + 1 (Sonar B2). The engine also reports the nested function as a unit of its own, from nesting 0. Sonar does not report that unit.
- Halstead operands: identifiers, literals, and `true false null undefined this super nil iota`. Operators: all other tokens, except comments, whitespace, and closing brackets.
- `mi` = max(0, (171 - 5.2 ln(V) - 0.23 cc - 16.2 ln(sloc)) * 100 / 171).

## Limits

- Recursion: only direct recursion counts.
- TS nested functions are separate units for `cc`, `maxNesting`, and Halstead.
- File `mi` is the mean of the function `mi` values.
- Go has no inheritance. `embed_depth` counts embedded types in the same package.
- Without coverage input, `crap` is `null` and the scan omits the `crap` table.
- `scan` and `snapshot` skip test files, generated files, and vendor files. `diff` measures the new and grown functions of changed test files with the test limits below.
- It also skips JS files whose mean line is longer than 400 characters (minified bundles).

## Test limits (`diff` only)

A test file is `*.test.*`, `*.spec.*`, `*_test.go`, or any file in a `test`, `tests`, `__tests__`, or `e2e` directory. `dit` and `crap` keep the code limits.

| Metric | Test limit (TS, JS) | Test limit (Go `*_test.go`) |
|---|---|---|
| `cc` | > 20 | > 30 |
| `cognitive` | > 30 | > 45 |
| `maxNesting` | > 6 | > 6 |
| `mi` | < 10 | < 10 |

- Container rule: a test function that holds another function is checked on its own `cognitive` (`cognitiveOwn`, the steps outside the nested functions). Its `mi` is not checked. Its own `cc` and `maxNesting` stay gated.

## Ratchet rule

- A new function is a violation if any gated metric breaches its threshold.
- An existing function is a violation only if the head breaches the threshold and the head is worse than the base. `mi`: lower is worse. Other metrics: higher is worse.
- If coverage exists and the head `crap` is more than 30, it is a violation when the function is new or its `cc` increased.
- If the head `dit` is more than 5, it is a violation when the class is new or its `dit` increased.

Exit codes: `0` pass. `1` ratchet regression. `2` usage or internal error. stderr has `code-metrics: <reason>`. A usage error adds the usage text. `3` the engine did not analyze a file, and there is no regression. Exit 1 wins over exit 3.

## Phase 4 command

```
<project code-metrics ratchet command> --base origin/main <paths of this run>
```

- Paths are relative to the current directory. A path can be a file or a directory. A path must exist on disk, or in the head ref when you use `--head`. A missing path gives exit 2.
- `diff` flags:
  - `--base <ref>`: the base. The default is `origin/main`.
  - `--head <ref>`: the head. The default is the working tree, with untracked files.
  - `--json`: print JSON.
  - `--coverage <file>`: repeat it for each lcov or Go cover profile of the Phase 4 coverage run.
- With no path, the scope is the whole diff. The engine analyzes only TS, JS, and Go files. For any other path it reports `0 changed file(s)`. That is a pass, not a proof.

The text output has these parts, in this order:

1. The header `Diff <base sha>..<head>: N changed file(s)`.
2. `Excluded build output: N file(s)`.
3. `No ratchet violations.` or the violation list.
4. `Improvements: N`, the Halstead volume and fan-out deltas, and the per-file delta table (`dVolume`, `dFanOut`, `dMi`). A new file shows `dMi` as `n/a`.
5. `Incomplete (N)` and the file list, only when the engine did not analyze a file.

`--json` prints `violations`, `improvements`, `deltas`, `base`, `head`, `incomplete`, `files`, and `excluded`.

## Result handling

- Exit 1: bounce to Phase 3. Refactor the flagged function. Use one of these: extract a function, use an early return, or replace a branch chain with a lookup table. Do not raise a threshold. Do not add a waiver. If the refactor cannot fit the scope, make the item a Phase 5.5 follow-up with the closed-list reason.
- Exit 2: fix the command or the engine fault. Do not record a pass.
- Exit 3: record `incomplete - <reason>`. Never record it as a pass.

## Banned in code

- Write no comments in any code language. Kept directives are not comments. They are:
  - Shell: `#!` on line 1.
  - Python: the coding cookie, and docstrings (string literals).
  - Go: `//go:*`, `//export`, `//line`, `// +build`, `//nolint`, `//goperf:ignore GPnnn <reason>` (kept only when well-formed, with an ID and a reason; a malformed one is a comment), and the cgo preamble before `import "C"`.
  - TS/JS: `/// <reference`, `/// <amd`, `@ts-*`, `eslint-disable*`, `biome-ignore`, `prettier-ignore`, `#__PURE__`, `@__PURE__`, `webpackChunkName`, `@vite-ignore`, `@jsx*`, `c8|v8|istanbul ignore`, and JSDoc type tags in checkJs `.js`.
  - Swift: `// swift-tools-version`.
  - Lint tools: shellcheck, noqa, `# type: ignore`, and pragma tool directives.
  - Legal notices: `SPDX-License-Identifier`, `@license`, `@preserve`, `Copyright`.
- Do not use `setTimeout`. `setInterval` stays allowed. Use these APIs instead:
  - If you need an IO timeout, use `AbortSignal.timeout(ms)`.
  - If you need a Bun delay, use `Bun.sleep(ms)`.
  - If you need a Workers delay, use `scheduler.wait(ms)`.
  - If you need a cancellable deferred callback, use `AbortSignal.timeout(ms).addEventListener("abort", fn, { once: true, signal: cancel.signal })`. Call `cancel.abort()` to cancel it.
  - If you need a zero delay, use `queueMicrotask` or `setImmediate`.
  - If you need work for each animation frame, use `requestAnimationFrame`.
- Do not import `setTimeout` from `node:timers/promises`.

## Credit

Reference design: tokensave (MIT) https://github.com/aovestdipaperino/tokensave
