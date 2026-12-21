# nfaregex — parity notes

This package is a hand-written Thompson-NFA regex engine that must be
**decision-for-decision identical** to `native/src/regex.zig` (the Zig engine the
shipped Rust sidecar dlopens). The contract is parity with that Zig engine, **not**
with any regex spec, with RE2, or with the prose dialect description in the goal
doc. Where the Zig engine's *actual* behavior differs from what a reader of the
spec would assume, the Zig behavior wins and is reproduced here. Sections 9, 10
and 11 are the Go-only exceptions.

Each note below was verified against the **live `libssg_eval.so`** (Linux x64,
built 2026-06-06) via `nativeRegexMatch()` in `src/engine/native.ts`, not inferred
from reading the Zig source.

## 1. Backreferences are not rejected — `\<digit>` is a literal

The dialect has **no backreference syntax**. A reader of "rejected: backreferences"
might expect `(\w)\1` to be a compile error. It is not. `compileEscape`'s default
case (`regex.zig:731-735`) turns any unrecognized escape `\X` into the **literal
byte `X`**, so `\1` compiles to the literal `'1'`.

Verified: `(\w)\1` matches `"a1"` (`\w`='a', literal '1') and does **not** match
`"aa"`. The Go port reproduces this; locked by `TestBackslashDigitIsLiteral`.

Implication: `(\w)\1` is a *valid, safe* pattern, not fail-secure. The
spec-sense "rejection" of backreferences is really "there is no such feature, and
the escape degrades to a literal."

## 2. Dialect rejection is structural (the `(?` modifier byte), and ⇒ fail-secure

`(?P<name>x)`, `(?<=foo)bar`, and `(?i)abc` are all rejected — but the rejection
mechanism is uniform: `compileGroup` (`regex.zig:545-560`) reads the byte after
`(?` and accepts **only** `=`, `!`, `:`. Anything else (`P`, `<`, `i`, …) is
`error.InvalidPattern`. There is no special-casing of "named group" vs
"lookbehind" vs "inline flag" — they all fail through the same default arm.

A rejected compile leaves `valid=false`, which makes `matches()` **fail-secure to
MATCH** (return true for every input) and tick the fail-secure counter. So:

- `(?P<name>x)` against any string ⇒ `true` (fail-secure), verified live.
- `(?<=foo)bar` against any string ⇒ `true` (fail-secure), verified live.
- `(?i)abc` against any string ⇒ `true` (fail-secure), verified live.

This is the **inverse of RE2**, which accepts `(?i)` and named groups. Naively
porting to RE2 would flip fail-secure to fail-open — the exact security hole this
package exists to avoid. Locked by `TestDialectRejection` and
`TestInlineFlagSpecifically`.

## 3. `{n,m}` with `m < n` ⇒ fail-secure (not a silent no-op)

`a{2,1}` returns `error.InvalidPattern` (`regex.zig:387`) ⇒ fail-secure ⇒ matches
everything. Verified live: `a{2,1}` vs `"aa"` ⇒ `true`. Locked by
`TestDialectRejection`.

Contrast: a malformed `{` that is **not** a valid counted-repetition opener (e.g.
`a{` with no digits, or `a{x}`) is *not* an error — the Zig code skips to `}` and
returns the piece unchanged (`regex.zig:340-347,370-377`). Those are safe, valid
patterns. (`{n,m}` bound > 20 ⇒ `PatternTooComplex` ⇒ fail-secure; locked by
`TestCountedRepetitionBoundLimit`.)

## 4. Leftover / unbalanced input ⇒ fail-secure

A bare `)` compiles to an empty branch, then `compile` checks `pos != len` and
sees the leftover `)` ⇒ `InvalidPattern` ⇒ fail-secure. Verified live: `)` vs
`"x"` ⇒ `true`. Same for `(unclosed` (advance != ')') and `[unterminated`
(no closing `]`). Locked by `TestDialectRejection`.

## 5. ReDoS pre-check: the trailing-`?` exemption is load-bearing

`isUnsafePattern` (`regex.zig:96-148`) flags a group containing a quantifier **or**
an alternation that is **followed by `+`, `*`, or `{`** — but deliberately **not
`?`**. `(X+)?`, `(X\s+)?`, `(a|b)?` are LINEAR (the group matches at most once) and
must stay safe. Flagging them as unsafe sends them down the fail-secure path
(match everything), which is the **May 2026 incident** that broke dozens of real
`.rules` patterns and over-blocked innocent commands like `gcloud auth list`.

The Go port keeps the exact `{ + * }` trailing set (no `?`). Locked by
`TestTrailingQuestionExemption` and the embedded parity corpus (which is the May
2026 regression set with Zig ground truth).

## 6. `\s` includes `\v` (0x0B) and `\f` (0x0C); RE2 `\s` does not

