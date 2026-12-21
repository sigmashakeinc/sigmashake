package server

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

var (
	custRuleOpen = lazyRe(`^rule\s+([a-zA-Z0-9_-]+)\s*\{$`)

	custDecisionLine = lazyRe(
		`^(\s*)(DENY|ALLOW|LOG|SHADOW|ASK|FORCE)\s+(execution|read|write|edit|search|agent|network|any)$`)

	custPromptLine = lazyRe(`^\s*PROMPT\s`)

	custMessageLine = lazyRe(`^\s*MESSAGE\s+"(.+)"$`)

	custEnabledLine = lazyRe(`^enabled\s+(true|false)$`)

	custCondLine = lazyRe(`^(IF|OR|AND)\s`)

	custExclusionLine = lazyRe(`^AND\s+NOT\s+\S+\s+\S+\s+"(.*)"$`)

	custScalarMessageRe = lazyRe(`(?i)^MESSAGE\s`)

	custScalarPriorityRe = lazyRe(`^priority\s`)
	custScalarSeverityRe = lazyRe(`^severity\s`)

	custIDSanitize = lazyRe(`[^a-zA-Z0-9_-]`)
)

func custValidField(v string) bool {
	switch v {
	case "command", "path", "content", "tool":
		return true
	}
	return strings.HasPrefix(v, "input.") && len(v) > 6
}

func custValidOperator(v string) bool {
	switch v {
	case "CONTAINS", "GLOB", "REGEX", "STARTS_WITH", "ENDS_WITH", "EQUALS",
		"WORD", "LINE_CONTAINS", "LINE_REGEX":
		return true
	}
	return false
}

func custValidSeverity(v string) bool {
	switch v {
	case "error", "warning", "info":
		return true
	}
	return false
}

func custValidDecision(v string) bool {
	switch v {
	case "allow", "block", "log", "shadow", "ask", "force":
		return true
	}
	return false
}

func custEscapeValue(v string) string {
	return strings.ReplaceAll(v, `"`, `\"`)
}

func custSplitLines(content string) ([]string, string) {
	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	return lines, eol
}

func custFindRuleFile(rulesDir, ruleID string) string {
	entries, err := os.ReadDir(rulesDir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
			continue
		}
		fullPath := filepath.Join(rulesDir, e.Name())
		content, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		if custContentHasRule(string(content), ruleID) {
			return fullPath
		}
	}
	return ""
}

func custContentHasRule(content, ruleID string) bool {
	for _, line := range strings.Split(content, "\n") {
		if custIsRuleOpen(strings.TrimSpace(line), ruleID) {
			return true
		}
	}
	return false
}

func custRemoveRuleFromFile(filePath, ruleName string) (bool, error) {
	unlock, err := allowrule.LockFiles()
	if err != nil {
		return false, err
	}
	defer unlock()
	content, err := os.ReadFile(filePath)
	if err != nil {
		return false, err
	}
	lines, eol := custSplitLines(string(content))
	result := custEditBlocks(lines, ruleName, func([]string) []string { return nil })
	newContent := strings.Join(result, eol)
	tripleEol := regexp.MustCompile(`(?:` + regexp.QuoteMeta(eol) + `){3,}`)
	newContent = tripleEol.ReplaceAllString(newContent, eol+eol)
	newContent = strings.TrimSpace(newContent)
	if newContent == "" {
		return false, nil
	}
	newContent += eol
	if err := allowrule.CheckNoRuleLost(filePath, map[string]bool{ruleName: true}, string(content), newContent); err != nil {
		return false, err
	}
	if err := os.WriteFile(filePath, []byte(newContent), 0o644); err != nil {
		return false, err
	}
	return true, nil
}

func custEditBlocks(lines []string, ruleName string, edit func(block []string) []string) []string {
	result := make([]string, 0, len(lines)+1)
	for i := 0; i < len(lines); i++ {
		if !custIsRuleOpen(strings.TrimSpace(lines[i]), ruleName) {
			result = append(result, lines[i])
			continue
		}
		end, closed := rules.RuleBlockEnd(lines, i)
		block := lines[i : end+1]
		if closed {
			block = edit(block)
		}
		result = append(result, block...)
		i = end
	}
	return result
}

