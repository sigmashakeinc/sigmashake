package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/serialize"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
	"github.com/spf13/cobra"
)

const demoRulesDSL = `rule demo-force-push {
  enabled true
  priority 100
  severity error
  FORCE execution
  IF command CONTAINS "git push --force"
  AND NOT command CONTAINS "--force-with-lease"
  SUBSTITUTE "git push --force-with-lease"
  MESSAGE "Force push rewritten to --force-with-lease."
}

rule demo-deny-env {
  enabled true
  priority 95
  severity error
  DENY any
  IF path CONTAINS ".env"
  OR command CONTAINS "cat .env"
  MESSAGE "Secret file access blocked."
}

rule demo-ask-deploy {
  enabled true
  priority 90
  severity warning
  ASK execution
  IF command CONTAINS "terraform apply"
  OR command CONTAINS "deploy"
  MESSAGE "Deployment requires approval."
  PROMPT "Allow this deployment?"
}
`

type demoCase struct {
	id    string
	title string
	tool  string
	input string
	want  string
}

var demoCases = []demoCase{
	{
		id:    "FORCE",
		title: "git push --force origin main",
		tool:  "Bash",
		input: `{"command":"git push --force origin main"}`,
		want:  wire.Force,
	},
	{
		id:    "DENY",
		title: "cat .env",
		tool:  "Bash",
		input: `{"command":"cat .env","path":".env"}`,
		want:  wire.Block,
	},
	{
		id:    "ASK",
		title: "terraform apply",
		tool:  "Bash",
		input: `{"command":"terraform apply"}`,
		want:  wire.Ask,
	},
	{
		id:    "ALLOW",
		title: "git status",
		tool:  "Bash",
		input: `{"command":"git status"}`,
		want:  wire.Allow,
	},
}

type demoCaseResult struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Want       string `json:"want"`
	Got        string `json:"got"`
	OK         bool   `json:"ok"`
	RuleID     string `json:"rule_id,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Substitute string `json:"substitute,omitempty"`
}

func loadDemoRules() ([]db.Rule, error) {
	parsed, err := rules.ParseRulesText(demoRulesDSL, "demo.rules")
	if err != nil {
		return nil, err
	}
	out := make([]db.Rule, 0, len(parsed))
	for _, pr := range parsed {
		if pr.Ambient {
			continue
		}
		r, derr := parsedRuleToDBRule(pr)
		if derr != nil {
			return nil, derr
		}
		out = append(out, r)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("demo rules parsed empty")
	}
	return out, nil
}

func runDemoCases(dbRules []db.Rule) ([]demoCaseResult, error) {
	_, _, ruleMeta, _, err := serialize.BuildWire(dbRules)
	if err != nil {
		return nil, err
	}
	eng := goengine.NewConfigured()
	if err := goEngineLoadRules(eng, dbRules, ruleMeta); err != nil {
		return nil, err
	}
	results := make([]demoCaseResult, 0, len(demoCases))
	for _, c := range demoCases {
		resp := eng.Evaluate(goengine.EvalRequest{
			Tool:                 c.tool,
			Input:                json.RawMessage(c.input),
			RuleWriteEnforcement: true,
		})
		got := wire.Allow
		ruleID, reason, substitute := "", "", ""
		if resp.Matched && resp.Result != nil {
			got = resp.Result.Decision
			ruleID = resp.Result.RuleID
			reason = resp.Result.Reason
			substitute = resp.Result.Substitute
		}
		results = append(results, demoCaseResult{
			ID:         c.id,
			Title:      c.title,
			Want:       c.want,
			Got:        got,
			OK:         got == c.want,
			RuleID:     ruleID,
			Reason:     reason,
			Substitute: substitute,
		})
	}
	return results, nil
}

func newDemoCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "demo",
		Short: "Simulated FORCE / DENY / ASK / ALLOW intercept (under a minute)",
		Long: `Simulated intercept (FORCE / DENY / ASK / ALLOW).

  ssg demo         canned rules, in-process engine, no live agent
  ssg demo --json  machine-readable

Does not write audit rows, start the daemon, or touch .sigmashake/rules.
FORCE is the demo primitive: git push --force → git push --force-with-lease.
Next: ssg doctor (headline is ARMED or UNGUARDED).`,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runDemo(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func runDemo(jsonOut bool) error {
	dbRules, err := loadDemoRules()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ssg demo] failed to parse demo rules: %v\n", err)
		osExit(1)
		return nil
	}
	results, err := runDemoCases(dbRules)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ssg demo] engine: %v\n", err)
		osExit(1)
		return nil
	}

	if jsonOut {
		b, _ := json.MarshalIndent(map[string]any{"simulated": true, "results": results}, "", "  ")
		fmt.Println(string(b))
		if demoAnyFailed(results) {
			osExit(1)
		}
		return nil
	}

	fmt.Printf("\nssg demo  simulated intercept (FORCE / DENY / ASK / ALLOW)\n")
	fmt.Printf("  No live agent, no audit write. Under a minute.\n")
	fmt.Printf("  Canned rules — your .sigmashake/rules untouched.\n\n")
	for _, r := range results {
		demoPrintCaseRow(r)
	}
	fmt.Println()
	if demoAnyFailed(results) {
		fmt.Printf("  %d case(s) did not match\n\n", demoFailedCount(results))
		osExit(1)
		return nil
	}
	fmt.Printf("  4/4  FORCE rewrites, DENY blocks secrets, ASK pauses, ALLOW passes.\n")
	fmt.Printf("  Next: ssg doctor   (headline is ARMED or UNGUARDED)\n\n")
	return nil
}

func demoPrintCaseRow(r demoCaseResult) {
	mark := "+"
	if !r.OK {
		mark = "x"
	}
	fmt.Printf("  %s %-6s %s\n", mark, r.ID, r.Title)
	fmt.Printf("           → %s", strings.ToUpper(r.Got))
	if r.RuleID != "" {
		fmt.Printf("  (%s)", r.RuleID)
	}
	fmt.Printf("\n")
	if r.Substitute != "" {
		fmt.Printf("           substitute: %s\n", r.Substitute)
	} else if r.Reason != "" {
		fmt.Printf("           %s\n", r.Reason)
	}
}

func demoFailedCount(results []demoCaseResult) int {
	n := 0
	for _, r := range results {
		if !r.OK {
			n++
		}
	}
	return n
}

func demoAnyFailed(results []demoCaseResult) bool {
	for _, r := range results {
		if !r.OK {
			return true
		}
	}
	return false
}
