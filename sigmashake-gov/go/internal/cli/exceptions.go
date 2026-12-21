package cli

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/spf13/cobra"
)

var excReasons = []string{
	"false_positive",
	"accepted_risk",
	"compensating_control",
	"mitigated",
	"not_applicable",
	"wont_fix",
	"temporary",
	"deprecated_path",
	"maintenance_window",
	"vendor_dependency",
}

var excReasonsRequiringExpiry = sync.OnceValue(func() map[string]bool {
	return map[string]bool{
		"accepted_risk":        true,
		"compensating_control": true,
		"mitigated":            true,
		"temporary":            true,
		"deprecated_path":      true,
		"maintenance_window":   true,
		"vendor_dependency":    true,
	}
})

var excOperatorTags = sync.OnceValue(func() map[string]int {
	return map[string]int{
		"CONTAINS":      0,
		"GLOB":          1,
		"REGEX":         2,
		"STARTS_WITH":   3,
		"ENDS_WITH":     4,
		"EQUALS":        5,
		"WORD":          6,
		"LINE_CONTAINS": 7,
		"LINE_REGEX":    8,
	}
})

var excValidOperators = sync.OnceValue(func() map[string]bool {
	return map[string]bool{
		"CONTAINS":         true,
		"GLOB":             true,
		"REGEX":            true,
		"STARTS_WITH":      true,
		"ENDS_WITH":        true,
		"EQUALS":           true,
		"WORD":             true,
		"LINE_CONTAINS":    true,
		"LINE_REGEX":       true,
		"LENGTH_GT":        true,
		"LENGTH_LT":        true,
		"TOKENS_GT":        true,
		"TOKENS_LT":        true,
		"THREAT_MATCH":     true,
		"THREAT_MATCH_ASK": true,

		"OWNED_EGRESS":            true,
		"OWNED_EGRESS_PIPE_SHELL": true,
	}
})

func excIsOperator(v string) bool {
	return excValidOperators()[v]
}

var excBuiltinFields = sync.OnceValue(func() map[string]bool {
	return map[string]bool{
		"command": true,
		"path":    true,
		"content": true,
		"tool":    true,
	}
})

func excIsField(v string) bool {
	if excBuiltinFields()[v] {
		return true
	}
	return strings.HasPrefix(v, "input.") && len(v) > len("input.")
}

func excValidateConditionGroups(groups []excConditionGroup) error {
	for gi, g := range groups {
		for ci, c := range g.Conditions {
			if !excIsField(c.Field) {
				return fmt.Errorf("groups[%d].conditions[%d].field: invalid value %q", gi, ci, c.Field)
			}
			if !excIsOperator(c.Operator) {
				return fmt.Errorf("groups[%d].conditions[%d].operator: invalid value %q", gi, ci, c.Operator)
			}
		}
	}
	return nil
}

func excIsReason(v string) bool {
	for _, r := range excReasons {
		if r == v {
			return true
		}
	}
	return false
}

func excReasonRequiresApprover(reason string) bool {
	return reason == "accepted_risk" || reason == "compensating_control"
}

type excCondition struct {
	Field    string `json:"field"`
	Operator string `json:"operator"`
	OpTag    *int   `json:"opTag,omitempty"`
	Value    string `json:"value"`
	Negate   bool   `json:"negate"`
}

type excConditionGroup struct {
	Conditions []excCondition `json:"conditions"`
}

type excRuleException struct {
	ID            string              `json:"id"`
	Reason        string              `json:"reason"`
	Justification string              `json:"justification"`
	Groups        []excConditionGroup `json:"groups"`
	CreatedAt     int64               `json:"created_at"`
	CreatedBy     string              `json:"created_by"`
	ExpiresAt     *int64              `json:"expires_at,omitempty"`
	ApprovedBy    *string             `json:"approved_by,omitempty"`
	LastReviewed  *int64              `json:"last_reviewed_at,omitempty"`
	SourceID      *string             `json:"source_id,omitempty"`
	Note          *string             `json:"note,omitempty"`
}

type excSource struct {
	ID            string  `json:"id"`
	URL           string  `json:"url"`
	Auth          *string `json:"auth,omitempty"`
	IntervalSec   int     `json:"interval_sec"`
	LastFetchedAt *int64  `json:"last_fetched_at,omitempty"`
	Etag          *string `json:"etag,omitempty"`
	LastCount     *int64  `json:"last_count,omitempty"`
	LastError     *string `json:"last_error,omitempty"`
}

type excAuditEntry struct {
	ExceptionID string  `json:"exception_id"`
	RuleID      string  `json:"rule_id"`
	Action      string  `json:"action"`
	Actor       string  `json:"actor"`
	Timestamp   int64   `json:"timestamp"`
	Detail      *string `json:"detail,omitempty"`
}

type excRule struct {
	id         string
	exceptions []excRuleException
}

type excFlags struct {
	jsonOut       bool
	rule          string
	reason        string
	justification string
	expires       string
	approvedBy    string
	actor         string
	note          string
	source        string
	url           string
	auth          string
	interval      string
	limit         int
	matchField    string
	matchOp       string
	matchValue    string
}

func newExceptionsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "exceptions",
		Aliases: []string{"exception"},
		Short:   "Manage per-rule exceptions (waivers) with an industry-standard reason taxonomy",
		Long: `Manage per-rule waivers (exceptions).

AI-native by design: every command supports --json output; every write emits an
exception_audit row. Reason codes follow the industry-standard taxonomy
(Wiz / Prisma Cloud / SOC 2 / NIST SP 800-30):

  false_positive        Rule misfires; not a real violation
  accepted_risk         Known violation; business chose to accept (expiry + approver REQUIRED)
  compensating_control  Alternative control mitigates the risk (expiry + approver REQUIRED)
  mitigated             Risk reduced but not fully (expiry REQUIRED)
  not_applicable        Rule scope doesn't fit this context
  wont_fix              Acknowledged, no remediation planned
  temporary             Time-boxed bypass while remediation in flight (expiry REQUIRED)
  deprecated_path       Code/asset slated for removal (expiry REQUIRED)
  maintenance_window    Active during a defined operational window (expiry REQUIRED)
  vendor_dependency     Upstream/transitive — can't fix locally (expiry REQUIRED)`,
		RunE: unknownSubcommandRunE,
	}

	cmd.AddCommand(
		newExcListCmd(),
		newExcReasonsCmd(),
		newExcAddCmd(),
		newExcRevokeCmd(),
		newExcExtendCmd(),
		newExcReviewCmd(),
		newExcExpireCheckCmd(),
		newExcSourcesCmd(),
		newExcSyncCmd(),
		newExcAuditCmd(),
	)
	return cmd
}