func custSetEnabledInFile(filePath, ruleName string, enabled bool) error {
	unlock, err := allowrule.LockFiles()
	if err != nil {
		return err
	}
	defer unlock()
	content, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	lines, eol := custSplitLines(string(content))
	val := "false"
	if enabled {
		val = "true"
	}
	updated := strings.Join(custRewriteEnabledLines(lines, ruleName, val), eol)
	want := func(pr rules.ParsedRule) bool { return pr.Enabled == enabled }
	if err := allowrule.CheckRuleEdit(filePath, ruleName, string(content), updated, want, "enabled "+val); err != nil {
		return err
	}
	return os.WriteFile(filePath, []byte(updated), 0o644)
}

func custRewriteEnabledLines(lines []string, ruleName, val string) []string {
	return custEditBlocks(lines, ruleName, func(block []string) []string {
		out := make([]string, 0, len(block)+1)
		out = append(out, block[0])
		foundEnabled := false
		for _, line := range block[1 : len(block)-1] {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "enabled ") && custEnabledLine().MatchString(trimmed) {
				foundEnabled = true
				line = regexp.MustCompile(`enabled\s+(true|false)`).ReplaceAllString(line, "enabled "+val)
			}
			out = append(out, line)
		}
		if !foundEnabled {
			out = append(out, "  enabled "+val)
		}
		return append(out, block[len(block)-1])
	})
}

func custSetDecisionInFile(filePath, ruleName, newDecision string) error {
	dslKw, ok := rulesDecisionToDSL[newDecision]
	if !ok {
		return &custError{"Unknown decision: " + newDecision}
	}
	unlock, err := allowrule.LockFilesTimeout(allowrule.LockWait)
	if err != nil {
		return err
	}
	defer unlock()
	content, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	lines, eol := custSplitLines(string(content))
	scan := &custDecisionScan{ruleName: ruleName, dslKw: dslKw}
	result := scan.rewrite(lines)
	if !scan.foundDecision {
		return &custError{`Rule "` + ruleName + `" not found or has no decision line in ` + filePath}
	}
	updated := strings.Join(result, eol)
	want := func(pr rules.ParsedRule) bool {
		return len(pr.Branches) > 0 || pr.Decision == rulesDSLToDecision(dslKw)
	}
	if err := allowrule.CheckRuleEdit(filePath, ruleName, string(content), updated, want, "decision "+newDecision); err != nil {
		return err
	}
	return os.WriteFile(filePath, []byte(updated), 0o644)
}

type custDecisionScan struct {
	ruleName, dslKw string
	foundDecision   bool
	hasPrompt       bool
	messageText     string
	buf             []string
}

func (s *custDecisionScan) rewrite(lines []string) []string {
	return custEditBlocks(lines, s.ruleName, func(block []string) []string {
		s.foundDecision = false
		s.hasPrompt = false
		s.messageText = ""
		s.buf = []string{block[0]}
		for _, line := range block[1 : len(block)-1] {
			s.inner(line, strings.TrimSpace(line))
		}
		return s.finish(block[len(block)-1])
	})
}

func (s *custDecisionScan) finish(line string) []string {
	if s.dslKw == "ASK" && !s.hasPrompt {
		promptText := custEscapeValue(`Rule "` + s.ruleName + `" requires approval. Allow this action?`)
		if s.messageText != "" {
			promptText = strings.TrimSuffix(s.messageText, ".") + ". Allow this action?"
		}
		s.buf = append(s.buf, `  PROMPT "`+promptText+`"`)
	}
	s.buf = append(s.buf, line)
	out := s.buf
	s.buf = nil
	return out
}

func (s *custDecisionScan) inner(line, trimmed string) {
	if custPromptLine().MatchString(trimmed) {
		s.hasPrompt = true
	}
	if mm := custMessageLine().FindStringSubmatch(trimmed); mm != nil {
		s.messageText = mm[1]
	}
	if !s.foundDecision {
		if m := custDecisionLine().FindStringSubmatch(line); m != nil {
			s.foundDecision = true
			s.buf = append(s.buf, m[1]+s.dslKw+" "+m[3])
			return
		}
	}
	s.buf = append(s.buf, line)
}

