package cli

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"
)

func newManCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "man",
		Short: "Print the complete .rules DSL reference (designed for AI agent context)",
		Long:  "Prints the full .rules DSL syntax reference to stdout. Pipes through $PAGER when interactive.",
		Run: func(_ *cobra.Command, _ []string) {
			runMan()
		},
	}
}

func runMan() {
	fi, err := os.Stdout.Stat()
	isTTY := err == nil && (fi.Mode()&os.ModeCharDevice) != 0
	if isTTY {
		pager := os.Getenv("PAGER")
		if pager == "" {
			pager = "less"
		}
		c := exec.Command(pager)
		c.Stdin = strings.NewReader(manpageText())
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		if os.Getenv("LESS") == "" {
			c.Env = append(os.Environ(), "LESS=-R")
		}
		if err := c.Run(); err == nil {
			return
		}
	}
	fmt.Print(manpageText())
}

func manpageText() string {
	return manpagePart1 + manpagePart2 + manpagePart3 + manpagePart4
}

const manpagePart4 = `
VERSION 2 (IF / ELSE IF / ELSE / END, named data)
---------
  A file that starts with the line "# version 2" can use branches and named
  data. A file with no version line, or with "# version 1", keeps the grammar
  above, and nothing in it changes.

  # version 2
  domains own_hosts { "sigmashake.com" "example.org" }
  rule fetch-policy {
    IF command CONTAINS "curl"
      AND input.url HOST_IN @own_hosts
      LOG network
      MESSAGE "own host"
    ELSE IF command CONTAINS "curl"
      ASK network
      PROMPT "Fetch from this host?"
      MESSAGE "other host"
    ELSE
      SHADOW network
      MESSAGE "not a fetch"
    END
  }

  Branches: the first branch whose condition holds decides. If no branch holds,
  the rule does not apply. Each branch has one decision and its own MESSAGE,
  PROMPT or SUBSTITUTE. A rule with ELSE IF or ELSE needs END before "}". A rule
  with one branch does not need END.

  Named data (declare it above its first use; the name is [a-z][a-z0-9_]*):
    set NAME      { "a" "b" }                  string set
    domains NAME  { "sigmashake.com" }         domain set (host and subdomains)
    prefixes NAME { "/home/user/project/" }    path prefix set
    map NAME      { "key" = "value" }          key to value

  Data operators (NOT works as for every operator):
    <field> IN @NAME                 the field is in the set
    <field> HOST_IN @NAME            the host of the field is in the domain set
    <field> UNDER @NAME              the path is under a prefix of the set
    <field> MAP @NAME <op> "value"   look the field up as a key; compare the
                                     mapped value with <op> and "value"

  Caps (a file over a cap is invalid):
    4096 entries in one data block      512 bytes in one entry
    64 data blocks in one file          16 branches in one rule
    16 levels of parentheses in one condition

INVALID RULES
---------
  An invalid rule is skipped, not loaded. The other rules of the file still load.
  The reason is not hidden:
    ssg lint                 file:line:col, rule id, code, message and hint
    ssg lint --json          the same, as JSON ("diagnostics")
    ssg status               count of invalid rules
    ssg rule sync            prints each skipped rule; exits 1
  These writes refuse an invalid rule before it reaches the disk: the dashboard
  save, test and import routes, ssg new, ssg import, and the rule inbox. A file
  that you edit by hand is checked at the next load, or when you run ssg lint.

`

const manpagePart1 = `SSG RULES DSL — COMPLETE REFERENCE
====================================

STRUCTURE
---------
  rule <rule-id> {
    priority <0-100>                    # Higher = checked first. Default: 50
    severity <error|warning|info>       # Impact level. Default: warning
    enabled <true|false>                # Default: true

    <DECISION> <TARGET>                 # Required.

    IF <condition> [AND <condition>]*   # Required. At least one condition group.
    [OR <condition> [AND <condition>]*]*

    MESSAGE "<text>"                    # Required. Shown when rule fires.
    [PROMPT "<text>"]                   # Required for ASK decisions.
    [SUBSTITUTE "<text>"]               # Required for FORCE decisions.
    [CONTEXT "<text>"]                  # Optional. Surfaced to the AI.
    [RUN "<command>"]                   # Optional. Fire-and-forget script trigger.
    [WEBHOOK "<url>"]                   # Optional. Fire-and-forget HTTP POST trigger.

    [EXCEPTION <local-id> { ... }]*     # Optional. Per-rule waivers.
  }

AMBIENT KNOWLEDGE RULES
-----------------------
  rule <rule-id> {
    priority <0-100>
    severity <error|warning|info>
    AMBIENT                             # Marks this a knowledge rule (no IF/DECISION).
    MESSAGE "<headline>"
    CONTEXT "<text>"
  }

EXCEPTIONS (per-rule waivers)
-----------------------------
  EXCEPTION <local-id> {
    REASON <reason-code>
    JUSTIFICATION "<text>"
    CREATED_BY "<actor>"
    [CREATED_AT "<iso-8601>"]
    [EXPIRES "<iso-8601 | duration>"]   # 30d / 6M / 1y
    [APPROVED_BY "<actor>"]
    [LAST_REVIEWED "<iso-8601>"]
    [SOURCE "<source-id>"]
    [NOTE "<text>"]
    [IF <condition> ...]
    [OR <condition> ...]
  }

REASON CODES
------------
  false_positive          Rule misfires; not a real violation.
  accepted_risk           Known violation; risk accepted. (expiry + approver REQUIRED)
  compensating_control    Alternative control mitigates the risk. (expiry + approver REQUIRED)
  mitigated               Risk reduced by other means. (expiry REQUIRED)
  not_applicable          Rule scope does not fit this context.
  wont_fix                Acknowledged, no remediation planned.
  temporary               Time-boxed bypass while remediation is in flight. (expiry REQUIRED)
  deprecated_path         Code slated for removal. (expiry REQUIRED)
  maintenance_window      Active during a defined operational window. (expiry REQUIRED)
  vendor_dependency       Upstream/transitive — cannot fix locally. (expiry REQUIRED)

`

