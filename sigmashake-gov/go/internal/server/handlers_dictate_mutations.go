package server

import (
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type mutMatch struct { //goperf:ignore GP001 wire key order
	Kind            string   `json:"kind"`
	Matched         bool     `json:"matched"`
	Op              *string  `json:"op,omitempty"`
	RuleID          *string  `json:"ruleId,omitempty"`
	Summary         *string  `json:"summary,omitempty"`
	RequiresConfirm bool     `json:"requiresConfirm"`
	Alternatives    []string `json:"alternatives"`
	Confidence      float64  `json:"confidence"`
	Reason          *string  `json:"reason,omitempty"`
}

var mutNoMatch = mutMatch{
	Kind:         "mutation",
	Matched:      false,
	Alternatives: []string{},
}

var mutTargetStopwords = map[string]bool{
	"the": true, "a": true, "an": true, "my": true, "our": true,
	"this": true, "that": true, "rule": true, "rules": true,
	"guardrail": true, "guardrails": true, "policy": true, "policies": true,
	"called": true, "named": true, "for": true, "to": true, "in": true,
	"on": true, "off": true, "please": true, "it": true, "one": true,
	"about": true, "governing": true, "which": true, "whose": true,
	"when": true, "contains": true, "containing": true,
}

var (
	mutReNormPunct  = lazyRe(`[,;:!?]+`)
	mutReNormWS     = lazyRe(`\s+`)
	mutReTokenStrip = lazyRe(`[^a-z0-9\s/_.-]`)
)

func mutNormalize(s string) string {
	s = mutReNormPunct().ReplaceAllString(s, " ")
	s = mutReNormWS().ReplaceAllString(s, " ")
	return strings.TrimSpace(strings.ToLower(s))
}

func mutTokenize(s string) []string {
	s = mutNormalize(s)
	s = mutReTokenStrip().ReplaceAllString(s, " ")
	parts := mutReNormWS().Split(s, -1)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func mutSingular(w string) string {
	if len(w) > 3 && strings.HasSuffix(w, "s") {
		return w[:len(w)-1]
	}
	return w
}

func mutTokenHit(pt, idt string) bool {
	return pt == idt ||
		(len(pt) >= 3 && strings.Contains(idt, pt)) ||
		(len(idt) >= 3 && strings.Contains(pt, idt))
}

func mutScoreTarget(targetPhrase, ruleID string) float64 {
	idTokens := mutIDTokens(ruleID)
	if len(idTokens) == 0 {
		return 0
	}
	phraseTokens := mutPhraseTokens(targetPhrase)
	if len(phraseTokens) == 0 {
		return 0
	}

	phraseHits := mutCountTokenHits(phraseTokens, idTokens)
	if phraseHits == 0 {
		return 0
	}
	idHits := mutCountTokenHits(idTokens, phraseTokens)
	score := float64(phraseHits)/float64(len(phraseTokens)) +
		0.25*float64(idHits)/float64(len(idTokens))
	if strings.Contains(mutNormalize(targetPhrase), strings.Join(idTokens, " ")) {
		score += 0.5
	}
	return score
}

func mutIDTokens(ruleID string) []string {
	idTokens := make([]string, 0)
	for _, t := range regexp.MustCompile(`[-_]`).Split(strings.ToLower(ruleID), -1) {
		if t != "" {
			idTokens = append(idTokens, mutSingular(t))
		}
	}
	return idTokens
}

func mutPhraseTokens(targetPhrase string) []string {
	phraseTokens := make([]string, 0)
	for _, t := range mutTokenize(targetPhrase) {
		if !mutTargetStopwords[t] {
			phraseTokens = append(phraseTokens, mutSingular(t))
		}
	}
	return phraseTokens
}

func mutCountTokenHits(from, other []string) int {
	hits := 0
	for _, a := range from {
		for _, b := range other {
			if mutTokenHit(a, b) {
				hits++
				break
			}
		}
	}
	return hits
}

type mutResolution struct {
	ruleID       string
	alternatives []string
	confidence   float64
	reason       string
}

type mutScored struct {
	id    string
	score float64
}

func mutResolveTarget(targetPhrase string, ruleIDs []string) mutResolution {
	scored := mutScoredTargets(targetPhrase, ruleIDs)

	if len(scored) == 0 {
		return mutResolution{alternatives: []string{}, confidence: 0, reason: "no_match"}
	}
	top := scored[0]
	confidence := math.Min(1, top.score/1.25)

	if top.score < 0.6 {
		return mutResolution{alternatives: mutTopAlternatives(scored), confidence: confidence, reason: "low_confidence"}
	}
	if len(scored) > 1 && top.score-scored[1].score < 0.2 {
		return mutResolution{alternatives: mutCloseAlternatives(scored, top), confidence: confidence, reason: "ambiguous"}
	}
	return mutResolution{ruleID: top.id, alternatives: []string{}, confidence: confidence}
}

func mutScoredTargets(targetPhrase string, ruleIDs []string) []mutScored {
	scored := make([]mutScored, 0, len(ruleIDs))
	for _, id := range ruleIDs {
		s := mutScoreTarget(targetPhrase, id)
		if s > 0 {
			scored = append(scored, mutScored{id, s})
		}
	}
	for i := 1; i < len(scored); i++ {
		for j := i; j > 0 && scored[j].score > scored[j-1].score; j-- {
			scored[j], scored[j-1] = scored[j-1], scored[j]
		}
	}
	return scored
}

func mutTopAlternatives(scored []mutScored) []string {
	alts := make([]string, 0, 3)
	for i := 0; i < len(scored) && i < 3; i++ {
		alts = append(alts, scored[i].id)
	}
	return alts
}

func mutCloseAlternatives(scored []mutScored, top mutScored) []string {
	alts := make([]string, 0, 3)
	for _, s := range scored {
		if top.score-s.score < 0.2 {
			alts = append(alts, s.id)
		}
		if len(alts) >= 3 {
			break
		}
	}
	return alts
}

type mutDecisionPair struct {
	re  *regexp.Regexp
	val string
}

var mutDecisionWords = lazyValue("mutDecisionWords", func() []mutDecisionPair {
	return []mutDecisionPair{
		{regexp.MustCompile(`\b(allow|permit|let it)\b`), "allow"},
		{regexp.MustCompile(`\b(ask|confirm|prompt|approval|approve)\b`), "ask"},
		{regexp.MustCompile(`\b(block|deny|forbid|stop|prevent)\b`), "block"},
		{regexp.MustCompile(`\b(log|audit|record|track)\b`), "log"},
		{regexp.MustCompile(`\b(force|substitute|rewrite)\b`), "force"},
	}
})

var mutSeverityWords = lazyValue("mutSeverityWords", func() []mutDecisionPair {
	return []mutDecisionPair{
		{regexp.MustCompile(`\b(critical|error|strict|severe)\b`), "error"},
		{regexp.MustCompile(`\b(warn|warning|caution)\b`), "warning"},
		{regexp.MustCompile(`\b(info|informational|notice|low)\b`), "info"},
	}
})

var (
	mutReVerbWords = lazyRe(
		`\b(delete|remove|drop|nuke|get rid of|disable|deactivate|turn off|switch off|pause|mute|enable|activate|turn on|switch on|re-?enable|unmute|change|set|make|switch|add|allow|except|whitelist)\b`)
	mutReAllDecision = lazyRe(
		`\b(allow|permit|ask|confirm|prompt|approve|approval|block|deny|forbid|stop|prevent|log|audit|record|track|force|substitute|rewrite)\b`)
	mutReAllSeverity = lazyRe(
		`\b(critical|error|strict|severe|warn|warning|caution|info|informational|notice|low)\b`)
	mutRePriority = lazyRe(`\bpriority\s+(?:to\s+)?(\d{1,3})\b`)
	mutReQuoted   = lazyRe("\"([^\"]+)\"|'([^']+)'|`([^`]+)`")
)

func mutTargetFrom(segment string, extra *regexp.Regexp) string {
	s := mutReVerbWords().ReplaceAllString(segment, " ")
	s = regexp.MustCompile(`\b(decision|severity|priority|exception|into|to)\b`).ReplaceAllString(s, " ")
	if extra != nil {
		s = extra.ReplaceAllString(s, " ")
	}
	return mutReNormWS().ReplaceAllString(s, " ")
}

func mutExceptionValues(transcript string) []string {
	if out := mutQuotedValues(transcript); len(out) > 0 {
		return out
	}
	norm := mutNormalize(transcript)
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`\bfor\s+(.+?)(?:\s+(?:in|on|to)\b.*)?$`),
		regexp.MustCompile(`\ballow\s+(.+?)\s+(?:in|on|for)\b`),
		regexp.MustCompile(`\b(?:except|whitelist)\s+(.+?)(?:\s+(?:in|on|for)\b.*)?$`),
		regexp.MustCompile(`\bcontain(?:s|ing)?\s+(.+?)$`),
	}
	for _, re := range patterns {
		if m := re.FindStringSubmatch(norm); m != nil {
			raw := strings.TrimSpace(m[1])
			if raw != "" {
				return []string{raw}
			}
		}
	}
	return nil
}