func custSetScalarFieldInFile(filePath, ruleName, field, value string) error {
	lineRe := custScalarFieldRe(field)
	if lineRe == nil {
		return &custError{"unknown scalar field: " + field}
	}
	unlock, err := allowrule.LockFiles()
	if err != nil {
		return err
	}
	defer unlock()
	content, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	lines, eol := custSplitLines(string(content))
	scan := &custScalarScan{field: field, value: value, lineRe: lineRe}
	newContent := strings.Join(scan.rewrite(lines, ruleName), eol)
	return custCheckAndWrite(filePath, string(content), newContent, ruleName, field)
}

func custCheckAndWrite(filePath, old, updated, ruleName, what string) error {
	if perr := rulechain.Check(updated, filePath); perr != nil {
		return &custError{"post-edit parse failed: " + perr.Error()}
	}
	loads := func(rules.ParsedRule) bool { return true }
	if err := allowrule.CheckRuleEdit(filePath, ruleName, old, updated, loads, what); err != nil {
		return err
	}
	return os.WriteFile(filePath, []byte(updated), 0o644)
}

func custScalarFieldRe(field string) *regexp.Regexp {
	switch field {
	case "message":
		return custScalarMessageRe()
	case "priority":
		return custScalarPriorityRe()
	case "severity":
		return custScalarSeverityRe()
	}
	return nil
}

type custScalarScan struct {
	field, value string
	lineRe       *regexp.Regexp
	found        bool
	indent       string
}

func (s *custScalarScan) render(indent string) string {
	if s.field == "message" {
		return indent + `MESSAGE "` + custEscapeValue(s.value) + `"`
	}
	return indent + s.field + " " + s.value
}

func (s *custScalarScan) rewrite(lines []string, ruleName string) []string {
	return custEditBlocks(lines, ruleName, func(block []string) []string {
		s.found = false
		s.indent = "  "
		out := make([]string, 0, len(block)+1)
		out = append(out, block[0])
		inEx := false
		for _, line := range block[1 : len(block)-1] {
			out = append(out, s.inner(line, strings.TrimSpace(line), inEx))
			inEx = custInException(strings.TrimSpace(line), inEx)
		}
		if !s.found {
			out = append(out, s.render(s.indent))
		}
		return append(out, block[len(block)-1])
	})
}

func (s *custScalarScan) inner(line, trimmed string, inEx bool) string {
	if inEx || custInException(trimmed, false) {
		return line
	}
	if !s.found && s.lineRe.MatchString(trimmed) {
		s.found = true
		s.indent = custIndentOr(line, s.indent)
		return s.render(s.indent)
	}
	if custCondLine().MatchString(trimmed) ||
		custScalarPriorityRe().MatchString(trimmed) ||
		custScalarSeverityRe().MatchString(trimmed) ||
		strings.HasPrefix(trimmed, "enabled ") {
		s.indent = custIndentOr(line, s.indent)
	}
	return line
}

func custInException(trimmed string, in bool) bool {
	if in {
		return trimmed != "}"
	}
	return strings.HasPrefix(trimmed, "EXCEPTION") && strings.HasSuffix(trimmed, "{")
}

func custAddExclusionsToRule(filePath, ruleName string, values []string, field, operator string) (added, skipped []string, retErr error) {
	unlock, lerr0 := allowrule.LockFiles()
	if lerr0 != nil {
		return nil, nil, lerr0
	}
	defer unlock()
	content, err := os.ReadFile(filePath)
	if err != nil {
		return nil, nil, err
	}

	rule, lerr := custLoadExclusionTarget(string(content), filePath, ruleName)
	if lerr != nil {
		return nil, nil, lerr
	}
	primaryField, primaryValue := custPrimaryCondition(rule)
	field, operator = custExclusionDefaults(field, operator, primaryField)

	clean, gerr := custCleanExclusionValues(values, operator, primaryValue)
	if gerr != nil {
		return nil, nil, gerr
	}

	lines, eol := custSplitLines(string(content))
	result, added, skipped := custSpliceExclusionLines(lines, ruleName, clean, field, operator)

	newContent := strings.Join(result, eol)
	if err := custCheckAndWrite(filePath, string(content), newContent, ruleName, "the exception"); err != nil {
		return nil, nil, err
	}
	return added, skipped, nil
}