func newExcListCmd() *cobra.Command {
	var f excFlags
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List active waivers from all rules",
		RunE: func(_ *cobra.Command, _ []string) error {
			rules, err := excLoadRules()
			if err != nil {
				return fmt.Errorf("exceptions list: %w", err)
			}
			return excRunList(rules, f)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.rule, "rule", "", "filter to a single rule ID")
	fl.BoolVar(&f.jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

type excListItem struct {
	RuleID        string  `json:"rule_id"`
	ExceptionID   string  `json:"exception_id"`
	Reason        string  `json:"reason"`
	ExpiresAt     *int64  `json:"expires_at"`
	Expired       bool    `json:"expired"`
	CreatedAt     int64   `json:"created_at"`
	CreatedBy     string  `json:"created_by"`
	SourceID      *string `json:"source_id"`
	Justification string  `json:"justification"`
}

func excRunList(rules []excRule, f excFlags) error {
	items := excListItems(rules, f.rule, excNowMs())

	if f.jsonOut {
		return excEmitJSON(map[string]any{"ok": true, "exceptions": items})
	}
	if len(items) == 0 {
		fmt.Fprintln(os.Stdout, "No exceptions found.")
		return nil
	}
	for _, ex := range items {
		excPrintListItem(ex)
	}
	return nil
}

func excListItems(rules []excRule, ruleFilter string, now int64) []excListItem {
	items := make([]excListItem, 0, len(rules))
	for _, rule := range rules {
		if ruleFilter != "" && rule.id != ruleFilter {
			continue
		}
		for _, ex := range rule.exceptions {
			expired := ex.ExpiresAt != nil && *ex.ExpiresAt <= now
			items = append(items, excListItem{
				RuleID:        rule.id,
				ExceptionID:   excShortID(rule.id, ex.ID),
				Reason:        ex.Reason,
				ExpiresAt:     ex.ExpiresAt,
				Expired:       expired,
				CreatedAt:     ex.CreatedAt,
				CreatedBy:     ex.CreatedBy,
				SourceID:      ex.SourceID,
				Justification: ex.Justification,
			})
		}
	}
	return items
}

func excPrintListItem(ex excListItem) {
	expires := "never"
	if ex.ExpiresAt != nil {
		expires = time.UnixMilli(*ex.ExpiresAt).UTC().Format("2006-01-02")
	}
	status := ""
	if ex.Expired {
		status = " [EXPIRED]"
	}
	fmt.Fprintf(os.Stdout, "%s/%s  %s  expires=%s  by=%s%s\n",
		ex.RuleID, ex.ExceptionID, padRight(ex.Reason, 22), expires, ex.CreatedBy, status)
	fmt.Fprintf(os.Stdout, "  %s\n", ex.Justification)
}

func newExcReasonsCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "reasons",
		Short: "Show the industry-standard exception reason taxonomy",
		RunE: func(_ *cobra.Command, _ []string) error {
			return excRunReasons(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func excRunReasons(jsonOut bool) error {
	type reasonView struct {
		Code             string `json:"code"`
		RequiresExpiry   bool   `json:"requires_expiry"`
		RequiresApprover bool   `json:"requires_approver"`
	}
	views := make([]reasonView, 0, len(excReasons))
	for _, r := range excReasons {
		views = append(views, reasonView{
			Code:             r,
			RequiresExpiry:   excReasonsRequiringExpiry()[r],
			RequiresApprover: excReasonRequiresApprover(r),
		})
	}
	if jsonOut {
		return excEmitJSON(map[string]any{"ok": true, "reasons": views})
	}
	fmt.Fprintln(os.Stdout, "Industry-standard exception reasons:")
	for _, r := range views {
		var tags []string
		if r.RequiresExpiry {
			tags = append(tags, "expiry-required")
		}
		if r.RequiresApprover {
			tags = append(tags, "approver-required")
		}
		tagStr := ""
		if len(tags) > 0 {
			tagStr = "[" + strings.Join(tags, ", ") + "]"
		}
		fmt.Fprintf(os.Stdout, "  %s  %s\n", padRight(r.Code, 22), tagStr)
	}
	return nil
}

func newExcAddCmd() *cobra.Command {
	var f excFlags
	cmd := &cobra.Command{
		Use:   "add <rule-id>",
		Short: "Create a waiver for a rule",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			rules, err := excLoadRules()
			if err != nil {
				return fmt.Errorf("exceptions add: %w", err)
			}
			ruleID := ""
			if len(args) > 0 {
				ruleID = args[0]
			}
			return excRunAdd(rules, ruleID, f)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.reason, "reason", "", "reason code (run `ssg exceptions reasons`)")
	fl.StringVar(&f.justification, "justification", "", "free-text rationale (min 10 chars)")
	fl.StringVar(&f.expires, "expires", "", "expiry as duration (30d, 6M, 1y) or ISO-8601 date")
	fl.StringVar(&f.approvedBy, "approved-by", "", "approver identity (required for accepted_risk / compensating_control)")
	fl.StringVar(&f.note, "note", "", "Claude-readable note surfaced when the exception fires")
	fl.StringVar(&f.matchField, "match-field", "", "single match condition field (e.g. command)")
	fl.StringVar(&f.matchOp, "match-op", "", "single match condition operator (e.g. CONTAINS)")
	fl.StringVar(&f.matchValue, "match-value", "", "single match condition value")
	fl.StringVar(&f.actor, "actor", "", "identity recorded in the audit trail")
	fl.BoolVar(&f.jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func excRunAdd(rules []excRule, ruleID string, f excFlags) error {
	if ruleID == "" {
		return excFail("rule-id required: ssg exceptions add <rule-id> ...", f.jsonOut)
	}
	rule := excFindRule(rules, ruleID)
	if rule == nil {
		return excFail(fmt.Sprintf("rule %q not found", ruleID), f.jsonOut)
	}
	reason, err := excAddCheckReason(f)
	if err != nil {
		return err
	}

	now := excNowMs()
	expiresAt, err := excAddExpiry(f, reason, now)
	if err != nil {
		return err
	}

	groups, err := excAddMatchGroups(f)
	if err != nil {
		return err
	}

	actor := excDetectActor(f)
	candidate := excAddCandidate(rule, reason, f, groups, now, actor, expiresAt)

	if err := excValidateException(&candidate); err != nil {
		return excFail("validation: "+err.Error(), f.jsonOut)
	}

	merged := append(append([]excRuleException{}, rule.exceptions...), candidate)

	err = excSaveWithAudit("add", rule.id, merged, func() excAuditEntry {
		detail := excMarshalDetail(map[string]any{"reason": reason, "expires_at": excNullableInt(expiresAt)})
		return excAuditEntry{
			ExceptionID: candidate.ID,
			RuleID:      rule.id,
			Action:      "created",
			Actor:       actor,
			Timestamp:   now,
			Detail:      &detail,
		}
	})
	if err != nil {
		return err
	}

	shortID := excShortID(rule.id, candidate.ID)
	if f.jsonOut {
		return excEmitJSON(map[string]any{
			"ok":           true,
			"rule_id":      rule.id,
			"exception_id": shortID,
			"reason":       reason,
			"expires_at":   excNullableInt(expiresAt),
		})
	}
	fmt.Fprintf(os.Stdout, "exception %s/%s created (reason=%s)\n", rule.id, shortID, reason)
	return nil
}

func excAddCheckReason(f excFlags) (string, error) {
	reason := strings.TrimSpace(f.reason)
	if reason == "" {
		return "", excFail("--reason required (run `ssg exceptions reasons` for list)", f.jsonOut)
	}
	if !excIsReason(reason) {
		return "", excFail(fmt.Sprintf("invalid --reason %q (run `ssg exceptions reasons`)", reason), f.jsonOut)
	}
	if strings.TrimSpace(f.justification) == "" || len(strings.TrimSpace(f.justification)) < 10 {
		return "", excFail("--justification required (min 10 chars)", f.jsonOut)
	}
	if excReasonRequiresApprover(reason) && f.approvedBy == "" {
		return "", excFail(fmt.Sprintf("--approved-by required for reason %s", reason), f.jsonOut)
	}
	return reason, nil
}

func excAddExpiry(f excFlags, reason string, now int64) (*int64, error) {
	var expiresAt *int64
	if f.expires != "" {
		v, err := excParseDuration(f.expires, now)
		if err != nil {
			return nil, excFail(err.Error(), f.jsonOut)
		}
		expiresAt = &v
	}
	if excReasonsRequiringExpiry()[reason] && expiresAt == nil {
		return nil, excFail(fmt.Sprintf("--expires required for reason %s", reason), f.jsonOut)
	}
	return expiresAt, nil
}

func excAddMatchGroups(f excFlags) ([]excConditionGroup, error) {
	groups := []excConditionGroup{}
	if f.matchField == "" && f.matchOp == "" && f.matchValue == "" {
		return groups, nil
	}
	if f.matchField == "" || f.matchOp == "" || f.matchValue == "" {
		return nil, excFail(
			"partial match: provide all of --match-field --match-op --match-value (or omit all for rule-wide waiver)",
			f.jsonOut)
	}
	opTag, ok := excOperatorTags()[f.matchOp]
	if !ok {
		return nil, excFail(fmt.Sprintf("unknown operator %q", f.matchOp), f.jsonOut)
	}
	tag := opTag
	groups = append(groups, excConditionGroup{
		Conditions: []excCondition{{
			Field:    f.matchField,
			Operator: f.matchOp,
			OpTag:    &tag,
			Value:    f.matchValue,
			Negate:   false,
		}},
	})
	return groups, nil
}

func excAddCandidate(rule *excRule, reason string, f excFlags, groups []excConditionGroup, now int64, actor string, expiresAt *int64) excRuleException {
	localID := fmt.Sprintf("%s-%s", reason, strconv.FormatInt(now, 36))
	candidate := excRuleException{
		ID:            fmt.Sprintf("%s/%s", rule.id, localID),
		Reason:        reason,
		Justification: strings.TrimSpace(f.justification),
		Groups:        groups,
		CreatedAt:     now,
		CreatedBy:     actor,
		ExpiresAt:     expiresAt,
	}
	if f.approvedBy != "" {
		ab := f.approvedBy
		candidate.ApprovedBy = &ab
	}
	if f.note != "" {
		nt := f.note
		candidate.Note = &nt
	}
	return candidate
}

func excSaveWithAudit(cmd, ruleID string, exceptions []excRuleException, mkEntry func() excAuditEntry) error {
	d, err := excOpenDB()
	if err != nil {
		return fmt.Errorf("exceptions %s: %w", cmd, err)
	}
	defer d.Close()
	if err := excSaveExceptions(d, ruleID, exceptions); err != nil {
		return fmt.Errorf("exceptions %s: %w", cmd, err)
	}
	if err := excAppendAudit(d, mkEntry()); err != nil {
		return fmt.Errorf("exceptions %s: %w", cmd, err)
	}
	return nil
}

func newExcRevokeCmd() *cobra.Command {
	var f excFlags
	cmd := &cobra.Command{
		Use:     "revoke <rule-id> <local-id>",
		Aliases: []string{"remove", "delete"},
		Short:   "Remove a waiver",
		Long: `Remove a waiver by rule id and local id.

The <local-id> is the SHORT, unqualified form (e.g. "false_positive-l9z7x"),
NOT the fully-qualified "<rule-id>/<local-id>" form. The command internally
joins them as "<rule-id>/<local-id>"; passing an already-qualified id as
<local-id> will not match.`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			rules, err := excLoadRules()
			if err != nil {
				return fmt.Errorf("exceptions revoke: %w", err)
			}
			ruleID, localID := excTwoArgs(args)
			return excRunRevoke(rules, ruleID, localID, f)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.actor, "actor", "", "identity recorded in the audit trail")
	fl.BoolVar(&f.jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func excRunRevoke(rules []excRule, ruleID, localID string, f excFlags) error {
	if ruleID == "" || localID == "" {
		return excFail("usage: ssg exceptions revoke <rule-id> <exception-local-id>", f.jsonOut)
	}
	rule, err := excRuleWithExceptions(rules, ruleID, f)
	if err != nil {
		return err
	}
	ex, remaining, found := excSplitException(rule, ruleID+"/"+localID)
	if !found {
		return excFail(fmt.Sprintf("exception %q not found on rule %q", localID, ruleID), f.jsonOut)
	}

	actor := excDetectActor(f)
	err = excSaveWithAudit("revoke", rule.id, remaining, func() excAuditEntry {
		return excAuditEntry{
			ExceptionID: ex.ID,
			RuleID:      rule.id,
			Action:      "revoked",
			Actor:       actor,
			Timestamp:   excNowMs(),
		}
	})
	if err != nil {
		return err
	}

	if f.jsonOut {
		return excEmitJSON(map[string]any{"ok": true, "rule_id": ruleID, "exception_id": localID})
	}
	fmt.Fprintf(os.Stdout, "exception %s/%s revoked\n", ruleID, localID)
	return nil
}

func excRuleWithExceptions(rules []excRule, ruleID string, f excFlags) (*excRule, error) {
	rule := excFindRule(rules, ruleID)
	if rule == nil || len(rule.exceptions) == 0 {
		return nil, excFail(fmt.Sprintf("rule %q has no exceptions", ruleID), f.jsonOut)
	}
	return rule, nil
}

func excExceptionIndex(rule *excRule, fullID string) int {
	for i, e := range rule.exceptions {
		if e.ID == fullID {
			return i
		}
	}
	return -1
}

func excSplitException(rule *excRule, fullID string) (ex excRuleException, remaining []excRuleException, found bool) {
	remaining = make([]excRuleException, 0, len(rule.exceptions))
	for _, e := range rule.exceptions {
		if e.ID == fullID {
			found = true
			ex = e
			continue
		}
		remaining = append(remaining, e)
	}
	return ex, remaining, found
}

func newExcExtendCmd() *cobra.Command {
	var f excFlags
	cmd := &cobra.Command{
		Use:   "extend <rule-id> <local-id>",
		Short: "Push a waiver's expiry forward",
		Long: `Push a waiver's expiry forward.

The <local-id> is the SHORT, unqualified form, NOT "<rule-id>/<local-id>".
--expires accepts a duration (30d, 6M, 1y) or an ISO-8601 date.`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			rules, err := excLoadRules()
			if err != nil {
				return fmt.Errorf("exceptions extend: %w", err)
			}
			ruleID, localID := excTwoArgs(args)
			return excRunExtend(rules, ruleID, localID, f)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.expires, "expires", "", "new expiry as duration (30d, 6M, 1y) or ISO-8601 date")
	fl.StringVar(&f.actor, "actor", "", "identity recorded in the audit trail")
	fl.BoolVar(&f.jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func excRunExtend(rules []excRule, ruleID, localID string, f excFlags) error {
	if ruleID == "" || localID == "" || f.expires == "" {
		return excFail("usage: ssg exceptions extend <rule-id> <exception-local-id> --expires=<iso|duration>", f.jsonOut)
	}
	rule, err := excRuleWithExceptions(rules, ruleID, f)
	if err != nil {
		return err
	}
	idx := excExceptionIndex(rule, ruleID+"/"+localID)
	if idx < 0 {
		return excFail(fmt.Sprintf("exception %q not found on rule %q", localID, ruleID), f.jsonOut)
	}
	newExpires, err := excParseDuration(f.expires, excNowMs())
	if err != nil {
		return excFail(err.Error(), f.jsonOut)
	}

	exceptions := append([]excRuleException{}, rule.exceptions...)
	updated := exceptions[idx]
	ne := newExpires
	updated.ExpiresAt = &ne
	exceptions[idx] = updated

	actor := excDetectActor(f)
	err = excSaveWithAudit("extend", rule.id, exceptions, func() excAuditEntry {
		detail := excMarshalDetail(map[string]any{"new_expires_at": newExpires})
		return excAuditEntry{
			ExceptionID: updated.ID,
			RuleID:      rule.id,
			Action:      "extended",
			Actor:       actor,
			Timestamp:   excNowMs(),
			Detail:      &detail,
		}
	})
	if err != nil {
		return err
	}

	if f.jsonOut {
		return excEmitJSON(map[string]any{
			"ok":           true,
			"rule_id":      ruleID,
			"exception_id": localID,
			"expires_at":   newExpires,
		})
	}
	fmt.Fprintf(os.Stdout, "exception %s/%s extended to %s\n",
		ruleID, localID, time.UnixMilli(newExpires).UTC().Format(excISO8601))
	return nil
}

func newExcReviewCmd() *cobra.Command {
	var f excFlags
	cmd := &cobra.Command{
		Use:   "review <rule-id> <local-id>",
		Short: "Mark a waiver reviewed (stamps last_reviewed_at=now)",
		Long: `Mark a waiver reviewed.

The <local-id> is the SHORT, unqualified form, NOT "<rule-id>/<local-id>".`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			rules, err := excLoadRules()
			if err != nil {
				return fmt.Errorf("exceptions review: %w", err)
			}
			ruleID, localID := excTwoArgs(args)
			return excRunReview(rules, ruleID, localID, f)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.actor, "actor", "", "identity recorded in the audit trail")
	fl.BoolVar(&f.jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func excRunReview(rules []excRule, ruleID, localID string, f excFlags) error {
	if ruleID == "" || localID == "" {
		return excFail("usage: ssg exceptions review <rule-id> <exception-local-id>", f.jsonOut)
	}
	rule, err := excRuleWithExceptions(rules, ruleID, f)
	if err != nil {
		return err
	}
	idx := excExceptionIndex(rule, ruleID+"/"+localID)
	if idx < 0 {
		return excFail(fmt.Sprintf("exception %q not found on rule %q", localID, ruleID), f.jsonOut)
	}
	now := excNowMs()
	exceptions := append([]excRuleException{}, rule.exceptions...)
	updated := exceptions[idx]
	rv := now
	updated.LastReviewed = &rv
	exceptions[idx] = updated

	actor := excDetectActor(f)
	err = excSaveWithAudit("review", rule.id, exceptions, func() excAuditEntry {
		return excAuditEntry{
			ExceptionID: updated.ID,
			RuleID:      rule.id,
			Action:      "reviewed",
			Actor:       actor,
			Timestamp:   now,
		}
	})
	if err != nil {
		return err
	}

	if f.jsonOut {
		return excEmitJSON(map[string]any{
			"ok":               true,
			"rule_id":          ruleID,
			"exception_id":     localID,
			"last_reviewed_at": now,
		})
	}
	fmt.Fprintf(os.Stdout, "exception %s/%s marked reviewed\n", ruleID, localID)
	return nil
}

func newExcExpireCheckCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:     "expire-check",
		Aliases: []string{"expired"},
		Short:   "List expired and soon-to-expire (≤14d) waivers",
		RunE: func(_ *cobra.Command, _ []string) error {
			rules, err := excLoadRules()
			if err != nil {
				return fmt.Errorf("exceptions expire-check: %w", err)
			}
			return excRunExpireCheck(rules, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func excRunExpireCheck(rules []excRule, jsonOut bool) error {
	now := excNowMs()
	soon := now + 14*86_400_000
	type entry struct {
		RuleID      string `json:"rule_id"`
		ExceptionID string `json:"exception_id"`
		ExpiresAt   int64  `json:"expires_at"`
	}
	expired := []entry{}
	expiring := []entry{}
	for _, rule := range rules {
		for _, ex := range rule.exceptions {
			if ex.ExpiresAt == nil {
				continue
			}
			e := entry{
				RuleID:      rule.id,
				ExceptionID: excShortID(rule.id, ex.ID),
				ExpiresAt:   *ex.ExpiresAt,
			}
			if *ex.ExpiresAt <= now {
				expired = append(expired, e)
			} else if *ex.ExpiresAt <= soon {
				expiring = append(expiring, e)
			}
		}
	}
	if jsonOut {
		return excEmitJSON(map[string]any{
			"ok":                  true,
			"expired":             expired,
			"expiring_within_14d": expiring,
		})
	}
	fmt.Fprintf(os.Stdout, "%d expired, %d expiring within 14d\n", len(expired), len(expiring))
	for _, e := range expired {
		fmt.Fprintf(os.Stdout, "  EXPIRED %s/%s\n", e.RuleID, e.ExceptionID)
	}
	for _, e := range expiring {
		days := (e.ExpiresAt - now + 86_400_000 - 1) / 86_400_000
		fmt.Fprintf(os.Stdout, "  soon    %s/%s  (%dd left)\n", e.RuleID, e.ExceptionID, days)
	}
	return nil
}

func newExcSourcesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sources",
		Short: "Manage remote exception feed configuration",
		RunE:  unknownSubcommandRunE,
	}
	cmd.AddCommand(
		newExcSourcesListCmd(),
		newExcSourcesAddCmd(),
		newExcSourcesRemoveCmd(),
	)
	return cmd
}

func newExcSourcesListCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List configured remote exception sources",
		RunE: func(_ *cobra.Command, _ []string) error {
			return excRunSourcesList(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func excRunSourcesList(jsonOut bool) error {
	d, err := excOpenDB()
	if err != nil {
		return fmt.Errorf("exceptions sources list: %w", err)
	}
	defer d.Close()
	sources, err := excGetSources(d)
	if err != nil {
		return fmt.Errorf("exceptions sources list: %w", err)
	}
	if jsonOut {
		return excEmitJSON(map[string]any{"ok": true, "sources": sources})
	}
	if len(sources) == 0 {
		fmt.Fprintln(os.Stdout, "No exception sources configured.")
		return nil
	}
	for _, s := range sources {
		last := "never"
		if s.LastFetchedAt != nil {
			last = time.UnixMilli(*s.LastFetchedAt).UTC().Format(excISO8601)
		}
		count := "-"
		if s.LastCount != nil {
			count = strconv.FormatInt(*s.LastCount, 10)
		}
		fmt.Fprintf(os.Stdout, "%s\n  url=%s\n  interval=%ds  last_fetched=%s  last_count=%s\n",
			s.ID, s.URL, s.IntervalSec, last, count)
		if s.LastError != nil {
			fmt.Fprintf(os.Stdout, "  last_error: %s\n", *s.LastError)
		}
	}
	return nil
}

func newExcSourcesAddCmd() *cobra.Command {
	var f excFlags
	cmd := &cobra.Command{
		Use:   "add <id> [url]",
		Short: "Register a remote exception source",
		Long: `Register a remote exception source.

The URL may be given positionally or via --url. --auth accepts
"bearer:<token>" or "header:Name=Value". --interval is in seconds (default 3600).`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			id := ""
			if len(args) > 0 {
				id = args[0]
			}
			url := f.url
			if url == "" && len(args) > 1 {
				url = args[1]
			}
			return excRunSourcesAdd(id, url, f)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.url, "url", "", "feed URL (http/https)")
	fl.StringVar(&f.auth, "auth", "", "auth header: bearer:<token> or header:Name=Value")
	fl.StringVar(&f.interval, "interval", "", "refresh interval in seconds (default 3600, min 60)")
	fl.BoolVar(&f.jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func excRunSourcesAdd(id, url string, f excFlags) error {
	if id == "" || url == "" {
		return excFail("usage: ssg exceptions sources add <id> <url> [--auth=…] [--interval=3600]", f.jsonOut)
	}
	interval := 3600
	if f.interval != "" {
		if n, err := strconv.Atoi(f.interval); err == nil {
			interval = n
		}
	}
	source := excSource{ID: id, URL: url, IntervalSec: interval}
	if f.auth != "" {
		a := f.auth
		source.Auth = &a
	}
	d, err := excOpenDB()
	if err != nil {
		return fmt.Errorf("exceptions sources add: %w", err)
	}
	defer d.Close()
	if err := excUpsertSource(d, source); err != nil {
		return fmt.Errorf("exceptions sources add: %w", err)
	}
	if f.jsonOut {
		return excEmitJSON(map[string]any{"ok": true, "source": source})
	}
	fmt.Fprintf(os.Stdout, "source %q registered → %s\n", id, url)
	return nil
}

func newExcSourcesRemoveCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:     "remove <id>",
		Aliases: []string{"delete", "rm"},
		Short:   "Remove a remote exception source",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			id := ""
			if len(args) > 0 {
				id = args[0]
			}
			return excRunSourcesRemove(id, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func excRunSourcesRemove(id string, jsonOut bool) error {
	if id == "" {
		return excFail("usage: ssg exceptions sources remove <id>", jsonOut)
	}
	d, err := excOpenDB()
	if err != nil {
		return fmt.Errorf("exceptions sources remove: %w", err)
	}
	defer d.Close()
	if err := excDeleteSource(d, id); err != nil {
		return fmt.Errorf("exceptions sources remove: %w", err)
	}
	if jsonOut {
		return excEmitJSON(map[string]any{"ok": true, "source_id": id})
	}
	fmt.Fprintf(os.Stdout, "source %q removed\n", id)
	return nil
}

func newExcSyncCmd() *cobra.Command {
	var f excFlags
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Pull remote exception feeds and merge them into matching rules",
		RunE: func(_ *cobra.Command, _ []string) error {
			rules, err := excLoadRules()
			if err != nil {
				return fmt.Errorf("exceptions sync: %w", err)
			}
			return excRunSync(rules, f)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.source, "source", "", "sync only this source id")
	fl.BoolVar(&f.jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

type excSyncResult struct {
	SourceID string `json:"source_id"`
	Status   string `json:"status"`
	Fetched  int    `json:"fetched"`
	Error    string `json:"error,omitempty"`
}

func excRunSync(rules []excRule, f excFlags) error {
	d, err := excOpenDB()
	if err != nil {
		return fmt.Errorf("exceptions sync: %w", err)
	}
	allSources, err := excGetSources(d)
	d.Close()
	if err != nil {
		return fmt.Errorf("exceptions sync: %w", err)
	}

	sources := excFilterSources(allSources, f.source)
	if len(sources) == 0 {
		if f.jsonOut {
			return excEmitJSON(map[string]any{"ok": true, "synced": []excSyncResult{}})
		}
		fmt.Fprintln(os.Stdout, "No matching exception sources to sync.")
		return nil
	}

	ruleByID := make(map[string]*excRule, len(rules))
	for i := range rules {
		ruleByID[rules[i].id] = &rules[i]
	}

	results := make([]excSyncResult, 0, len(sources))
	actor := excDetectActor(f)
	client := &http.Client{Timeout: 30 * time.Second}

	for _, source := range sources {
		results = append(results, excSyncOne(source, client, ruleByID, actor))
	}

	if f.jsonOut {
		return excEmitJSON(map[string]any{"ok": true, "synced": results})
	}
	for _, r := range results {
		excPrintSyncResult(r)
	}
	return nil
}

func excPrintSyncResult(r excSyncResult) {
	switch r.Status {
	case "ok":
		fmt.Fprintf(os.Stdout, "  %s: ingested %d\n", r.SourceID, r.Fetched)
	case "not-modified":
		fmt.Fprintf(os.Stdout, "  %s: not modified (304)\n", r.SourceID)
	default:
		fmt.Fprintf(os.Stdout, "  %s: error — %s\n", r.SourceID, r.Error)
	}
}

func excFilterSources(all []excSource, want string) []excSource {
	var sources []excSource
	for _, s := range all {
		if want == "" || s.ID == want {
			sources = append(sources, s)
		}
	}
	return sources
}

func excSyncOne(source excSource, client *http.Client, ruleByID map[string]*excRule, actor string) excSyncResult {
	body, etag, res, ok := excSyncFetch(source, client)
	if !ok {
		return res
	}

	rawList, parseErr := excExtractList(body)
	if parseErr != nil {
		return excSyncRecordError(source, parseErr.Error())
	}

	touched, ingested := excSyncIngest(rawList, source, ruleByID)

	dbW, e := excOpenDB()
	if e != nil {
		return excSyncResult{SourceID: source.ID, Status: "error", Error: e.Error()}
	}
	excSyncPersist(dbW, touched, source, actor, ruleByID)
	excSyncMarkOK(dbW, source, ingested, etag)
	dbW.Close()

	return excSyncResult{SourceID: source.ID, Status: "ok", Fetched: ingested}
}

func excSyncUpdateState(source excSource, patch func(*excSource)) {
	s := source
	patch(&s)
	d2, e := excOpenDB()
	if e != nil {
		return
	}
	_ = excUpsertSource(d2, s)
	d2.Close()
}

func excSyncRecordError(source excSource, msg string) excSyncResult {
	now := excNowMs()
	excSyncUpdateState(source, func(s *excSource) { s.LastError = &msg; s.LastFetchedAt = &now })
	return excSyncResult{SourceID: source.ID, Status: "error", Error: msg}
}

func excSyncHeaders(source excSource) map[string]string {
	headers := map[string]string{"accept": "application/json"}
	if source.Auth != nil {
		auth := *source.Auth
		if strings.HasPrefix(auth, "bearer:") {
			headers["authorization"] = "Bearer " + auth[len("bearer:"):]
		} else if strings.HasPrefix(auth, "header:") {
			rest := auth[len("header:"):]
			if eq := strings.Index(rest, "="); eq > 0 {
				headers[strings.ToLower(rest[:eq])] = rest[eq+1:]
			}
		}
	}
	if source.Etag != nil {
		headers["if-none-match"] = *source.Etag
	}
	return headers
}

func excSyncFetch(source excSource, client *http.Client) (body []byte, etag string, res excSyncResult, ok bool) {
	headers := excSyncHeaders(source)

	req, reqErr := http.NewRequest(http.MethodGet, source.URL, nil)
	if reqErr != nil {
		return nil, "", excSyncRecordError(source, reqErr.Error()), false
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, doErr := client.Do(req)
	if doErr != nil {
		return nil, "", excSyncRecordError(source, doErr.Error()), false
	}

	if resp.StatusCode == http.StatusNotModified {
		resp.Body.Close()
		now := excNowMs()
		excSyncUpdateState(source, func(s *excSource) { s.LastFetchedAt = &now })
		return nil, "", excSyncResult{SourceID: source.ID, Status: "not-modified"}, false
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, "", excSyncRecordError(source, fmt.Sprintf("HTTP %d", resp.StatusCode)), false
	}

	etag = resp.Header.Get("etag")
	body, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	if readErr != nil {
		return nil, "", excSyncRecordError(source, readErr.Error()), false
	}
	return body, etag, excSyncResult{}, true
}

func excSyncIngest(rawList []map[string]any, source excSource, ruleByID map[string]*excRule) (map[string]*excRule, int) {
	touched := make(map[string]*excRule)
	ingested := 0
	for _, item := range rawList {
		ruleID, _ := item["rule_id"].(string)
		if ruleID == "" {
			continue
		}
		target := excSyncTarget(touched, ruleByID, ruleID, source.ID)
		if target == nil {
			continue
		}

		cand := excSyncCandidate(item, ruleID, source.ID, ingested)
		parsed, vErr := excValidateExceptionMap(cand)
		if vErr != nil {
			fmt.Fprintf(os.Stderr,
				"[exceptions sync] %s: dropped invalid exception for rule %s: %v\n",
				source.ID, ruleID, vErr)
			continue
		}
		target.exceptions = append(target.exceptions, *parsed)
		ingested++
	}
	return touched, ingested
}

func excSyncTarget(touched, ruleByID map[string]*excRule, ruleID, sourceID string) *excRule {
	if target := touched[ruleID]; target != nil {
		return target
	}
	orig := ruleByID[ruleID]
	if orig == nil {
		return nil
	}
	start := make([]excRuleException, 0, len(orig.exceptions))
	for _, e := range orig.exceptions {
		if e.SourceID == nil || *e.SourceID != sourceID {
			start = append(start, e)
		}
	}
	target := &excRule{id: orig.id, exceptions: start}
	touched[ruleID] = target
	return target
}

func excSyncCandidate(item map[string]any, ruleID, sourceID string, ingested int) map[string]any {
	cand := map[string]any{}
	for k, v := range item {
		cand[k] = v
	}
	cand["source_id"] = sourceID
	idStr, idIsStr := cand["id"].(string)
	if !idIsStr {
		reasonStr, _ := item["reason"].(string)
		if reasonStr == "" {
			reasonStr = "unknown"
		}
		cand["id"] = fmt.Sprintf("%s/%s-%s-%d", ruleID, sourceID, reasonStr, ingested)
	} else if !strings.HasPrefix(idStr, ruleID+"/") {
		cand["id"] = ruleID + "/" + idStr
	}
	if _, ok := cand["created_at"].(float64); !ok {
		cand["created_at"] = float64(excNowMs())
	}
	if _, ok := cand["created_by"].(string); !ok {
		cand["created_by"] = "source:" + sourceID
	}
	return cand
}

func excSyncPersist(dbW *db.DB, touched map[string]*excRule, source excSource, actor string, ruleByID map[string]*excRule) {
	for _, rule := range touched {
		if err := excSaveExceptions(dbW, rule.id, rule.exceptions); err != nil {
			fmt.Fprintf(os.Stderr, "[exceptions sync] %s: persist failed for rule %s: %v\n", source.ID, rule.id, err)
			continue
		}
		excSyncAuditImported(dbW, rule, source.ID, actor)
		if cached := ruleByID[rule.id]; cached != nil {
			cached.exceptions = rule.exceptions
		}
	}
}

func excSyncAuditImported(dbW *db.DB, rule *excRule, sourceID, actor string) {
	for _, ex := range rule.exceptions {
		if ex.SourceID == nil || *ex.SourceID != sourceID {
			continue
		}
		detail := excMarshalDetail(map[string]any{"source": sourceID, "reason": ex.Reason})
		_ = excAppendAudit(dbW, excAuditEntry{
			ExceptionID: ex.ID,
			RuleID:      rule.id,
			Action:      "imported",
			Actor:       actor,
			Timestamp:   excNowMs(),
			Detail:      &detail,
		})
	}
}

func excSyncMarkOK(dbW *db.DB, source excSource, ingested int, etag string) {
	now := excNowMs()
	count := int64(ingested)
	updatedSource := source
	updatedSource.LastError = nil
	updatedSource.LastFetchedAt = &now
	updatedSource.LastCount = &count
	if etag != "" {
		e := etag
		updatedSource.Etag = &e
	}
	_ = excUpsertSource(dbW, updatedSource)
}

func excExtractList(body []byte) ([]map[string]any, error) {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return nil, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var arr []json.RawMessage
		if err := json.Unmarshal(body, &arr); err != nil {
			return nil, err
		}
		return excRawToMaps(arr), nil
	}
	var wrap struct {
		Exceptions []json.RawMessage `json:"exceptions"`
	}
	if err := json.Unmarshal(body, &wrap); err != nil {
		return nil, err
	}
	return excRawToMaps(wrap.Exceptions), nil
}

func excRawToMaps(raw []json.RawMessage) []map[string]any {
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		var m map[string]any
		if err := json.Unmarshal(r, &m); err != nil || m == nil {
			continue
		}
		out = append(out, m)
	}
	return out
}

func newExcAuditCmd() *cobra.Command {
	var f excFlags
	cmd := &cobra.Command{
		Use:   "audit <rule-id>",
		Short: "Show the exception audit trail for a rule",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			ruleID := ""
			if len(args) > 0 {
				ruleID = args[0]
			}
			return excRunAudit(ruleID, f)
		},
	}
	fl := cmd.Flags()
	fl.IntVar(&f.limit, "limit", 100, "maximum number of audit entries")
	fl.BoolVar(&f.jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func excRunAudit(ruleID string, f excFlags) error {
	if ruleID == "" {
		return excFail("usage: ssg exceptions audit <rule-id>", f.jsonOut)
	}
	limit := f.limit
	if limit <= 0 {
		limit = 100
	}
	d, err := excOpenDB()
	if err != nil {
		return fmt.Errorf("exceptions audit: %w", err)
	}
	defer d.Close()
	entries, err := excGetAuditForRule(d, ruleID, limit)
	if err != nil {
		return fmt.Errorf("exceptions audit: %w", err)
	}
	if f.jsonOut {
		return excEmitJSON(map[string]any{"ok": true, "entries": entries})
	}
	if len(entries) == 0 {
		fmt.Fprintln(os.Stdout, "No audit entries.")
		return nil
	}
	for _, e := range entries {
		when := time.UnixMilli(e.Timestamp).UTC().Format(excISO8601)
		fmt.Fprintf(os.Stdout, "%s  %s  %s  by %s\n", when, padRight(e.Action, 10), e.ExceptionID, e.Actor)
		if e.Detail != nil && *e.Detail != "" {
			fmt.Fprintf(os.Stdout, "    %s\n", *e.Detail)
		}
	}
	return nil
}

func excOpenDB() (*db.DB, error) {
	return db.Open(config.DBPath())
}

func excLoadRules() ([]excRule, error) {
	d, err := excOpenDB()
	if err != nil {
		return nil, err
	}
	defer d.Close()
	rows, err := d.ListRules(context.Background())
	if err != nil {
		return nil, err
	}
	out := make([]excRule, 0, len(rows))
	for _, r := range rows {
		er := excRule{id: r.ID}
		if r.ExceptionsJSON != nil && strings.TrimSpace(*r.ExceptionsJSON) != "" {
			var decoded []excRuleException
			if e := json.Unmarshal([]byte(*r.ExceptionsJSON), &decoded); e == nil {
				er.exceptions = decoded
			}
		}
		out = append(out, er)
	}
	return out, nil
}

func excSaveExceptions(d *db.DB, ruleID string, exceptions []excRuleException) error {
	var jsonCol any
	if len(exceptions) > 0 {
		b, err := json.Marshal(exceptions)
		if err != nil {
			return fmt.Errorf("marshal exceptions: %w", err)
		}
		jsonCol = string(b)
	} else {
		jsonCol = nil
	}
	_, err := d.SQLDB().ExecContext(context.Background(),
		`UPDATE rules SET exceptions_json = ? WHERE id = ?`, jsonCol, ruleID)
	if err != nil {
		return fmt.Errorf("update exceptions_json for %q: %w", ruleID, err)
	}
	return nil
}

func excAppendAudit(d *db.DB, e excAuditEntry) error {
	var detail any
	if e.Detail != nil {
		detail = *e.Detail
	}
	_, err := d.SQLDB().ExecContext(context.Background(),
		`INSERT INTO exception_audit (exception_id, rule_id, action, actor, timestamp, detail)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		e.ExceptionID, e.RuleID, e.Action, e.Actor, e.Timestamp, detail)
	if err != nil {
		return fmt.Errorf("append exception_audit: %w", err)
	}
	return nil
}

func excGetAuditForRule(d *db.DB, ruleID string, limit int) ([]excAuditEntry, error) {
	rows, err := d.SQLDB().QueryContext(context.Background(),
		`SELECT exception_id, rule_id, action, actor, timestamp, detail
		 FROM exception_audit WHERE rule_id = ? ORDER BY timestamp DESC LIMIT ?`,
		ruleID, limit)
	if err != nil {
		return nil, fmt.Errorf("query exception_audit: %w", err)
	}
	defer rows.Close()
	entries := []excAuditEntry{}
	for rows.Next() {
		var e excAuditEntry
		var detail sql.NullString
		if err := rows.Scan(&e.ExceptionID, &e.RuleID, &e.Action, &e.Actor, &e.Timestamp, &detail); err != nil {
			return nil, fmt.Errorf("scan exception_audit: %w", err)
		}
		if detail.Valid {
			ds := detail.String
			e.Detail = &ds
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func excGetSources(d *db.DB) ([]excSource, error) {
	rows, err := d.SQLDB().QueryContext(context.Background(),
		`SELECT id, url, auth, interval_sec, last_fetched_at, etag, last_count, last_error
		 FROM exception_sources ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("query exception_sources: %w", err)
	}
	defer rows.Close()
	sources := []excSource{}
	for rows.Next() {
		var s excSource
		var auth, etag, lastErr sql.NullString
		var lastFetched, lastCount sql.NullInt64
		if err := rows.Scan(&s.ID, &s.URL, &auth, &s.IntervalSec, &lastFetched, &etag, &lastCount, &lastErr); err != nil {
			return nil, fmt.Errorf("scan exception_sources: %w", err)
		}
		if auth.Valid {
			a := auth.String
			s.Auth = &a
		}
		if etag.Valid {
			e := etag.String
			s.Etag = &e
		}
		if lastErr.Valid {
			le := lastErr.String
			s.LastError = &le
		}
		if lastFetched.Valid {
			lf := lastFetched.Int64
			s.LastFetchedAt = &lf
		}
		if lastCount.Valid {
			lc := lastCount.Int64
			s.LastCount = &lc
		}
		sources = append(sources, s)
	}
	return sources, rows.Err()
}

func excUpsertSource(d *db.DB, s excSource) error {
	_, err := d.SQLDB().ExecContext(context.Background(),
		`INSERT OR REPLACE INTO exception_sources
		 (id, url, auth, interval_sec, last_fetched_at, etag, last_count, last_error)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.URL, excNullStr(s.Auth), s.IntervalSec,
		excNullI64(s.LastFetchedAt), excNullStr(s.Etag), excNullI64(s.LastCount), excNullStr(s.LastError))
	if err != nil {
		return fmt.Errorf("upsert exception_sources %q: %w", s.ID, err)
	}
	return nil
}

func excDeleteSource(d *db.DB, id string) error {
	_, err := d.SQLDB().ExecContext(context.Background(),
		`DELETE FROM exception_sources WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete exception_sources %q: %w", id, err)
	}
	return nil
}

func excValidateException(ex *excRuleException) error {
	if err := excCheckBaseFields(ex); err != nil {
		return err
	}
	return excCheckRiskFields(ex)
}

func excCheckBaseFields(ex *excRuleException) error {
	if strings.TrimSpace(ex.ID) == "" {
		return fmt.Errorf("exception.id: must be a non-empty string")
	}
	if !excIsReason(ex.Reason) {
		return fmt.Errorf(`exception.reason: invalid value "%s" — must be one of %s`,
			ex.Reason, strings.Join(excReasons, ", "))
	}
	if len(strings.TrimSpace(ex.Justification)) < 10 {
		return fmt.Errorf("exception.justification: must be at least 10 characters explaining why this waiver exists")
	}
	ex.Justification = strings.TrimSpace(ex.Justification)
	return nil
}

func excCheckRiskFields(ex *excRuleException) error {
	if excReasonsRequiringExpiry()[ex.Reason] && ex.ExpiresAt == nil {
		return fmt.Errorf(`exception.expires_at: required when reason is "%s" — risk-accepting waivers must auto-expire`, ex.Reason)
	}
	if excReasonRequiresApprover(ex.Reason) && (ex.ApprovedBy == nil || *ex.ApprovedBy == "") {
		return fmt.Errorf(`exception.approved_by: required when reason is "%s" — accepted-risk waivers need a named approver`, ex.Reason)
	}
	return nil
}

func excValidateExceptionMap(m map[string]any) (*excRuleException, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("exception: re-marshal: %w", err)
	}
	var ex excRuleException
	if err := json.Unmarshal(b, &ex); err != nil {
		return nil, fmt.Errorf("exception: decode: %w", err)
	}
	if err := excCheckBaseFields(&ex); err != nil {
		return nil, err
	}
	if ex.CreatedAt == 0 {
		return nil, fmt.Errorf("exception.created_at: must be a number")
	}
	if strings.TrimSpace(ex.CreatedBy) == "" {
		return nil, fmt.Errorf("exception.created_by: must be a non-empty string")
	}
	if err := excCheckRiskFields(&ex); err != nil {
		return nil, err
	}
	if ex.Groups == nil {
		ex.Groups = []excConditionGroup{}
	}
	if err := excValidateConditionGroups(ex.Groups); err != nil {
		return nil, fmt.Errorf("exception.groups: %w", err)
	}
	return &ex, nil
}

const excISO8601 = "2006-01-02T15:04:05.000Z07:00"

func excNowMs() int64 { return time.Now().UnixMilli() }

var excDurationRe = lazyRe(`^(\d+)([smhdwMy])$`)

func excParseDuration(raw string, now int64) (int64, error) {
	if m := excDurationRe().FindStringSubmatch(raw); m != nil {
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return 0, fmt.Errorf(`unparseable duration "%s"`, raw)
		}
		return now + n*excDurationUnitMs(m[2]), nil
	}
	if t, ok := excParseDate(raw); ok {
		return t.UnixMilli(), nil
	}
	return 0, fmt.Errorf(`unparseable date "%s" — use ISO-8601 or duration (30d, 6M, 1y)`, raw)
}

func excDurationUnitMs(unit string) int64 {
	switch unit {
	case "s":
		return 1000
	case "m":
		return 60_000
	case "h":
		return 3_600_000
	case "d":
		return 86_400_000
	case "w":
		return 604_800_000
	case "M":
		return 30 * 86_400_000
	case "y":
		return 365 * 86_400_000
	}
	return 0
}

func excParseDate(raw string) (time.Time, bool) {
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999Z07:00",
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func excDetectActor(f excFlags) string {
	if f.actor != "" {
		return f.actor
	}
	for _, env := range []string{"SSG_ACTOR", "USER", "LOGNAME"} {
		if v := os.Getenv(env); v != "" {
			return v
		}
	}
	return "unknown"
}

func excFindRule(rules []excRule, id string) *excRule {
	for i := range rules {
		if rules[i].id == id {
			return &rules[i]
		}
	}
	return nil
}

func excShortID(ruleID, fullID string) string {
	prefix := ruleID + "/"
	if strings.HasPrefix(fullID, prefix) {
		return fullID[len(prefix):]
	}
	return fullID
}

func excTwoArgs(args []string) (string, string) {
	a, b := "", ""
	if len(args) > 0 {
		a = args[0]
	}
	if len(args) > 1 {
		b = args[1]
	}
	return a, b
}

func excEmitJSON(payload map[string]any) error {
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	fmt.Println(string(b))
	return nil
}

func excFail(msg string, jsonMode bool) error {
	if jsonMode {
		b, _ := json.MarshalIndent(map[string]any{"ok": false, "error": msg}, "", "  ")
		fmt.Println(string(b))
		return excSilentErr{}
	}
	return fmt.Errorf("%s", msg)
}

type excSilentErr struct{}

func (excSilentErr) Error() string { return "" }

func excMarshalDetail(v map[string]any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func excNullableInt(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func excNullStr(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}

func excNullI64(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}