func mutQuotedValues(transcript string) []string {
	quoted := mutReQuoted().FindAllStringSubmatch(transcript, -1)
	if len(quoted) == 0 {
		return nil
	}
	out := make([]string, 0, len(quoted))
	for _, m := range quoted {
		for i := 1; i <= 3; i++ {
			if m[i] != "" {
				out = append(out, m[i])
				break
			}
		}
	}
	return out
}

func mutSummarize(op, ruleID string, extra map[string]any) string {
	switch op {
	case "delete":
		return `Delete the rule "` + ruleID + `".`
	case "disable":
		return `Turn OFF the rule "` + ruleID + `" (it will stop enforcing).`
	case "enable":
		return `Turn ON the rule "` + ruleID + `".`
	case "set-decision":
		dec, _ := extra["decision"].(string)
		return `Change "` + ruleID + `" to ` + strings.ToUpper(dec) + `.`
	case "set-severity":
		sev, _ := extra["severity"].(string)
		return `Set "` + ruleID + `" severity to ` + sev + `.`
	case "set-priority":
		p, _ := extra["priority"].(int)
		return `Set "` + ruleID + `" priority to ` + custItoa(p) + `.`
	case "add-exception":
		vals, _ := extra["values"].([]string)
		quoted := make([]string, 0, len(vals))
		for _, v := range vals {
			quoted = append(quoted, `"`+v+`"`)
		}
		suffix := ""
		if len(vals) > 1 {
			suffix = "s"
		}
		return `Add exception` + suffix + ` to "` + ruleID + `": ` + strings.Join(quoted, ", ") + `.`
	}
	return ""
}