The Zig `\s` builtin class is `[ \t\n\r\f\v]` (`regex.zig:681-696`). Go's RE2 `\s`
is `[\t\n\f\r ]` — it excludes `\v` (0x0B). This is a genuine dialect difference,
so the RE2 cross-check property test (`property_test.go`) restricts its random
input alphabet to bytes where the two agree (no 0x0B). The parity corpus and the
ported Zig unit tests are the authority for `\s` semantics, not RE2.

## 7. Cache eviction is fixed-slot-0, not LRU

`getOrCompile` (`regex.zig:1172-1179`): the first 256 distinct patterns fill slots
0..255 in order; once full, **every** subsequent new pattern overwrites slot 0.
Not LRU. The Go `Cache` reproduces this exactly. Locked by
`TestCacheEvictionSlotZero`. (The Zig constant is `MAX_CACHE_SIZE=256`; the goal
doc says "128-entry compiled cache" — the **code** says 256, and the code is the
contract.)

## 8. Counter width: Zig u32, Go uint64

`regex.zig` stores `fail_secure_count: u32` (saturating). The Go
`goengine.RegexCache.FailSecureCount()` contract is `uint64`, so this package uses
`uint64` (saturating). The observable values agree until u32 saturation, which no
real run approaches; the wider Go type cannot under-count relative to Zig. Locked
by `TestFailSecureCounterSaturates`.

## 9. Required-literal prefilter (Go only, no Zig counterpart)

`Matches` first checks that the text holds the literals that every match must
consume. If a required literal is absent, `Matches` returns false without the
NFA run. The answer is the same as the NFA answer for every input.

How it stays exact:

- The compiler finds the literals at the same points where it emits NFA states
  (`prefilter.go`, hooks in `compile.go`). It uses the same parse decisions as
  the NFA.
- A part that the analysis does not know (`.`, `*`, `\s`, a large class, an
  anchor, `\b`, a lookahead) adds no requirement and ends the current literal.
- `X?`, `X*` and `{0,m}` remove the requirement of `X`. `X+` and `{n,m}` with
  n >= 1 keep it.
- A class with one or two members is one position that accepts either byte.
  This covers the case-insensitive rules (`[Rr][Mm]`). The dialect has no case
  flag, so there is no other source of case-insensitivity.
- Fail-secure patterns (invalid or unsafe) return true before the prefilter.
- `MatchesFull` runs the NFA only. It is the reference answer for the tests.
- `MayMatch` lets a caller reject a whole text once. `LINE_REGEX` uses it,
  because every line is a substring of the haystack.

Tests: `TestPrefilterDifferential`, `FuzzPrefilterSound`,
`TestLitMatcherAgainstNaive` (this package) and the live-rule differential tests
in `goengine` (`prefilter_diff_test.go`).

## 10. `(?s:...)` — the any-byte form (Go only, F80)

The dialect had no way to write "any character, newline included" that also
passes the safety checks:

- `.` excludes `\n`.
- `(.|\n)` is an alternation, so `isUnsafePattern` flags it before `*` or `{`
  and the rule fails secure (always true).
- `[\s\S]` was read literally (the class held the letters `s` and `S`) when
  this section was written. Section 11 makes it a real any-byte class.
- `[^~-!]` (an inverted range) matches every byte here, but Go `regexp/syntax`
  and JS reject it, so `CatastrophicRegex` refuses it at install.

Rules that need a gap across lines used `[^\r]*`, and a raw CR in the gap
evaded them.

Decision: accept the group `(?s:` ... `)`. Inside it `.` matches any byte, `\n`,
`\r` and NUL included (new opcode `opAnyByte`, no class slot used). Only the
exact opener `(?s:` is new:

- `(?s)`, `(?s-i:`, `(?si:`, `(?-s:`, `(?m:`, `(?i:` and the rest stay
  `ErrInvalidPattern` and fail secure, as `(?i)` did in section 2.
- The flag scopes to the group. A `.` after the group is the old `.`.
- Nothing that compiled before changes meaning. A pattern with `(?s:` used to
  be a dialect error (fail-secure, matches everything). It now matches by its
  own text. No rule in the tree uses it yet.
- Option (b), `\xNN` in classes, was rejected: `\x41` already compiles to the
  literal text `x41` (section 1), so a `\x` escape would change valid
  patterns.

`(?s:.)*` and `(?s:.)+` pass `isUnsafePattern` in Go: the `?` right after `(`
is the group modifier and not a quantifier, and the group holds no quantifier
or `|`. `(?s:.*)*`, `(?s:a|b)+` and the like stay unsafe.

Parity statement:

| Engine | `a(?s:.)*b` on `a\r\nb` | Notes |
|--------|------------------------|-------|
| nfaregex (Go, shipped) | match | byte-based |
| Go `regexp` / `regexp/syntax` (`CatastrophicRegex`, install check) | match | rune-based; accepts `(?s:.)` |
| TS engine (Bun JS RegExp) | match | `evaluate.ts` strips the token `(?s:.)` before its ReDoS scan, because its flat `NESTED_QUANTIFIER_RE` counts the `?` of the modifier as a quantifier. Bun 1.4 (JavaScriptCore) accepts `(?s:...)`. Node 22 / V8 12.4 does not; the TS engine is Bun-only. |
| Hosted JS engine (workerd JS RegExp, outside this repository) | match | It is a port of the TS engine with the same flat `NESTED_QUANTIFIER_RE` (it also counts a trailing `?`), so it has the same `maskAnyByteGroups` step. The mask is exact: it skips an escaped char (`\(?s:.)` is not rewritten) and the inside of a `[...]` class. If a runtime throws, the catch in `regexMatch` fails the rule secure in the direction of its decision. |
| Zig `regex.zig` (legacy, `native/`, not touched) | fail-secure | the `(?` modifier byte `s` is not `= ! :` |

Fail direction in the hosted engine: it used to return true for an unsafe or
invalid pattern whatever the rule decided, so an ALLOW rule with an unsafe
pattern (or an ALLOW or log rule under NOT) allowed every call. It now takes
the direction of the decision, as `failResultFor` in the gov TS engine and Go
`groupMatches` do: block, ask and force are true; allow, log and shadow are
false; the result does not depend on NOT. This closes that fail-open for any
pattern, not only `(?s:`.

Known difference, shared with `.` today: nfaregex counts bytes, Go and JS count
runes (or UTF-16 units). `*` and `+` agree on every input, because a gap of one
or more bytes is also a gap of one or more runes (an invalid byte is one rune,
U+FFFD, in Go). `?`, `{n}`, `{n,m}` and `{n,}` count a multibyte rune as
several bytes here. A rule that needs a gap of any length uses `*` or `+`.

Tests: `TestAnyByteVsGoRegexp`, `TestAnyByteRandomVsGoRegexp`,
`TestAnyByteTable`, `TestAnyByteCountedIsByteBased`,
`TestAnyByteOtherFlagGroupsStayRejected`, `TestAnyByteSafetyChecks`,
`FuzzAnyByteVsGoRegexp` (`anybyte_test.go`). The lint (`ssg lint`, LSP) suggests
`(?s:.)` in place of `[\s\S]`.

## 11. Shorthand sets inside `[...]` (Go only, L11)

Zig `regex.zig` reads `\s \S \w \W \d \D` inside a class as the plain letter, so
`[^\s;]+` stopped at the letter `s` and not at a space. Go `regexp`, RE2 and JS
read them as sets. A rule author who wrote `/dev/disk/by-id/[^\s;]+` lost a
deny. The tracked tree has no Zig engine any more, and the rule files are
written for the set reading, so nfaregex now reads the sets (`compileCharClass`,
`peekClassShorthand`):

- `[\s]`, `[^\s;]` and the like add the member ranges of the set. A negated
  shorthand (`\S \W \D`) adds the complement ranges over all 256 bytes, so `[\S]`
  holds the same bytes as `\S` outside a class. `\s` keeps the section 6
  members (it holds VT and FF).
- A shorthand is a set, not one byte, so it cannot start a range. `[\d-z]` is the
  digits, `-` and `z` (RE2 reads it the same way).
- A shorthand as the end of a range (`[a-\d]`, `[+-\s]`) is invalid: the pattern
  fails secure, and `ssg lint` reports it as an error. Go `regexp` rejects it
  too. The old engine read `[a-\d]` as the range `a-d`.
- A class of more than 255 ranges is invalid (`ErrTooManyRanges`). `classLen`
  is a `uint8`, so such a class used to wrap to a wrong length.
- `\n \r \t` and an escaped punctuation byte (`\\ \] \- \.`) keep their reading.
- Not changed: `\f \v \0 \b \xHH \uHHHH` inside a class stay the plain letter, as
  they are outside a class (section 1). `ssg lint` still warns on them.

Tests: `TestClassShorthandMatchesStandalone`, `TestClassShorthandUnions`,
`TestClassShorthandIsNotTheLetter`, `TestClassShorthandDash`,
`TestClassShorthandRangeLimits` (`class_shorthand_test.go`) and the
engine-vs-Go-`regexp` table `TestNFAClassShorthand_ParityWithGoRegexp`
(`goengine/regex_class_shorthand_test.go`).

## Parity corpus

`parity_corpus.json` holds `(pattern, haystack, expected)` triples where
`expected` is the **real Zig `libssg_eval` result**, cross-checked equal to JS
`RegExp.test()` when the file was first made. The file is the only source of the
corpus. No generator writes it now (the Bun generator is retired). To add a case
after a `regex.zig` change, edit the JSON by hand and update `count`.

Some haystacks are deliberately dangerous-looking shell snippets. The SSG
governance hook refuses to let an agent write those literal strings into a
source file. For that reason the corpus lives in JSON. The Go test embeds the
JSON via `//go:embed`, so `go test` needs no dylib.