const manpagePart2 = `DECISIONS
---------
  DENY      Block the action entirely.
  ALLOW     Explicitly permit (overrides lower-priority DENY).
  LOG       Allow but record in audit log.
  SHADOW    Allow silently — audit only, no user feedback.
  ASK       Pause and request human approval. Requires PROMPT.
  FORCE     Replace the action with a substitute. Requires SUBSTITUTE.

TRIGGERS (optional, combinable with any decision)
---------
  RUN "<command>"       Execute a shell command (fire-and-forget).
                        Receives JSON payload on stdin:
                        {tool, input, rule_id, decision, matched_pattern}

  WEBHOOK "<url>"       Send HTTP POST (fire-and-forget).
                        JSON body: {tool, input, rule_id, decision, matched_pattern}
                        Content-Type: application/json. 5s timeout.

  Both RUN and WEBHOOK can be used on the same rule.
  Triggers fire when the rule matches, regardless of decision type.
  Failures are logged to stderr but never affect eval output.

TARGETS (capabilities)
---------
  execution   Shell commands, bash, exec
  read        File reads (Read, cat, head)
  write       File writes (Write, Edit, create)
  edit        File edits (Edit, patch)
  search      Search operations (Grep, Glob, find)
  agent       Sub-agent spawning (Agent tool)
  network     Network requests (fetch, curl, WebFetch)
  any         Matches all capabilities

FIELDS
---------
  command     The shell command string (execution target)
  path        File path being accessed (read/write/edit/search targets)
  content     File content being written (write target)
  tool        Tool name (Bash, Read, Write, Edit, Glob, Grep, Agent, etc.)
  input.*     Any input parameter — e.g., input.subagent_type, input.run_in_background

OPERATORS
---------
  CONTAINS      Substring match (case-sensitive)
  EQUALS        Exact string match
  STARTS_WITH   Prefix match
  ENDS_WITH     Suffix match
  GLOB          Shell glob pattern (e.g., "*.env*", "src/**/*.ts")
  REGEX         Regular expression
  WORD          Word-boundary substring (char-code based, no regex, O(n))
  LINE_CONTAINS Per-line substring match (strips // comments first)
  LINE_REGEX    Per-line regex match (strips // comments first)
  MATCHES       Alias for REGEX
  LENGTH_GT     Field UTF-8 byte length > N (e.g., content LENGTH_GT "60000")
  LENGTH_LT     Field UTF-8 byte length < N
  TOKENS_GT     Estimated tokens (bytes/4) > N (e.g., content TOKENS_GT "15000")
  TOKENS_LT     Estimated tokens (bytes/4) < N

  Numeric operators take a decimal-integer value; a non-numeric value never
  matches (fail-open). They do not use regex, so the native pattern-length cap
  does not apply — use them for size/token budgets.

  Negation: prefix any operator with NOT
    IF command NOT CONTAINS "safe"
    IF NOT content CONTAINS "unsafe"

`

const manpagePart3 = `CONDITIONS
---------
  Basic:    IF <field> <operator> "<value>"
  AND:      IF <field> <op> "<val>" AND <field> <op> "<val>"
  OR:       IF <field> <op> "<val>"
            OR <field> <op> "<val>"
  Grouping: ( ... ) with AND/OR is allowed and expands to equivalent OR groups

  AND has higher precedence — conditions on the same line are grouped.
  OR separates groups — any matching group triggers the rule.

PRIORITY GUIDE
---------
  90-100    Critical safety (block destructive commands, secrets)
  70-89     Security (SQL injection, XSS, input validation)
  50-69     Best practices (code style, patterns)
  30-49     Advisories (suggestions, optimizations)
  10-29     Informational (logging, metrics)

QUICK START
---------
  ssg new --name=my-rule               # Scaffold with defaults
  ssg new --name=my-rule \
    --decision=deny --target=network \
    --field=command --op=contains \
    --value="curl" --message="No curl"  # Fully specified
  ssg lint                             # Validate all .rules files
  ssg list                             # Show loaded rules
  ssg recall                           # Print ambient knowledge index
  ssg man                              # This reference

FILES
---------
  .sigmashake/rules/*.rules   Rule definition files
  .sigmashake/presets/        Rule preset templates
  .sigmashake/config.toml     Project configuration
  ~/.sigmashake/rules.db      SQLite database (loaded rules + audit log)
`