var mutDestructive = map[string]bool{"delete": true, "disable": true}

func mutNoTarget(op string, res mutResolution) mutMatch {
	m := mutMatch{
		Kind:            "mutation",
		Matched:         true,
		RequiresConfirm: mutDestructive[op],
		Alternatives:    res.alternatives,
		Confidence:      res.confidence,
	}
	opCopy := op
	m.Op = &opCopy
	if res.reason != "" {
		m.Reason = &res.reason
	}
	return m
}

func mutResolved(op, ruleID, summary string, res mutResolution) mutMatch {
	m := mutMatch{
		Kind:            "mutation",
		Matched:         true,
		RequiresConfirm: mutDestructive[op],
		Alternatives:    []string{},
		Confidence:      res.confidence,
	}
	opCopy := op
	m.Op = &opCopy
	m.RuleID = &ruleID
	m.Summary = &summary
	return m
}

func mutMatchMutation(rawTranscript string, ruleIDs []string) (mutMatch, bool) {
	t := mutNormalize(rawTranscript)

	for _, v := range mutSimpleVerbs {
		if regexp.MustCompile(v.pattern).MatchString(t) {
			return mutResolveOp(v.op, t, ruleIDs, nil, nil), true
		}
	}

	if m, ok := mutMatchAddException(rawTranscript, t, ruleIDs); ok {
		return m, true
	}

	if m, ok := mutMatchChange(t, ruleIDs); ok {
		return m, true
	}

	return mutNoMatch, false
}

var mutSimpleVerbs = []struct{ op, pattern string }{
	{"delete", `\b(delete|remove|drop|nuke|get rid of)\b`},
	{"disable", `\b(disable|deactivate|turn off|switch off|pause|mute)\b`},
	{"enable", `\b(enable|activate|turn on|switch on|re-?enable|unmute)\b`},
}

func mutResolveOp(op, t string, ruleIDs []string, extra *regexp.Regexp, extraMap map[string]any) mutMatch {
	res := mutResolveTarget(mutTargetFrom(t, extra), ruleIDs)
	return mutFinishOp(op, res, extraMap)
}

func mutFinishOp(op string, res mutResolution, extraMap map[string]any) mutMatch {
	if res.ruleID == "" {
		return mutNoTarget(op, res)
	}
	sum := mutSummarize(op, res.ruleID, extraMap)
	return mutResolved(op, res.ruleID, sum, res)
}