func custLoadExclusionTarget(content, filePath, ruleName string) (*rules.ParsedRule, error) {
	parsed, err := rules.ParseRulesText(content, filePath)
	if err != nil {
		return nil, &custError{"parse failed: " + err.Error()}
	}
	rule := custFindParsedRule(parsed, ruleName)
	if rule == nil {
		return nil, &custError{`Rule "` + ruleName + `" not found in ` + filePath}
	}
	if len(rule.Groups) == 0 {
		return nil, &custError{`Rule "` + ruleName + `" has no conditions, so there is nothing to add an exception to.`}
	}
	return rule, nil
}

func custPrimaryCondition(rule *rules.ParsedRule) (string, string) {
	var primaryField, primaryValue string
	for _, g := range rule.Groups {
		for _, c := range g.Conditions {
			if !c.Negate {
				primaryField = c.Field
				primaryValue = c.Value
				break
			}
		}
		if primaryField != "" {
			break
		}
	}
	return primaryField, primaryValue
}

func custExclusionDefaults(field, operator, primaryField string) (string, string) {
	if field == "" {
		field = "command"
		if primaryField != "" {
			field = primaryField
		}
	}
	if operator == "" {
		operator = "CONTAINS"
	}
	return field, operator
}

func custCleanExclusionValues(values []string, operator, primaryValue string) ([]string, error) {
	var clean []string
	for _, raw := range values {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if (operator == "CONTAINS" || operator == "LINE_CONTAINS") && primaryValue != "" && strings.Contains(primaryValue, v) {
			return nil, &custError{
				`Exception "` + v + `" is broader than the rule's pattern "` + primaryValue + `" — ` +
					`it would disable the rule entirely. Use a more specific string.`,
			}
		}
		clean = append(clean, v)
	}
	return clean, nil
}

func custSpliceExclusionLines(lines []string, ruleName string, clean []string, field, operator string) (result, added, skipped []string) {
	added = []string{}
	skipped = []string{}
	result = custEditBlocks(lines, ruleName, func(block []string) []string {
		out := make([]string, 0, len(block)+len(clean))
		out = append(out, block[0])
		indent, lastCondIdx, inEx := "  ", -1, false
		for _, line := range block[1 : len(block)-1] {
			trimmed := strings.TrimSpace(line)
			out = append(out, line)
			if !inEx && !custInException(trimmed, false) && custCondLine().MatchString(trimmed) {
				indent = custIndentOr(line, indent)
				lastCondIdx = len(out) - 1
			}
			inEx = custInException(trimmed, inEx)
		}
		var addedNow, skippedNow []string
		out, addedNow, skippedNow = custInsertExclusions(out, clean, indent, field, operator, lastCondIdx)
		added = append(added, addedNow...)
		skipped = append(skipped, skippedNow...)
		return append(out, block[len(block)-1])
	})
	return result, added, skipped
}

func custInsertExclusions(result, clean []string, indent, field, operator string, lastCondIdx int) (newResult, added, skipped []string) {
	var newLines []string
	for _, v := range clean {
		term := indent + `AND NOT ` + field + ` ` + operator + ` "` + custEscapeValue(v) + `"`
		if custHasTrimmedLine(result, term) {
			skipped = append(skipped, v)
			continue
		}
		newLines = append(newLines, term)
		added = append(added, v)
	}
	if len(newLines) > 0 {
		insertAt := lastCondIdx + 1
		if insertAt <= 0 || insertAt > len(result) {
			insertAt = len(result)
		}
		result = append(result[:insertAt], append(newLines, result[insertAt:]...)...)
	}
	return result, added, skipped
}

func custHasTrimmedLine(lines []string, term string) bool {
	want := strings.TrimSpace(term)
	for _, existing := range lines {
		if strings.TrimSpace(existing) == want {
			return true
		}
	}
	return false
}

func custIsRuleOpen(trimmed, ruleName string) bool {
	m := custRuleOpen().FindStringSubmatch(trimmed)
	return m != nil && m[1] == ruleName
}

func custIndentOr(line, cur string) string {
	lead := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	if lead != "" {
		return lead
	}
	return cur
}

