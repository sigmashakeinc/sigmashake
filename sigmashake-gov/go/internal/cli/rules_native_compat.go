package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"

	dslrules "github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/spf13/cobra"
)

var redosNestedQuantifierRE = lazyRe(`\([^()]*[+*{][^()]*\)[+*{]`)

var nfaBoundedRepeatRE = lazyRe(`[)\]]\{(\d+)(?:,(\d+))?\}`)

const nfaFailsecureRepeatThreshold = 32

func looksLikeCatastrophicRegex(pattern string) bool {
	return redosNestedQuantifierRE().MatchString(pattern)
}

func maxBoundedRepeatOfClassOrGroup(pattern string) int {
	max := 0
	for _, m := range nfaBoundedRepeatRE().FindAllStringSubmatch(pattern, -1) {
		upperStr := m[1]
		if m[2] != "" {
			upperStr = m[2]
		}
		upper, err := strconv.Atoi(upperStr)
		if err != nil {
			continue
		}
		if upper > max {
			max = upper
		}
	}
	return max
}

type classEscapeAdvice struct {
	letter string
	advice string
}

const classControlAdvice = "drop it, or write the control character itself in the class"

var classEscapeAdvices = map[string]classEscapeAdvice{
	`\b`:     {"b", `inside a class JS reads it as a backspace and the engine as the letter 'b', never as a word boundary; remove it, or move a word-boundary \b outside the class`},
	`\f`:     {"f", classControlAdvice},
	`\v`:     {"v", classControlAdvice},
	`\0`:     {"0", classControlAdvice},
	`\xHH`:   {"x", `write the literal character in the class instead`},
	`\uHHHH`: {"u", `write the literal character in the class instead`},
}

var classEscapeOrder = []string{`\b`, `\f`, `\v`, `\0`, `\xHH`, `\uHHHH`}

func classShorthandEscapes(pattern string) []string {
	found := map[string]bool{}
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			i++
		case '[':
			i = scanClassEscapes(pattern, i+1, found)
		}
	}
	var out []string
	for _, k := range classEscapeOrder {
		if found[k] {
			out = append(out, k)
		}
	}
	return out
}

func scanClassEscapes(pattern string, i int, found map[string]bool) int {
	if i < len(pattern) && (pattern[i] == '^' || pattern[i] == '!') {
		i++
	}
	first := true
	for ; i < len(pattern); i++ {
		c := pattern[i]
		if c == ']' && !first {
			return i
		}
		first = false
		if c != '\\' || i+1 >= len(pattern) {
			continue
		}
		i++
		if kind := classEscapeKind(pattern, i); kind != "" {
			found[kind] = true
		}
	}
	return len(pattern)
}

func classEscapeKind(pattern string, i int) string {
	switch c := pattern[i]; c {
	case 'b', 'f', 'v', '0':
		return `\` + string(c)
	case 'x':
		if hasHexDigits(pattern, i+1, 2) {
			return `\xHH`
		}
	case 'u':
		if hasHexDigits(pattern, i+1, 4) {
			return `\uHHHH`
		}
	}
	return ""
}

func hasHexDigits(pattern string, i, n int) bool {
	if i+n > len(pattern) {
		return false
	}
	for _, c := range []byte(pattern[i : i+n]) {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func classEscapeWarnings(ruleID, pattern string) []string {
	var out []string
	for _, kind := range classShorthandEscapes(pattern) {
		a := classEscapeAdvices[kind]
		out = append(out, fmt.Sprintf(
			"rule '%s' regex '%s' uses %s inside a character class — the native engine reads it as the letter '%s', not as a shorthand class. Fix: %s.",
			ruleID, truncate60(pattern), kind, a.letter, a.advice))
	}
	return out
}

func truncate60(s string) string {
	r := []rune(s)
	if len(r) <= 60 {
		return s
	}
	return string(r[:60]) + "..."
}

type nativeCompatWarning struct {
	RuleID  string `json:"ruleId"`
	Line    int    `json:"line"`
	Message string `json:"message"`
}

type nativeCompatOutput struct {
	Warnings []nativeCompatWarning `json:"warnings"`
	Error    string                `json:"error,omitempty"`
}

var rulesNativeCompatExit = os.Exit

func newRulesNativeCompatCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "native-compat <file|->",
		Short: "Report native-engine compatibility warnings for a .rules file — {warnings}",
		Long: `Parse a single .rules file (or stdin, with "-") and report the two
message-producing native-engine compatibility warnings the .rules LSP
surfaces: a ReDoS-shaped nested/re-quantified regex group, and a bounded
character-class/group repeat that overflows the native NFA's fixed capacity
and fail-secures (matches every input). Always emits JSON on stdout; exits 1
if the file fails to parse.

This command is read-only and never touches the daemon, the rule DB, or the
network — it only reads the file path (or stdin) given.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRulesNativeCompat(cmd.OutOrStdout(), args[0])
		},
	}
	var jsonOut bool
	cmd.Flags().BoolVar(&jsonOut, "json", true, "machine-readable JSON output (always on for this command)")
	return cmd
}