func mutMatchAddException(rawTranscript, t string, ruleIDs []string) (mutMatch, bool) {
	exceptRe := regexp.MustCompile(`\b(exception|except|whitelist)\b`)
	allowForRe := regexp.MustCompile(`\ballow\s+.+\s+(?:in|on|for)\s+.+\b`)
	dontBlockRe := regexp.MustCompile(`\bdon'?t\s+(?:block|fire|flag)\b`)
	if !exceptRe.MatchString(t) && !allowForRe.MatchString(t) && !dontBlockRe.MatchString(t) {
		return mutNoMatch, false
	}
	vals := mutExceptionValues(rawTranscript)
	seg := t
	for _, v := range vals {
		seg = strings.ReplaceAll(seg, mutNormalize(v), " ")
	}
	res := mutResolveTarget(mutTargetFrom(seg, nil), ruleIDs)
	if len(vals) == 0 {
		return mutMissingExceptionValue(res), true
	}
	return mutFinishOp("add-exception", res, map[string]any{"values": vals}), true
}

func mutMissingExceptionValue(res mutResolution) mutMatch {
	m := mutMatch{
		Kind:         "mutation",
		Matched:      true,
		Alternatives: res.alternatives,
		Confidence:   res.confidence,
	}
	op := "add-exception"
	m.Op = &op
	if res.ruleID != "" {
		m.RuleID = &res.ruleID
	}
	reason := "missing_exception_value"
	m.Reason = &reason
	return m
}

func mutMatchChange(t string, ruleIDs []string) (mutMatch, bool) {
	if !regexp.MustCompile(`\b(change|set|make|switch|turn)\b`).MatchString(t) {
		return mutNoMatch, false
	}
	if m, ok := mutMatchSetPriority(t, ruleIDs); ok {
		return m, true
	}
	severity := mutFirstWordValue(mutSeverityWords(), t)
	decision := mutFirstWordValue(mutDecisionWords(), t)
	wantsSeverity := regexp.MustCompile(`\bseverity\b`).MatchString(t) || (severity != "" && decision == "")
	if wantsSeverity && severity != "" && custValidSeverity(severity) {
		return mutResolveOp("set-severity", t, ruleIDs, mutReAllSeverity(), map[string]any{"severity": severity}), true
	}
	if decision != "" && custValidDecision(decision) {
		return mutResolveOp("set-decision", t, ruleIDs, mutReAllDecision(), map[string]any{"decision": decision}), true
	}
	return mutNoMatch, false
}

func mutFirstWordValue(pairs []mutDecisionPair, t string) string {
	for _, p := range pairs {
		if p.re.MatchString(t) {
			return p.val
		}
	}
	return ""
}

func mutMatchSetPriority(t string, ruleIDs []string) (mutMatch, bool) {
	pm := mutRePriority().FindStringSubmatch(t)
	if pm == nil {
		return mutNoMatch, false
	}
	prio := 0
	for _, ch := range pm[1] {
		prio = prio*10 + int(ch-'0')
	}
	if prio < 0 || prio > 100 {
		return mutNoMatch, false
	}
	return mutResolveOp("set-priority", t, ruleIDs, nil, map[string]any{"priority": prio}), true
}

func mutLiveRuleIDs(rulesDir string) []string {
	fm := rulesFileMap(rulesDir)
	ids := make([]string, 0, len(fm))
	for id := range fm {
		ids = append(ids, id)
	}
	return ids
}

type dictCreateResult struct {
	Kind string `json:"kind"`
	dictMatchResult
}

func (r *Router) dictRunWithMutation(transcript string) any {
	ruleIDs := mutLiveRuleIDs(r.rulesDir())
	if result, matched := mutMatchMutation(transcript, ruleIDs); matched {
		return result
	}
	createResult := dictWithPreview(dictMatch(transcript))
	return dictCreateResult{Kind: "create", dictMatchResult: createResult}
}

func dictRunVoiceJSONFallback(r *Router, req *http.Request) (any, bool) {
	ct := req.Header.Get("Content-Type")
	if !strings.Contains(ct, "application/json") {
		return nil, false
	}
	var body map[string]any
	if err := readJSONBody(req, &body); err != nil || body == nil {
		return nil, false
	}
	transcript, isStr := body["transcript"].(string)
	if !isStr || transcript == "" {
		return nil, false
	}
	result := dictWithPreview(dictMatch(transcript))
	return result, true
}

func (r *Router) mutRulesDir() string { return r.rulesDir() }

func mutLiveRuleIDsFromDir(rulesDir string) []string {
	entries, err := os.ReadDir(rulesDir)
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
			continue
		}
		fullPath := filepath.Join(rulesDir, e.Name())
		content, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(content), "\n") {
			if m := custRuleOpen().FindStringSubmatch(strings.TrimSpace(line)); m != nil {
				ids = append(ids, m[1])
			}
		}
	}
	return ids
}