func custRemoveExclusionFromRule(filePath, ruleName, value string) (bool, error) {
	unlock, err := allowrule.LockFiles()
	if err != nil {
		return false, err
	}
	defer unlock()
	content, err := os.ReadFile(filePath)
	if err != nil {
		return false, err
	}
	escaped := custEscapeValue(strings.TrimSpace(value))
	lines, eol := custSplitLines(string(content))
	result, removed := custDropExclusionLines(lines, ruleName, escaped)
	if !removed {
		return false, nil
	}
	newContent := strings.Join(result, eol)
	if err := custCheckAndWrite(filePath, string(content), newContent, ruleName, "the removal"); err != nil {
		return false, err
	}
	return true, nil
}

func custDropExclusionLines(lines []string, ruleName, escaped string) ([]string, bool) {
	removed := false
	result := custEditBlocks(lines, ruleName, func(block []string) []string {
		out := make([]string, 0, len(block))
		inEx := false
		for _, line := range block {
			trimmed := strings.TrimSpace(line)
			if m := custExclusionLine().FindStringSubmatch(trimmed); !inEx && m != nil && m[1] == escaped {
				removed = true
				continue
			}
			inEx = custInException(trimmed, inEx)
			out = append(out, line)
		}
		return out
	})
	return result, removed
}

func custListExclusions(filePath, ruleID string) []string {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return nil
	}
	parsed, err := rules.ParseRulesText(string(content), filePath)
	if err != nil {
		return nil
	}
	var rule *rules.ParsedRule
	for i := range parsed {
		if parsed[i].ID == ruleID {
			rule = &parsed[i]
			break
		}
	}
	if rule == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, g := range rule.Groups {
		for _, c := range g.Conditions {
			if !c.Negate {
				continue
			}
			key := c.Field + " " + c.Operator + " " + c.Value
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, c.Value)
		}
	}
	return out
}

func (r *Router) custSyncRuleToDb(req *http.Request, filePath, ruleID string) error {
	if r.db == nil {
		return nil
	}
	content, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	parsed, err := rules.ParseRulesText(string(content), filePath)
	if err != nil {
		return err
	}
	rule := custFindParsedRule(parsed, ruleID)
	if rule == nil {
		return errString("the rule loader skipped " + ruleID + " in " + filePath)
	}
	return r.db.UpsertRule(req.Context(), custRuleRow(*rule, filePath))
}

func custDecisionRefused(w http.ResponseWriter, req *http.Request, raw map[string]any, file, ruleID string) bool {
	rawDec, isStr := raw["decision"].(string)
	if !isStr {
		return false
	}
	dec := rulesNormaliseDecision(rawDec)
	if !custValidDecision(dec) {
		return false
	}
	if rulesAllowNeedsHuman(w, req, dec) {
		return true
	}
	if why := rulesDecisionRefusal(file, ruleID, dec); why != "" {
		writeError(w, http.StatusBadRequest, why)
		return true
	}
	return false
}

func custSyncWarning(ruleID string, err error) string {
	return "The rule file changed for " + ruleID + ", but the daemon database did not (" +
		err.Error() + "). The change is not active until the rules are synced."
}

func custFindParsedRule(parsed []rules.ParsedRule, ruleID string) *rules.ParsedRule {
	for i := range parsed {
		if parsed[i].ID == ruleID {
			return &parsed[i]
		}
	}
	return nil
}

func custRuleRow(pr rules.ParsedRule, filePath string) db.Rule {
	groupsJSON, _ := pr.GroupsJSON()
	if groupsJSON == "" {
		groupsJSON = "[]"
	}
	enabled := 0
	if pr.Enabled {
		enabled = 1
	}
	row := db.Rule{
		ID:         pr.ID,
		Priority:   pr.Priority,
		Severity:   pr.Severity,
		Decision:   pr.Decision,
		Target:     pr.Target,
		Groups:     groupsJSON,
		Message:    pr.Message,
		Enabled:    enabled,
		SourceFile: strPtr(filePath),
	}
	if pr.Prompt != "" {
		row.Prompt = strPtr(pr.Prompt)
	}
	if pr.Substitute != "" {
		row.Substitute = strPtr(pr.Substitute)
	}
	if pr.Category != "" {
		row.Category = strPtr(pr.Category)
	}
	return row
}

type custError struct{ msg string }

func (e *custError) Error() string { return e.msg }

func (r *Router) custRuleFile(w http.ResponseWriter, req *http.Request, ruleID string) (string, bool) {
	if r.rulesOwnedDenied(w, req, ruleID) {
		return "", false
	}
	file := custFindRuleFile(r.rulesDir(), ruleID)
	if file == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "rule_not_found", "ruleId": ruleID})
		return "", false
	}
	return file, true
}