func runRulesNativeCompat(out io.Writer, arg string) error {
	content, sourceFile, err := readRulesSource(arg)
	if err != nil {
		printNativeCompatJSON(out, nil, err.Error())
		rulesNativeCompatExit(1)
		return nil
	}

	parsed, perr := dslrules.ParseRulesText(content, sourceFile)
	if perr != nil {
		printNativeCompatJSON(out, nil, perr.Error())
		rulesNativeCompatExit(1)
		return nil
	}

	warnings := checkNativeCompatRegexWarnings(parsed)
	printNativeCompatJSON(out, warnings, "")
	return nil
}

func checkNativeCompatRegexWarnings(parsed []dslrules.ParsedRule) []nativeCompatWarning {
	c := &nativeCompatCollector{seen: map[[2]string]bool{}}

	for _, r := range parsed {
		if r.Ambient {
			continue
		}
		for _, group := range r.Groups {
			for _, cond := range group.Conditions {
				if cond.Operator != "REGEX" && cond.Operator != "LINE_REGEX" {
					continue
				}
				c.scanRegex(r.ID, r.StartLine, cond.Value)
			}
		}
	}
	return c.warnings
}

type nativeCompatCollector struct {
	warnings []nativeCompatWarning
	seen     map[[2]string]bool
}

func (c *nativeCompatCollector) add(ruleID string, line int, message string) {
	key := [2]string{ruleID, message}
	if c.seen[key] {
		return
	}
	c.seen[key] = true
	c.warnings = append(c.warnings, nativeCompatWarning{RuleID: ruleID, Line: line, Message: message})
}

func (c *nativeCompatCollector) scanRegex(ruleID string, line int, value string) {
	if looksLikeCatastrophicRegex(value) {
		c.add(ruleID, line, fmt.Sprintf(
			"rule '%s' regex '%s' has a nested/re-quantified group that can cause catastrophic backtracking (ReDoS) on the TypeScript fallback — simplify the pattern or split the rule",
			ruleID, truncate60(value)))
	}
	if repeat := maxBoundedRepeatOfClassOrGroup(value); repeat >= nfaFailsecureRepeatThreshold {
		c.add(ruleID, line, fmt.Sprintf(
			"rule '%s' regex repeats a character class/group up to %d times (e.g. [...]{0,%d}) — the native NFA engine expands this past its capacity and FAIL-SECURES, making the rule match EVERY input. Use '*' or '+', or reduce the bound below %d.",
			ruleID, repeat, repeat, nfaFailsecureRepeatThreshold))
	}
	for _, msg := range classEscapeWarnings(ruleID, value) {
		c.add(ruleID, line, msg)
	}
}

func printNativeCompatJSON(out io.Writer, warnings []nativeCompatWarning, errMsg string) {
	if warnings == nil {
		warnings = []nativeCompatWarning{}
	}
	b, _ := json.MarshalIndent(nativeCompatOutput{Warnings: warnings, Error: errMsg}, "", "  ")
	fmt.Fprintln(out, string(b))
}
