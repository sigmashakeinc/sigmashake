package cli

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/serialize"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
	"github.com/spf13/cobra"
)

var checkSourceExtensions = []string{".ts", ".js", ".py", ".go", ".rs", ".sh", ".bash"}

var checkExit = os.Exit

const checkExitSetupFailed = 2

type checkSetupError struct {
	msg string
	err error
}

func (e *checkSetupError) Error() string {
	if e.err == nil {
		return e.msg
	}
	return e.msg + ": " + e.err.Error()
}

func (e *checkSetupError) Unwrap() error { return e.err }

func (e *checkSetupError) SSGExitCode() int { return checkExitSetupFailed }

func newCheckCmd() *cobra.Command {
	var ruleFilter string
	cmd := &cobra.Command{
		Use:   "check [path]",
		Short: "Scan files under a path for rule violations (exit 1 if any, 2 if rules fail to load)",
		Long: "Scan files under path (default \".\") for rule violations. Globs\n" +
			"**/*.{ts,js,py,go,rs,sh,bash}. For each file two virtual tool calls\n" +
			"(Write + Read) are evaluated against all enabled rules.\n\n" +
			"Exit codes:\n" +
			"  0  no violations found\n" +
			"  1  violations found\n" +
			"  2  ssg could not judge the files: the rules did not load, or no rule\n" +
			"     is enabled. SSG_FAIL_OPEN=1 allows the scan and exits 0 instead.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			path := "."
			if len(args) > 0 && args[0] != "" {
				path = args[0]
			}
			return runCheck(path, ruleFilter)
		},
	}
	cmd.Flags().StringVar(&ruleFilter, "rule", "", "filter evaluation to a specific rule ID")
	return cmd
}

func runCheck(path, ruleFilter string) error {
	rules := checkLoadRules(ruleFilter)
	if len(rules) == 0 {
		reason := emptyRulesetReason(defaultRulesDir(), ruleFilter)
		return checkCannotJudge(reason, nil, "check: "+reason+", scan allowed (fail-open)")
	}

	_, _, ruleMeta, _, serErr := serialize.BuildWire(rules)
	if serErr != nil {
		return &checkSetupError{msg: "check: serialize rules", err: serErr}
	}
	eng := goengine.NewConfigured()
	if loadErr := goEngineLoadRules(eng, rules, ruleMeta); loadErr != nil {
		return checkCannotJudge("check: load rules", loadErr,
			fmt.Sprintf("check: rules failed to load, scan allowed (fail-open): %v", loadErr))
	}

	violations := 0
	walkErr := filepath.WalkDir(path, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !checkMatchesExt(d.Name()) {
			return nil
		}
		content, readErr := os.ReadFile(p)
		if readErr != nil {
			return nil
		}
		violations += checkFileViolations(eng, p, content)
		return nil
	})
	if walkErr != nil {
		return fmt.Errorf("check: scan %s: %w", path, walkErr)
	}

	if violations > 0 {
		fmt.Printf("\n%d violation(s) found\n", violations)
		checkExit(1)
		return nil
	}
	fmt.Println("No violations found")
	return nil
}

func checkCannotJudge(msg string, cause error, allowed string) error {
	if config.FailClosed() {
		return &checkSetupError{msg: msg, err: cause}
	}
	fmt.Fprintln(os.Stderr, allowed)
	return nil
}

func emptyRulesetReason(dir, ruleFilter string) string {
	reason := "no rules loaded: no enabled rule matches"
	if ruleFilter != "" {
		reason += fmt.Sprintf(" the ID %q", ruleFilter)
	}
	sources := "the rule database, or the built-in kernel rules"
	if dir != "" {
		sources = "the rules dir " + dir + ", " + sources
	}
	return reason + " in " + sources
}

func checkEvalBlock(eng *goengine.Engine, tool string, inputJSON []byte) *wire.EvalResult {
	resp := eng.Evaluate(goengine.EvalRequest{
		Tool:                 tool,
		Input:                json.RawMessage(inputJSON),
		PID:                  os.Getpid(),
		RuleWriteEnforcement: false,
	})
	if resp.Matched && resp.Result != nil && resp.Result.Decision == wire.Block {
		return resp.Result
	}
	return nil
}

func checkFileViolations(eng *goengine.Engine, p string, content []byte) int {
	violations := 0
	fp := filepath.ToSlash(p)
	writeInput, _ := json.Marshal(map[string]any{"file_path": fp, "content": string(content)})
	if res := checkEvalBlock(eng, "Write", writeInput); res != nil {
		fmt.Printf("%s: [%s] %s\n", p, res.RuleID, res.Reason)
		violations++
	}

	readInput, _ := json.Marshal(map[string]any{"file_path": fp})
	if res := checkEvalBlock(eng, "Read", readInput); res != nil {
		fmt.Printf("%s: [%s] %s\n", p, res.RuleID, res.Reason)
		violations++
	}
	return violations
}

func checkMatchesExt(name string) bool {
	for _, ext := range checkSourceExtensions {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	return false
}

func checkLoadRules(ruleFilter string) []db.Rule {
	var database *db.DB
	if d, err := db.Open(config.DBPath()); err == nil {
		database = d
		defer func() { _ = database.Close() }()
	}
	var rules []db.Rule
	for _, r := range oneShotEffectiveRules("check", database, false) {
		if r.Enabled == 0 {
			continue
		}
		rules = append(rules, r)
	}

	if ruleFilter != "" {
		filtered := rules[:0]
		for _, r := range rules {
			if r.ID == ruleFilter {
				filtered = append(filtered, r)
			}
		}
		rules = filtered
	}

	return rules
}
