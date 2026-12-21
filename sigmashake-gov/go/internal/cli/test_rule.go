package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
	"github.com/spf13/cobra"
)

func newTestRuleCmd() *cobra.Command {
	var explain bool
	var ctx wire.AgentContext
	cmd := &cobra.Command{
		Use:   "test-rule",
		Short: "Test rule matching (stdin JSON, --explain for trace)",
		Long: `ssg test-rule — evaluate a single tool call against the loaded rule set.

Reads a JSON tool call on stdin: {"tool": "<name>", "input": {...}}. Prints the
tool call, the final decision, and (with --explain) a priority-ordered trace of
every enabled rule showing whether it matched.

Uses the identical evaluator that governs real tool calls (ssg eval / the
PreToolUse hook) — this is a read-only diagnostic, it never writes an audit row
or applies triggers.`,
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			defer overrideStreamLive(c)()
			return runTestRuleCtx(os.Stdin, explain, ctx)
		},
	}
	cmd.Flags().BoolVar(&explain, "explain", false, "print a priority-ordered per-rule match trace")
	cmd.Flags().StringVar(&ctx.AgentID, "agent-id", "", "agent id, read by rules as input.ssg_agent_id (default: agent_id of the payload)")
	cmd.Flags().StringVar(&ctx.AgentType, "agent-type", "", "agent type, read by rules as input.ssg_agent_type (default: agent_type of the payload)")
	cmd.Flags().StringVar(&ctx.SeatRole, "seat-role", "", "seat role, read by rules as input.ssg_seat_role (default: SSG_SEAT_ROLE and .wt-seat.json)")
	cmd.Flags().StringVar(&ctx.SeatID, "seat-id", "", "seat id, read by rules as input.ssg_seat_id (default: SSG_SEAT_ID)")
	addStreamLiveFlag(cmd)
	return cmd
}

func runTestRule(stdin io.Reader, explain bool) error {
	return runTestRuleCtx(stdin, explain, wire.AgentContext{})
}

func runTestRuleCtx(stdin io.Reader, explain bool, explicit wire.AgentContext) error {
	req, ok := testRuleReadRequest(stdin, explicit)
	if !ok {
		return nil
	}

	rulesList := testRulesDBThenFiles()

	result := evalEvaluate(rulesList, req, false)

	fmt.Printf("\nTool Call: %s\n", req.Tool)
	fmt.Printf("Input: %s\n", testRuleCompactJSON(req.Input))
	if note := realPathNote(req.Tool, req.Input); note != "" {
		fmt.Printf("%s\n", note)
	}
	fmt.Println()

	if explain {
		testRuleExplain(rulesList, req)
	}

	testRulePrintDecision(result)
	return nil
}

func testRuleReadRequest(stdin io.Reader, explicit wire.AgentContext) (*wire.Request, bool) {
	raw, err := io.ReadAll(io.LimitReader(stdin, wire.MaxRequestBytes+1))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Invalid JSON input or tool call format: %v\n", err)
		osExit(1)
		return nil, false
	}
	if len(raw) > wire.MaxRequestBytes {
		fmt.Fprintln(os.Stderr, "Invalid JSON input or tool call format: input exceeds 1MB limit")
		osExit(1)
		return nil, false
	}

	req, nerr := wire.Normalize(raw)
	if nerr != nil {
		fmt.Fprintf(os.Stderr, "Invalid JSON input or tool call format: %v\n", nerr)
		osExit(1)
		return nil, false
	}
	if explicit.AgentID == "" {
		explicit.AgentID = req.AgentID
	}
	if explicit.AgentType == "" {
		explicit.AgentType = req.AgentType
	}
	c := dryRunContext(explicit)
	req.AgentID, req.AgentType, req.SeatRole, req.SeatID = c.AgentID, c.AgentType, c.SeatRole, c.SeatID
	return req, true
}

func testRulesDBThenFiles() []db.Rule {
	dbPath := config.DBPath()
	var rulesList []db.Rule
	if d, openErr := db.Open(dbPath); openErr == nil {
		if rs, listErr := d.ListRules(context.Background()); listErr == nil {
			rulesList = rs
		}
		_ = d.Close()
	}
	if len(rulesList) == 0 {
		rulesList = evalRulesFromFiles(false)
	}
	return rulesList
}

func testRulePrintDecision(result *wire.EvalResult) {
	fmt.Printf("\nFinal Decision: %s\n", strings.ToUpper(result.Decision))
	if result.RuleID != "" {
		fmt.Printf("Matched Rule: %s\n", result.RuleID)
	}
	if result.Reason != "" {
		fmt.Printf("Reason: %s\n", result.Reason)
	}
	if result.MatchedPattern != "" {
		fmt.Printf("Pattern: %s\n", result.MatchedPattern)
	}
}

func testRuleCompactJSON(raw json.RawMessage) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return string(raw)
	}
	return buf.String()
}

func testRuleExplain(rulesList []db.Rule, req *wire.Request) {
	enabled := make([]db.Rule, 0, len(rulesList))
	for _, r := range rulesList {
		if r.Enabled != 0 {
			enabled = append(enabled, r)
		}
	}
	sort.SliceStable(enabled, func(i, j int) bool {
		return enabled[i].Priority > enabled[j].Priority
	})

	fmt.Println("Rule Evaluation Order:")
	fmt.Println()
	for _, r := range enabled {
		single := evalEvaluate([]db.Rule{r}, req, false)
		matches := single.RuleID == r.ID

		mark := "✗"
		if matches {
			mark = "✓"
		}
		fmt.Printf("[%s] %s (priority %d)\n", mark, r.ID, r.Priority)
		fmt.Printf("    %s %s — %s\n", strings.ToUpper(r.Decision), r.Target, r.Message)

		if matches {
			for _, line := range testRuleConditionLines(r.Groups) {
				fmt.Printf("    matched: %s\n", line)
			}
		}
	}
}

func testRuleConditionLines(groupsJSON string) []string {
	if groupsJSON == "" {
		return nil
	}
	var groups []rules.ConditionGroup
	if err := json.Unmarshal([]byte(groupsJSON), &groups); err != nil {
		return nil
	}
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		for _, c := range g.Conditions {
			out = append(out, fmt.Sprintf("%s %s %q", c.Field, c.Operator, c.Value))
		}
	}
	return out
}