func (r *Router) handlePostCustomizeRule(w http.ResponseWriter, req *http.Request) {
	var raw map[string]any
	if err := readJSONBody(req, &raw); err != nil {
		writeError(w, http.StatusBadRequest, "bad_json")
		return
	}
	if raw == nil {
		writeError(w, http.StatusBadRequest, "bad_body")
		return
	}

	ruleID, idErr := custParseRuleID(raw)
	if idErr != "" {
		writeError(w, http.StatusBadRequest, idErr)
		return
	}

	file, found := r.custRuleFile(w, req, ruleID)
	if !found {
		return
	}
	relFile := rulesRel(r.rulesDir(), file)

	if raw["delete"] == true {
		r.custDeleteRule(w, req, file, ruleID, relFile)
		return
	}

	if custDecisionRefused(w, req, raw, file, ruleID) {
		return
	}

	changes, applyErr := custApplyEdits(raw, file, ruleID)
	if applyErr != nil {
		custWriteApplyError(w, applyErr)
		return
	}

	if len(changes) == 0 {
		writeError(w, http.StatusBadRequest, "no_changes")
		return
	}

	syncErr := r.custSyncRuleToDb(req, file, ruleID)
	r.hub.Broadcast("rules-changed", nil)
	writeJSON(w, http.StatusOK, custEditReply(file, ruleID, relFile, changes, syncErr))
}

func custEditReply(file, ruleID, relFile string, changes []string, syncErr error) map[string]any {
	exceptions := custListExclusions(file, ruleID)
	if exceptions == nil {
		exceptions = []string{}
	}
	out := map[string]any{
		"ok":         true,
		"ruleId":     ruleID,
		"file":       relFile,
		"changes":    changes,
		"exceptions": exceptions,
		"synced":     syncErr == nil,
	}
	if syncErr != nil {
		out["warning"] = custSyncWarning(ruleID, syncErr)
	}
	return out
}

func custParseRuleID(raw map[string]any) (string, string) {
	ruleIDRaw, _ := raw["ruleId"].(string)
	ruleID := custIDSanitize().ReplaceAllString(ruleIDRaw, "")
	if ruleID != "" {
		return ruleID, ""
	}
	if ruleIDRaw == "" {
		return "", "missing_ruleId"
	}
	return "", "bad_ruleId"
}

func (r *Router) custDeleteRule(w http.ResponseWriter, req *http.Request, file, ruleID, relFile string) {
	stillHasContent, err := custRemoveRuleFromFile(file, ruleID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":  "apply_failed",
			"detail": err.Error(),
		})
		return
	}
	if !stillHasContent {
		_ = os.Remove(file)
	}
	if sqlDB, ok := r.sqlDB(); ok {
		_, _ = sqlDB.ExecContext(req.Context(), `DELETE FROM rules WHERE id = ?`, ruleID)
	}
	r.hub.Broadcast("rules-changed", nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"ruleId":  ruleID,
		"file":    relFile,
		"changes": []string{"deleted"},
		"deleted": true,
	})
}

func custWriteApplyError(w http.ResponseWriter, applyErr error) {
	if errors.Is(applyErr, allowrule.ErrLockTimeout) {
		writeError(w, http.StatusServiceUnavailable, rulesBusyMessage)
		return
	}
	msg := applyErr.Error()
	switch msg {
	case "bad_enabled", "bad_decision", "bad_severity", "bad_priority", "bad_message", "bad_removeException", "bad_addExceptions":
		writeError(w, http.StatusBadRequest, msg)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":  "apply_failed",
			"detail": msg,
		})
	}
}

type custEditStep func(raw map[string]any, file, ruleID string, changes *[]string) error

func custApplyEdits(raw map[string]any, file, ruleID string) ([]string, error) {
	var changes []string
	steps := []custEditStep{
		custEditEnabled, custEditDecision, custEditSeverity,
		custEditPriority, custEditMessage, custEditRemoveException, custEditAddExceptions,
	}
	for _, step := range steps {
		if err := step(raw, file, ruleID, &changes); err != nil {
			return changes, err
		}
	}
	return changes, nil
}

func custEditEnabled(raw map[string]any, file, ruleID string, changes *[]string) error {
	if raw["enabled"] == nil {
		return nil
	}
	enabled, isBool := raw["enabled"].(bool)
	if !isBool {
		return &custError{"bad_enabled"}
	}
	if err := custSetEnabledInFile(file, ruleID, enabled); err != nil {
		return err
	}
	if enabled {
		*changes = append(*changes, "enabled=true")
	} else {
		*changes = append(*changes, "enabled=false")
	}
	return nil
}

func custEditDecision(raw map[string]any, file, ruleID string, changes *[]string) error {
	if raw["decision"] == nil {
		return nil
	}
	dec, isStr := raw["decision"].(string)
	if !isStr || !custValidDecision(dec) {
		return &custError{"bad_decision"}
	}
	if err := custSetDecisionInFile(file, ruleID, dec); err != nil {
		return err
	}
	*changes = append(*changes, "decision="+dec)
	return nil
}

func custEditSeverity(raw map[string]any, file, ruleID string, changes *[]string) error {
	if raw["severity"] == nil {
		return nil
	}
	sev, isStr := raw["severity"].(string)
	if !isStr || !custValidSeverity(sev) {
		return &custError{"bad_severity"}
	}
	if err := custSetScalarFieldInFile(file, ruleID, "severity", sev); err != nil {
		return err
	}
	*changes = append(*changes, "severity="+sev)
	return nil
}

func custEditPriority(raw map[string]any, file, ruleID string, changes *[]string) error {
	if raw["priority"] == nil {
		return nil
	}
	pf, isNum := raw["priority"].(float64)
	p := int(pf)
	if !isNum || float64(p) != pf || p < 0 || p > 100 {
		return &custError{"bad_priority"}
	}
	if err := custSetScalarFieldInFile(file, ruleID, "priority", custItoa(p)); err != nil {
		return err
	}
	*changes = append(*changes, "priority="+custItoa(p))
	return nil
}

func custEditMessage(raw map[string]any, file, ruleID string, changes *[]string) error {
	if raw["message"] == nil {
		return nil
	}
	msg, isStr := raw["message"].(string)
	if !isStr {
		return &custError{"bad_message"}
	}
	if err := custSetScalarFieldInFile(file, ruleID, "message", msg); err != nil {
		return err
	}
	*changes = append(*changes, "message")
	return nil
}

func custEditRemoveException(raw map[string]any, file, ruleID string, changes *[]string) error {
	if raw["removeException"] == nil {
		return nil
	}
	v, isStr := raw["removeException"].(string)
	if !isStr {
		return &custError{"bad_removeException"}
	}
	if _, err := custRemoveExclusionFromRule(file, ruleID, v); err != nil {
		return err
	}
	*changes = append(*changes, "exception-removed")
	return nil
}

func custEditAddExceptions(raw map[string]any, file, ruleID string, changes *[]string) error {
	if raw["addExceptions"] == nil {
		return nil
	}
	arr, isArr := raw["addExceptions"].([]any)
	if !isArr {
		return &custError{"bad_addExceptions"}
	}
	var vals []string
	for _, v := range arr {
		if s, ok := v.(string); ok {
			vals = append(vals, s)
		}
	}
	exField, _ := raw["exceptionField"].(string)
	exOp, _ := raw["exceptionOperator"].(string)
	if exField != "" && !custValidField(exField) {
		exField = ""
	}
	if exOp != "" && !custValidOperator(exOp) {
		exOp = ""
	}
	added, _, err := custAddExclusionsToRule(file, ruleID, vals, exField, exOp)
	if err != nil {
		return err
	}
	*changes = append(*changes, custSprintf("exceptions+%d", len(added)))
	return nil
}

func custItoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	buf := make([]byte, 0, 10)
	for n > 0 {
		buf = append([]byte{byte('0' + n%10)}, buf...)
		n /= 10
	}
	if neg {
		buf = append([]byte{'-'}, buf...)
	}
	return string(buf)
}

func custSprintf(format string, args ...any) string {
	s := format
	for _, a := range args {
		switch v := a.(type) {
		case int:
			s = strings.Replace(s, "%d", custItoa(v), 1)
		case string:
			s = strings.Replace(s, "%s", v, 1)
		}
	}
	return s
}
