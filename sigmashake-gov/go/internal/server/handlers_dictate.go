package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
)

func (r *Router) registerDictate() {
	r.mux.HandleFunc("GET /api/rules/dictate/templates", r.handleGetDictateTemplates)
	r.mux.HandleFunc("POST /api/rules/dictate", r.handlePostDictate)
	r.mux.HandleFunc("POST /api/rules/dictate/voice", r.handlePostDictateVoice)
	r.mux.HandleFunc("POST /api/rules/dictate/save", r.handlePostDictateSave)
}

type dictTemplate struct {
	id            string
	name          string
	description   string
	example       string
	intentPhrases []*regexp.Regexp
	slots         []dictSlotDef
	build         func(slots map[string]string, mods dictModifiers) dictNewRuleArgs
}

type dictSlotDef struct {
	name        string
	label       string
	extractor   dictExtractor
	defaultVal  string
	placeholder string
	required    bool
	hasDefault  bool
}

type dictExtractor struct {
	kind     string
	keywords []string
	words    int
	stopAt   []string
	vocab    []string
}

type dictModifiers struct {
	severity     *string
	priority     *int
	nameOverride *string
}

type dictNewRuleArgs struct {
	Name       string  `json:"name"`
	Decision   string  `json:"decision"`
	Target     string  `json:"target"`
	Field      string  `json:"field"`
	Operator   string  `json:"operator"`
	Value      string  `json:"value"`
	Message    string  `json:"message"`
	Severity   string  `json:"severity"`
	Priority   int     `json:"priority"`
	Prompt     *string `json:"prompt,omitempty"`
	Substitute *string `json:"substitute,omitempty"`
}

type dictMatchResult struct {
	Matched      bool              `json:"matched"`
	Transcript   string            `json:"transcript"`
	Modifiers    dictModifiersOut  `json:"modifiers"`
	TemplateID   *string           `json:"templateId,omitempty"`
	Slots        map[string]string `json:"slots,omitempty"`
	MissingSlots []string          `json:"missingSlots,omitempty"`
	Args         *dictNewRuleArgs  `json:"args,omitempty"`
	Score        int               `json:"score"`
	Alternatives []string          `json:"alternatives"`
	Preview      *string           `json:"preview,omitempty"`
	PreviewError *string           `json:"previewError,omitempty"`
}

type dictModifiersOut struct {
	Severity     *string `json:"severity,omitempty"`
	Priority     *int    `json:"priority,omitempty"`
	NameOverride *string `json:"nameOverride,omitempty"`
}

func (m dictModifiers) out() dictModifiersOut {
	return dictModifiersOut{Severity: m.severity, Priority: m.priority, NameOverride: m.nameOverride}
}

func dictStr(s string) *string { return &s }

const dictTargetGlobal = "any"

func dictIsSeverity(v string) bool {
	switch v {
	case "error", "warning", "info":
		return true
	}
	return false
}

func dictIsDecision(v string) bool {
	switch v {
	case "allow", "block", "log", "shadow", "ask", "force":
		return true
	}
	return false
}

func dictIsTarget(v string) bool {
	switch v {
	case "execution", "read", "write", "edit", "search", "agent", "network", "any":
		return true
	}
	return false
}

func dictIsOperator(v string) bool {
	switch v {
	case "CONTAINS", "GLOB", "REGEX", "STARTS_WITH", "ENDS_WITH", "EQUALS", "WORD", "LINE_CONTAINS", "LINE_REGEX":
		return true
	}
	return false
}

func dictIsField(v string) bool {
	switch v {
	case "command", "path", "content", "tool":
		return true
	}
	return strings.HasPrefix(v, "input.") && len(v) > 6
}

var dictToolVocab = []string{
	"bash", "read", "write", "edit", "multiedit", "glob", "grep",
	"agent", "webfetch", "websearch", "task", "notebookedit",
}

var (
	dictReSlugNonAlnum = lazyRe(`[^a-z0-9]+`)
	dictReSlugEdge     = lazyRe(`^-+|-+$`)
	dictReSlugTrailing = lazyRe(`-+$`)
)

func dictSlugify(value string, max int) string {
	slug := strings.ToLower(value)
	slug = dictReSlugNonAlnum().ReplaceAllString(slug, "-")
	slug = dictReSlugEdge().ReplaceAllString(slug, "")
	if len([]rune(slug)) > max {
		slug = string([]rune(slug)[:max])
	}
	slug = dictReSlugTrailing().ReplaceAllString(slug, "")
	if slug == "" {
		return "pattern"
	}
	return slug
}

func dictNameFor(prefix, slotValue string, mods dictModifiers) string {
	if mods.nameOverride != nil {
		return *mods.nameOverride
	}
	return prefix + "-" + dictSlugify(slotValue, 24)
}

func dictDefaultSeverity(mods dictModifiers) string {
	if mods.severity != nil {
		return *mods.severity
	}
	return "error"
}

func dictDefaultPriority(mods dictModifiers, fallback int) int {
	if mods.priority != nil {
		return *mods.priority
	}
	return fallback
}

var dictReLeadingDot = lazyRe(`^\.`)

var dictTemplates = lazyValue("dictTemplates", dictBuildTemplates)

func dictBuildTemplates() []dictTemplate {
	return []dictTemplate{
		dictTemplateBlockCommand(),
		dictTemplateAskBeforeCommand(),
		dictTemplateLogCommand(),
		dictTemplateBlockEditPath(),
		dictTemplateAskBeforeEditPath(),
		dictTemplateBanContent(),
		dictTemplateBlockTool(),
		dictTemplateBlockNetworkDomain(),
		dictTemplateBlockExtension(),
		dictTemplateForceSubstitute(),
		dictTemplateBlockReadPath(),
	}
}

func dictCaseInsensitive(pats ...string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, 0, len(pats))
	for _, p := range pats {
		out = append(out, regexp.MustCompile("(?i)"+p))
	}
	return out
}

func dictTemplateBlockCommand() dictTemplate {
	return dictTemplate{
		id:          "block-command",
		name:        "Block command pattern",
		description: "Deny any shell command containing the given pattern.",
		example:     "block every command containing the dangerous pattern",
		intentPhrases: dictCaseInsensitive(
			`\bblock\s+(?:\w+\s+){0,3}command(?:s)?\b`,
			`\bno\s+\S+\s+command(?:s)?\b`,
			`\bdeny\s+(?:\w+\s+){0,3}command(?:s)?\b`,
			`\bdon'?t\s+(?:allow|let\s+me)\s+run\b`,
			`\bnever\s+run\b`,
		),
		slots: []dictSlotDef{{
			name: "pattern", label: "Command pattern", required: true,
			extractor:   dictExtractor{kind: "after_keyword", keywords: []string{"containing", "with", "like", "matching", "run", "running"}, words: 3},
			placeholder: "pattern to match",
		}},
		build: func(slots map[string]string, mods dictModifiers) dictNewRuleArgs {
			pattern := slots["pattern"]
			return dictNewRuleArgs{
				Name: dictNameFor("block", pattern, mods), Decision: "block", Target: "execution",
				Field: "command", Operator: "CONTAINS", Value: pattern,
				Message:  `Blocked: command pattern "` + pattern + `" is not allowed.`,
				Severity: dictDefaultSeverity(mods), Priority: dictDefaultPriority(mods, 90),
			}
		},
	}
}

func dictTemplateAskBeforeCommand() dictTemplate {
	return dictTemplate{
		id:          "ask-before-command",
		name:        "Ask before command",
		description: "Require approval before running a command pattern.",
		example:     "ask before running install commands",
		intentPhrases: dictCaseInsensitive(
			`\bask\s+(?:me\s+)?before\b`,
			`\bconfirm\s+(?:before\s+)?(?:running|every)\b`,
			`\bprompt\s+(?:me\s+)?before\b`,
			`\brequire\s+approval\b`,
		),
		slots: []dictSlotDef{{
			name: "pattern", label: "Command pattern", required: true,
			extractor:   dictExtractor{kind: "after_keyword", keywords: []string{"running", "before", "every", "each"}, words: 3},
			placeholder: "pattern to match",
		}},
		build: func(slots map[string]string, mods dictModifiers) dictNewRuleArgs {
			pattern := slots["pattern"]
			return dictNewRuleArgs{
				Name: dictNameFor("ask-before", pattern, mods), Decision: "ask", Target: "execution",
				Field: "command", Operator: "CONTAINS", Value: pattern,
				Message:  `Approval required to run "` + pattern + `".`,
				Prompt:   dictStr(`About to run a command matching "` + pattern + `". Approve?`),
				Severity: dictDefaultSeverity(mods), Priority: dictDefaultPriority(mods, 80),
			}
		},
	}
}

func dictTemplateLogCommand() dictTemplate {
	return dictTemplate{
		id:          "log-command",
		name:        "Log command",
		description: "Record (but allow) commands matching a pattern.",
		example:     "log every curl command",
		intentPhrases: dictCaseInsensitive(
			`\blog\s+(?:\w+\s+){0,3}command(?:s)?\b`,
			`\btrack\s+(?:\w+\s+){0,3}command(?:s)?\b`,
			`\brecord\s+(?:\w+\s+){0,3}command(?:s)?\b`,
			`\baudit\s+(?:\w+\s+){0,3}command(?:s)?\b`,
		),
		slots: []dictSlotDef{{
			name: "pattern", label: "Command pattern", required: true,
			extractor:   dictExtractor{kind: "after_keyword", keywords: []string{"log", "track", "record", "audit", "all"}, words: 2},
			placeholder: "pattern to match",
		}},
		build: func(slots map[string]string, mods dictModifiers) dictNewRuleArgs {
			pattern := slots["pattern"]
			return dictNewRuleArgs{
				Name: dictNameFor("log", pattern, mods), Decision: "log", Target: "execution",
				Field: "command", Operator: "CONTAINS", Value: pattern,
				Message:  `Logged: command matched "` + pattern + `".`,
				Severity: dictDefaultSeverity(mods), Priority: dictDefaultPriority(mods, 50),
			}
		},
	}
}

func dictTemplateBlockEditPath() dictTemplate {
	return dictTemplate{
		id:          "block-edit-path",
		name:        "Block edits to path",
		description: "Deny writes/edits to files matching a glob.",
		example:     "block edits to the secrets folder",
		intentPhrases: dictCaseInsensitive(
			`\bblock\s+(?:edits?|writes?|changes?)\s+to\b`,
			`\bno\s+(?:edits?|writes?|changes?)\s+to\b`,
			`\bprotect\s+\S+\s+file(?:s)?\b`,
			`\bdon'?t\s+(?:edit|write|modify|touch)\b`,
		),
		slots: []dictSlotDef{{
			name: "glob", label: "Path glob", required: true,
			extractor: dictExtractor{kind: "glob"}, placeholder: "e.g. **/secrets/**",
		}},
		build: func(slots map[string]string, mods dictModifiers) dictNewRuleArgs {
			glob := slots["glob"]
			return dictNewRuleArgs{
				Name: dictNameFor("protect-path", glob, mods), Decision: "block", Target: "write",
				Field: "path", Operator: "GLOB", Value: glob,
				Message:  "Edits to " + glob + " are blocked.",
				Severity: dictDefaultSeverity(mods), Priority: dictDefaultPriority(mods, 90),
			}
		},
	}
}

func dictTemplateAskBeforeEditPath() dictTemplate {
	return dictTemplate{
		id:          "ask-before-edit-path",
		name:        "Ask before edit",
		description: "Require approval before editing files matching a glob.",
		example:     "ask before editing the migrations folder",
		intentPhrases: dictCaseInsensitive(
			`\bask\s+(?:me\s+)?before\s+(?:editing|writing|modifying|touching)\b`,
			`\bconfirm\s+(?:edits?|writes?)\s+to\b`,
		),
		slots: []dictSlotDef{{
			name: "glob", label: "Path glob", required: true,
			extractor: dictExtractor{kind: "glob"}, placeholder: "e.g. **/migrations/**",
		}},
		build: func(slots map[string]string, mods dictModifiers) dictNewRuleArgs {
			glob := slots["glob"]
			return dictNewRuleArgs{
				Name: dictNameFor("ask-edit", glob, mods), Decision: "ask", Target: "write",
				Field: "path", Operator: "GLOB", Value: glob,
				Message:  "Approval required to edit " + glob + ".",
				Prompt:   dictStr("About to edit a file matching " + glob + ". Approve?"),
				Severity: dictDefaultSeverity(mods), Priority: dictDefaultPriority(mods, 80),
			}
		},
	}
}

func dictTemplateBanContent() dictTemplate {
	return dictTemplate{
		id:          "ban-content",
		name:        "Ban content pattern",
		description: "Deny writes that contain a forbidden line (e.g. console.log).",
		example:     "no console.log in any file",
		intentPhrases: dictCaseInsensitive(
			`\bno\s+\S+\s+(?:in|inside)\b`,
			`\bban\s+\S+\b`,
			`\bforbid\s+\S+\b`,
			`\bblock\s+\S+\s+(?:in|inside)\b`,
		),
		slots: []dictSlotDef{{
			name: "pattern", label: "Forbidden line content", required: true,
			extractor:   dictExtractor{kind: "after_keyword", keywords: []string{"no", "ban", "forbid", "block"}, words: 2, stopAt: dictContentScopeWords},
			placeholder: "e.g. console.log",
		}},
		build: func(slots map[string]string, mods dictModifiers) dictNewRuleArgs {
			pattern := slots["pattern"]
			return dictNewRuleArgs{
				Name: dictNameFor("ban", pattern, mods), Decision: "block", Target: "write",
				Field: "content", Operator: "LINE_CONTAINS", Value: pattern,
				Message:  `"` + pattern + `" is not allowed in committed code.`,
				Severity: dictDefaultSeverity(mods), Priority: dictDefaultPriority(mods, 70),
			}
		},
	}
}

func dictTemplateBlockTool() dictTemplate {
	return dictTemplate{
		id:          "block-tool",
		name:        "Block tool",
		description: "Block all calls to a specific agent tool.",
		example:     "block the webfetch tool",
		intentPhrases: dictCaseInsensitive(
			`\bblock\s+(?:the\s+)?\S+\s+tool\b`,
			`\bdisable\s+(?:the\s+)?\S+\s+tool\b`,
			`\bno\s+\S+\s+tool\b`,
		),
		slots: []dictSlotDef{{
			name: "tool", label: "Tool name", required: true,
			extractor:   dictExtractor{kind: "tool_name", vocab: dictToolVocab},
			placeholder: "e.g. webfetch",
		}},
		build: func(slots map[string]string, mods dictModifiers) dictNewRuleArgs {
			tool := slots["tool"]
			return dictNewRuleArgs{
				Name: dictNameFor("block-tool", tool, mods), Decision: "block", Target: dictTargetGlobal,
				Field: "tool", Operator: "EQUALS", Value: tool,
				Message:  `Tool "` + tool + `" is disabled by policy.`,
				Severity: dictDefaultSeverity(mods), Priority: dictDefaultPriority(mods, 90),
			}
		},
	}
}

func dictTemplateBlockNetworkDomain() dictTemplate {
	return dictTemplate{
		id:          "block-network-domain",
		name:        "Block network domain",
		description: "Block outbound network calls to a domain.",
		example:     "block requests to evil.example.com",
		intentPhrases: dictCaseInsensitive(
			`\bblock\s+(?:requests?|calls?|traffic)\s+to\b`,
			`\bno\s+(?:requests?|calls?|traffic)\s+to\b`,
			`\bdeny\s+(?:network|outbound)\b`,
		),
		slots: []dictSlotDef{{
			name: "domain", label: "Domain", required: true,
			extractor: dictExtractor{kind: "domain"}, placeholder: "e.g. evil.example.com",
		}},
		build: func(slots map[string]string, mods dictModifiers) dictNewRuleArgs {
			domain := slots["domain"]
			return dictNewRuleArgs{
				Name: dictNameFor("block-net", domain, mods), Decision: "block", Target: "network",
				Field: "command", Operator: "CONTAINS", Value: domain,
				Message:  "Network calls to " + domain + " are blocked.",
				Severity: dictDefaultSeverity(mods), Priority: dictDefaultPriority(mods, 90),
			}
		},
	}
}

func dictTemplateBlockExtension() dictTemplate {
	return dictTemplate{
		id:          "block-extension",
		name:        "Block file extension",
		description: "Deny writes to files with a given extension.",
		example:     "no writes to dotenv files",
		intentPhrases: dictCaseInsensitive(
			`\bno\s+writes?\s+to\s+(?:\.\S+|dotenv)\b`,
			`\bblock\s+\S+\s+to\s+(?:\.\S+|dotenv)\s+files?\b`,
			`\bprotect\s+(?:\.\S+|dotenv)\s+files?\b`,
		),
		slots: []dictSlotDef{{
			name: "extension", label: "File extension", required: true,
			extractor: dictExtractor{kind: "extension"}, placeholder: "e.g. .env",
		}},
		build: func(slots map[string]string, mods dictModifiers) dictNewRuleArgs {
			ext := slots["extension"]
			return dictNewRuleArgs{
				Name:     dictNameFor("protect-ext", dictReLeadingDot().ReplaceAllString(ext, ""), mods),
				Decision: "block", Target: "write",
				Field: "path", Operator: "ENDS_WITH", Value: ext,
				Message:  "Writes to " + ext + " files are blocked.",
				Severity: dictDefaultSeverity(mods), Priority: dictDefaultPriority(mods, 90),
			}
		},
	}
}

func dictTemplateForceSubstitute() dictTemplate {
	return dictTemplate{
		id:          "force-substitute",
		name:        "Force command substitution",
		description: "Replace a matched command with a safer substitute.",
		example:     "replace the unsafe binary with the safe wrapper",
		intentPhrases: dictCaseInsensitive(
			`\breplace\b[^.]{1,60}\bwith\b`,
			`\bswap\b[^.]{1,60}\b(?:for|with)\b`,
			`\bsubstitute\b`,
			`\brewrite\b[^.]{1,60}\b(?:to|as)\b`,
		),
		slots: []dictSlotDef{
			{
				name: "pattern", label: "Original pattern", required: true,
				extractor:   dictExtractor{kind: "after_keyword", keywords: []string{"replace", "swap", "substitute", "rewrite"}, words: 2},
				placeholder: "original",
			},
			{
				name: "substitute", label: "Substitute", required: true,
				extractor:   dictExtractor{kind: "after_keyword", keywords: []string{"with", "for", "to", "as"}, words: 3},
				placeholder: "safer replacement",
			},
		},
		build: func(slots map[string]string, mods dictModifiers) dictNewRuleArgs {
			pattern := slots["pattern"]
			substitute := slots["substitute"]
			return dictNewRuleArgs{
				Name: dictNameFor("force", pattern, mods), Decision: "force", Target: "execution",
				Field: "command", Operator: "CONTAINS", Value: pattern,
				Message:    `Rewrote "` + pattern + `" → "` + substitute + `".`,
				Substitute: dictStr(substitute),
				Severity:   dictDefaultSeverity(mods), Priority: dictDefaultPriority(mods, 70),
			}
		},
	}
}

func dictTemplateBlockReadPath() dictTemplate {
	return dictTemplate{
		id:          "block-read-path",
		name:        "Block reading path",
		description: "Deny reads of files matching a glob.",
		example:     "block reading the keys folder",
		intentPhrases: dictCaseInsensitive(
			`\bblock\s+read(?:s|ing)?\s+(?:of\s+|from\s+)?\b`,
			`\bno\s+read(?:s|ing)?\s+(?:of\s+|from\s+)?\b`,
			`\bdeny\s+access\s+to\b`,
			`\bprotect\s+\S+\s+from\s+read(?:s|ing)?\b`,
		),
		slots: []dictSlotDef{{
			name: "glob", label: "Path glob", required: true,
			extractor: dictExtractor{kind: "glob"}, placeholder: "e.g. **/id_rsa",
		}},
		build: func(slots map[string]string, mods dictModifiers) dictNewRuleArgs {
			glob := slots["glob"]
			return dictNewRuleArgs{
				Name: dictNameFor("block-read", glob, mods), Decision: "block", Target: "read",
				Field: "path", Operator: "GLOB", Value: glob,
				Message:  "Reads of " + glob + " are blocked.",
				Severity: dictDefaultSeverity(mods), Priority: dictDefaultPriority(mods, 90),
			}
		},
	}
}

func dictFindTemplate(id string) *dictTemplate {
	for i := range dictTemplates() {
		if dictTemplates()[i].id == id {
			return &dictTemplates()[i]
		}
	}
	return nil
}

var dictStopwords = map[string]struct{}{
	"a": {}, "an": {}, "the": {}, "to": {}, "of": {}, "for": {}, "in": {}, "on": {},
	"at": {}, "and": {}, "or": {}, "but": {}, "is": {}, "are": {}, "was": {}, "were": {},
	"be": {}, "this": {}, "that": {}, "these": {}, "those": {}, "me": {}, "my": {}, "us": {},
	"our": {}, "it": {}, "them": {}, "their": {}, "please": {},
	"all": {}, "every": {}, "each": {}, "any": {},
}

var dictContentScopeWords = []string{"in", "inside", "within", "from", "anywhere", "across", "under"}

var dictSlotBoundaryWords = map[string]struct{}{
	"with": {}, "for": {}, "to": {}, "as": {}, "and": {}, "or": {},
	"command": {}, "commands": {}, "tool": {}, "tools": {}, "file": {}, "files": {},
	"folder": {}, "folders": {}, "directory": {}, "directories": {}, "dir": {},
	"extension": {}, "extensions": {},
}

type dictSeverityKeyword struct {
	re  *regexp.Regexp
	sev string
}

var dictSeverityKeywords = lazyValue("dictSeverityKeywords", func() []dictSeverityKeyword {
	return []dictSeverityKeyword{
		{regexp.MustCompile(`(?i)\b(?:critical|strict|always|hard\s+block|never)\b`), "error"},
		{regexp.MustCompile(`(?i)\b(?:warn|warning|caution)\b`), "warning"},
		{regexp.MustCompile(`(?i)\b(?:info|just\s+log|notice|track\s+only)\b`), "info"},
	}
})

var (
	dictReNormalizePunct  = lazyRe(`[,;:!?]+`)
	dictReNormalizeWS     = lazyRe(`\s+`)
	dictReTokenStripLead  = lazyRe("^[(\"'`<\\[]+")
	dictReTokenStripTrail = lazyRe("[)\"'`>\\].]+$")
	dictReQuoted          = lazyRe("\"([^\"]+)\"|'([^']+)'|`([^`]+)`")
	dictReGlobToken       = lazyRe(`^(?:[*]{1,2}/|/|[\w.-]+/|[\w.-]+\*|[*][\w.-]*)`)
	dictRePathToken       = lazyRe(`[\\/*]`)
	dictReFolder          = lazyRe(`(?i)\b([a-z][a-z0-9_-]{1,40})\s+(?:folder|directory|dir)\b`)
	dictReDomain          = lazyRe(`(?i)\b([a-z0-9-]+(?:\.[a-z0-9-]+){1,})\b`)
	dictReExtension       = lazyRe(`(?i)\B(\.[a-z0-9]{1,8})\b`)
	dictReDotenv          = lazyRe(`(?i)\bdotenv\b`)
	dictReName            = lazyRe("(?i)\\b(?:call|name)\\s+it\\s+[\"'`]?([a-z][a-z0-9-]{1,40})[\"'`]?")
	dictRePriority        = lazyRe(`(?i)\bpriority\s+(\d{1,3})\b`)
	dictReWordChar        = lazyRe(`\w`)
)

func dictNormalize(transcript string) string {
	s := dictReNormalizePunct().ReplaceAllString(transcript, " ")
	s = dictReNormalizeWS().ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func dictTokenStrip(t string) string {
	t = dictReTokenStripLead().ReplaceAllString(t, "")
	t = dictReTokenStripTrail().ReplaceAllString(t, "")
	return t
}

func dictTokenize(text string) []string {
	parts := dictReNormalizeWS().Split(text, -1)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		stripped := dictTokenStrip(p)
		if stripped == "" {
			continue
		}
		out = append(out, stripped)
	}
	return out
}

func dictExtractQuoted(transcript string) (string, bool) {
	m := dictReQuoted().FindStringSubmatch(transcript)
	if m == nil {
		return "", false
	}
	for i := 1; i <= 3; i++ {
		if m[i] != "" {
			return m[i], true
		}
	}
	return "", false
}

func dictExtractAfterKeyword(transcript string, keywords []string, words int) (string, bool) {
	return dictExtractAfterKeywordStop(transcript, keywords, words, nil)
}

func dictExtractAfterKeywordStop(transcript string, keywords []string, words int, stopAt []string) (string, bool) {
	if q, ok := dictExtractQuoted(transcript); ok {
		return q, true
	}
	lower := strings.ToLower(transcript)
	for _, kw := range keywords {
		if v, ok := dictScanAfterKeyword(transcript, lower, strings.ToLower(kw), words, stopAt); ok {
			return v, true
		}
	}
	return "", false
}

func dictScanAfterKeyword(transcript, lower, kwLower string, words int, stopAt []string) (string, bool) {
	pos := 0
	for pos < len(lower) {
		rel := strings.Index(lower[pos:], kwLower)
		if rel == -1 {
			break
		}
		idx := pos + rel
		if dictKeywordOnWordBoundary(lower, idx, len(kwLower)) {
			rest := strings.TrimSpace(transcript[idx+len(kwLower):])
			if taken := dictTakeWordsAfter(dictTokenize(rest), words, stopAt); len(taken) > 0 {
				return strings.Join(taken, " "), true
			}
		}
		pos = idx + len(kwLower)
	}
	return "", false
}

func dictKeywordOnWordBoundary(lower string, idx, n int) bool {
	before := " "
	if idx > 0 {
		before = string(lower[idx-1])
	}
	after := " "
	if idx+n < len(lower) {
		after = string(lower[idx+n])
	}
	return !dictReWordChar().MatchString(before) && !dictReWordChar().MatchString(after)
}

func dictTakeWordsAfter(tokens []string, words int, stopAt []string) []string {
	taken := make([]string, 0, words)
	for _, tok := range tokens {
		if len(taken) >= words {
			break
		}
		if _, isStop := dictStopwords[strings.ToLower(tok)]; isStop && len(taken) == 0 {
			continue
		}
		if len(taken) > 0 && dictTokenEndsCapture(tok, stopAt) {
			break
		}
		taken = append(taken, tok)
	}
	return taken
}

func dictTokenEndsCapture(tok string, stopAt []string) bool {
	lower := strings.ToLower(tok)
	if _, isBoundary := dictSlotBoundaryWords[lower]; isBoundary {
		return true
	}
	return slices.Contains(stopAt, lower)
}

func dictExtractGlob(transcript string) (string, bool) {
	if q, ok := dictExtractQuoted(transcript); ok {
		if strings.ContainsAny(q, `\/*.`) {
			return q, true
		}
	}
	for _, tok := range dictTokenize(transcript) {
		if dictReGlobToken().MatchString(tok) || dictRePathToken().MatchString(tok) {
			return tok, true
		}
	}
	if m := dictReFolder().FindStringSubmatch(transcript); m != nil {
		name := strings.ToLower(m[1])
		if _, isStop := dictStopwords[name]; !isStop {
			return "**/" + name + "/**", true
		}
	}
	return "", false
}

func dictExtractDomain(transcript string) (string, bool) {
	if q, ok := dictExtractQuoted(transcript); ok {
		if dictReDomain().MatchString(q) {
			return q, true
		}
	}
	if m := dictReDomain().FindStringSubmatch(transcript); m != nil {
		return m[1], true
	}
	return "", false
}

func dictExtractExtension(transcript string) (string, bool) {
	if m := dictReExtension().FindStringSubmatch(transcript); m != nil {
		return m[1], true
	}
	if dictReDotenv().MatchString(transcript) {
		return ".env", true
	}
	return "", false
}

func dictExtractToolName(transcript string, vocab []string) (string, bool) {
	lower := strings.ToLower(transcript)
	for _, t := range vocab {
		re := regexp.MustCompile(`\b` + regexp.QuoteMeta(t) + `\b`)
		if re.MatchString(lower) {
			return t, true
		}
	}
	return "", false
}

func dictRunExtractor(transcript string, ex dictExtractor) (string, bool) {
	switch ex.kind {
	case "quoted":
		return dictExtractQuoted(transcript)
	case "after_keyword":
		words := ex.words
		if words == 0 {
			words = 2
		}
		return dictExtractAfterKeywordStop(transcript, ex.keywords, words, ex.stopAt)
	case "glob":
		return dictExtractGlob(transcript)
	case "domain":
		return dictExtractDomain(transcript)
	case "extension":
		return dictExtractExtension(transcript)
	case "tool_name":
		return dictExtractToolName(transcript, ex.vocab)
	}
	return "", false
}

func dictExtractModifiers(transcript string) dictModifiers {
	var mods dictModifiers
	for _, sk := range dictSeverityKeywords() {
		if sk.re.MatchString(transcript) {
			sev := sk.sev
			mods.severity = &sev
			break
		}
	}
	if m := dictReName().FindStringSubmatch(transcript); m != nil {
		name := strings.ToLower(m[1])
		mods.nameOverride = &name
	}
	if m := dictRePriority().FindStringSubmatch(transcript); m != nil {
		if p, err := strconv.Atoi(m[1]); err == nil && p >= 0 && p <= 100 {
			mods.priority = &p
		}
	}
	return mods
}

func dictScoreTemplate(t *dictTemplate, transcript string) int {
	score := 0
	for _, re := range t.intentPhrases {
		if m := re.FindString(transcript); m != "" {
			score += len(m)
		}
	}
	return score
}

type dictScored struct {
	idx   int
	score int
}

func dictFillSlots(t *dictTemplate, transcript string) (map[string]string, []string) {
	slots := map[string]string{}
	var missing []string
	for _, def := range t.slots {
		v, ok := dictRunExtractor(transcript, def.extractor)
		if ok && len(v) > 0 {
			slots[def.name] = v
		} else if def.hasDefault {
			slots[def.name] = def.defaultVal
		} else if def.required {
			missing = append(missing, def.name)
		}
	}
	return slots, missing
}

func dictMatch(rawTranscript string) dictMatchResult {
	transcript := dictNormalize(rawTranscript)
	modifiers := dictExtractModifiers(transcript)

	scored := make([]dictScored, 0, len(dictTemplates()))
	for i := range dictTemplates() {
		s := dictScoreTemplate(&dictTemplates()[i], transcript)
		if s > 0 {
			scored = append(scored, dictScored{idx: i, score: s})
		}
	}
	sort.SliceStable(scored, func(a, b int) bool { return scored[a].score > scored[b].score })

	if len(scored) == 0 {
		return dictMatchResult{
			Matched:      false,
			Transcript:   rawTranscript,
			Modifiers:    modifiers.out(),
			Score:        0,
			Alternatives: []string{},
		}
	}

	winner := &dictTemplates()[scored[0].idx]
	alternatives := []string{}
	for i := 1; i < len(scored) && i < 4; i++ {
		alternatives = append(alternatives, dictTemplates()[scored[i].idx].id)
	}

	slots, missing := dictFillSlots(winner, transcript)
	tid := winner.id

	if len(missing) > 0 {
		return dictMatchResult{
			Matched:      true,
			Transcript:   rawTranscript,
			Modifiers:    modifiers.out(),
			TemplateID:   &tid,
			Slots:        slots,
			MissingSlots: missing,
			Score:        scored[0].score,
			Alternatives: alternatives,
		}
	}

	args := winner.build(slots, modifiers)
	return dictMatchResult{
		Matched:      true,
		Transcript:   rawTranscript,
		Modifiers:    modifiers.out(),
		TemplateID:   &tid,
		Slots:        slots,
		Args:         &args,
		Score:        scored[0].score,
		Alternatives: alternatives,
	}
}

func dictRebuildWithSlots(templateID string, slots map[string]string, modifiers dictModifiers) dictMatchResult {
	t := dictFindTemplate(templateID)
	if t == nil {
		return dictMatchResult{
			Matched:      false,
			Transcript:   "",
			Modifiers:    modifiers.out(),
			Score:        0,
			Alternatives: []string{},
		}
	}
	var missing []string
	for _, d := range t.slots {
		if !d.required {
			continue
		}
		v, has := slots[d.name]
		if !has || len(strings.TrimSpace(v)) == 0 {
			missing = append(missing, d.name)
		}
	}
	tid := templateID
	if len(missing) > 0 {
		return dictMatchResult{
			Matched:      true,
			Transcript:   "",
			Modifiers:    modifiers.out(),
			TemplateID:   &tid,
			Slots:        slots,
			MissingSlots: missing,
			Score:        1,
			Alternatives: []string{},
		}
	}
	args := t.build(slots, modifiers)
	return dictMatchResult{
		Matched:      true,
		Transcript:   "",
		Modifiers:    modifiers.out(),
		TemplateID:   &tid,
		Slots:        slots,
		Args:         &args,
		Score:        1,
		Alternatives: []string{},
	}
}

func dictWithPreview(result dictMatchResult) dictMatchResult {
	if result.Args == nil {
		return result
	}
	dsl, err := dictEmitAndValidate(*result.Args)
	if err != nil {
		msg := err.Error()
		result.PreviewError = &msg
		return result
	}
	result.Preview = &dsl
	return result
}

func dictDecisionToDSL(decision string) (string, bool) {
	switch decision {
	case "allow":
		return "ALLOW", true
	case "block", "deny":
		return "DENY", true
	case "log":
		return "LOG", true
	case "shadow":
		return "SHADOW", true
	case "ask":
		return "ASK", true
	case "force":
		return "FORCE", true
	}
	return "", false
}

func dictEmitRule(args dictNewRuleArgs) (string, error) {
	dslDecision, ok := dictDecisionToDSL(args.Decision)
	if !ok {
		return "", &dictError{"Unknown decision: " + args.Decision}
	}
	escapedValue := strings.ReplaceAll(args.Value, `"`, `\"`)
	escapedMessage := strings.ReplaceAll(args.Message, `"`, `\"`)

	lines := []string{
		"rule " + args.Name + " {",
		"  priority " + strconv.Itoa(args.Priority),
		"  severity " + args.Severity,
		"  " + dslDecision + " " + args.Target,
		"  IF " + args.Field + " " + args.Operator + ` "` + escapedValue + `"`,
		`  MESSAGE "` + escapedMessage + `"`,
	}

	if dslDecision == "ASK" {
		promptText := `Rule "` + args.Name + `" requires approval.`
		if args.Prompt != nil {
			promptText = *args.Prompt
		}
		promptText = strings.ReplaceAll(promptText, `"`, `\"`)
		lines = append(lines, `  PROMPT "`+promptText+`"`)
	}
	if dslDecision == "FORCE" {
		subText := ""
		if args.Substitute != nil {
			subText = *args.Substitute
		}
		subText = strings.ReplaceAll(subText, `"`, `\"`)
		if subText == "" {
			return "", &dictError{"FORCE decision requires a substitute"}
		}
		lines = append(lines, `  SUBSTITUTE "`+subText+`"`)
	}

	lines = append(lines, "}", "")
	return strings.Join(lines, "\n"), nil
}

func dictEmitAndValidate(args dictNewRuleArgs) (string, error) {
	dsl, err := dictEmitRule(args)
	if err != nil {
		return "", err
	}
	if perr := rulechain.Check(dsl, "<dictate>"); perr != nil {
		return "", perr
	}
	return dsl, nil
}

type dictError struct{ msg string }

func (e *dictError) Error() string { return e.msg }

type dictTemplateSlotOut struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Required    bool   `json:"required"`
	Placeholder string `json:"placeholder"`
}

type dictTemplateOut struct {
	ID          string                `json:"id"`
	Name        string                `json:"name"`
	Description string                `json:"description"`
	Example     string                `json:"example"`
	Slots       []dictTemplateSlotOut `json:"slots"`
}

func (r *Router) handleGetDictateTemplates(w http.ResponseWriter, _ *http.Request) {
	out := make([]dictTemplateOut, 0, len(dictTemplates()))
	for i := range dictTemplates() {
		t := &dictTemplates()[i]
		slots := make([]dictTemplateSlotOut, 0, len(t.slots))
		for _, s := range t.slots {
			slots = append(slots, dictTemplateSlotOut{
				Name: s.name, Label: s.label, Required: s.required, Placeholder: s.placeholder,
			})
		}
		out = append(out, dictTemplateOut{
			ID: t.id, Name: t.name, Description: t.description, Example: t.example, Slots: slots,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": out})
}

func (r *Router) handlePostDictate(w http.ResponseWriter, req *http.Request) {
	var raw map[string]any
	if err := readJSONBody(req, &raw); err != nil {
		writeError(w, http.StatusBadRequest, "bad_json")
		return
	}
	if raw == nil {
		writeError(w, http.StatusBadRequest, "bad_body")
		return
	}

	if tIDRaw, present := raw["templateId"]; present {
		tID, ok := tIDRaw.(string)
		if !ok {
			writeError(w, http.StatusBadRequest, "bad_template_id")
			return
		}
		slots := dictCollectSlotValues(raw["slots"])
		modifiers := dictCollectModifiers(raw)
		result := dictRebuildWithSlots(tID, slots, modifiers)
		writeJSON(w, http.StatusOK, dictWithPreview(result))
		return
	}

	transcript, ok := raw["transcript"].(string)
	if !ok {
		writeError(w, http.StatusBadRequest, "missing_transcript")
		return
	}

	writeJSON(w, http.StatusOK, r.dictRunWithMutation(transcript))
}

var dictVoiceTimeout = 100 * time.Second

func dictVoiceUpstreamError(upstream int) (int, string) {
	switch upstream {
	case http.StatusRequestEntityTooLarge:
		return http.StatusRequestEntityTooLarge, "audio_too_large"
	case http.StatusUnprocessableEntity:
		return http.StatusUnprocessableEntity, "bad_audio"
	case http.StatusTooManyRequests:
		return http.StatusTooManyRequests, "rate_limited"
	case http.StatusGatewayTimeout:
		return http.StatusGatewayTimeout, "stt_timeout"
	case http.StatusServiceUnavailable:
		return http.StatusServiceUnavailable, "navi_asr_unavailable"
	}
	return http.StatusBadGateway, "navi_failed"
}

func (r *Router) handlePostDictateVoice(w http.ResponseWriter, req *http.Request) {
	if result, handled := dictRunVoiceJSONFallback(r, req); handled {
		writeJSON(w, http.StatusOK, result)
		return
	}

	token := dictNaviSecret()
	if token == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error":   "navi_not_configured",
			"message": "Voice dictation needs NAVI_API_SECRET, NAVI_API_SECRET_FILE naming a file with mode 0600, or the default file navi-api-secret (mode 0600) in the SigmaShake data directory, on the gov daemon to call the local Navi daemon (remote persona ASR).",
		})
		return
	}

	naviBase, naviOK := dictNaviBase()
	if !naviOK {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error":   "navi_not_configured",
			"message": "NAVI_URL must be an http URL on this host (127.0.0.1, ::1 or localhost). A remote Navi needs SSG_NAVI_ALLOW_REMOTE=1 and an https URL.",
		})
		return
	}

	audio, ok := dictVoiceReadAudio(w, req)
	if !ok {
		return
	}

	resp, ok := dictVoiceCallNavi(w, req, naviBase, token, audio)
	if !ok {
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		dictVoiceWriteUpstreamError(w, resp)
		return
	}

	transcript, ok := dictVoiceReadTranscript(w, resp)
	if !ok {
		return
	}

	result := dictMatch(transcript)
	writeJSON(w, http.StatusOK, dictWithPreview(result))
}

const dictVoiceMaxAudioBytes = 16 << 20

const dictNaviSecretFileMax = 4096

func dictNaviSecret() string {
	if v := strings.TrimSpace(os.Getenv("NAVI_API_SECRET")); v != "" {
		return v
	}
	if path := os.Getenv("NAVI_API_SECRET_FILE"); path != "" {
		return dictReadSecretFile(path)
	}
	return dictReadSecretFile(filepath.Join(config.Dir(), "navi-api-secret"))
}

func dictNaviRawURL() string {
	if raw := os.Getenv("NAVI_URL"); raw != "" {
		return raw
	}
	return "http://127.0.0.1:7898"
}

func dictNaviParseURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return nil, false
	}
	return u, true
}

func dictNaviIsLoopback(host string) bool {
	return host == "127.0.0.1" || host == "::1" || host == "localhost"
}

func dictNaviSchemeAllowed(scheme string, loopback bool) bool {
	if loopback && scheme == "http" {
		return true
	}
	return os.Getenv("SSG_NAVI_ALLOW_REMOTE") == "1" && scheme == "https"
}

func dictNaviBase() (string, bool) {
	raw := dictNaviRawURL()
	u, ok := dictNaviParseURL(raw)
	if !ok || !dictNaviSchemeAllowed(u.Scheme, dictNaviIsLoopback(u.Hostname())) {
		return "", false
	}
	return strings.TrimRight(raw, "/"), true
}

var dictVoiceTransportHook func(*http.Transport)

func dictVoiceNewClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	if dictVoiceTransportHook != nil {
		dictVoiceTransportHook(tr)
	}
	return &http.Client{
		Timeout:   dictVoiceTimeout,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func dictReadSecretFile(path string) string {
	f, err := dictOpenSecretFile(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > dictNaviSecretFileMax {
		return ""
	}
	if !dictSecretOwnerOK(fi) {
		return ""
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(f, dictNaviSecretFileMax+1))
	if err != nil || len(b) > dictNaviSecretFileMax {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func dictVoiceReadAudio(w http.ResponseWriter, req *http.Request) ([]byte, bool) {
	audio, err := io.ReadAll(io.LimitReader(req.Body, dictVoiceMaxAudioBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "read_failed")
		return nil, false
	}
	if len(audio) > dictVoiceMaxAudioBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "audio_too_large")
		return nil, false
	}
	if len(audio) == 0 {
		writeError(w, http.StatusBadRequest, "empty_audio")
		return nil, false
	}
	return audio, true
}

func dictVoiceCallNavi(w http.ResponseWriter, req *http.Request, naviBase, token string, audio []byte) (*http.Response, bool) {
	ct := req.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/octet-stream"
	}

	proxyReq, err := http.NewRequestWithContext(req.Context(), http.MethodPost, naviBase+"/api/v1/transcribe_rule", bytes.NewReader(audio))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":  "navi_unreachable",
			"detail": err.Error(),
		})
		return nil, false
	}
	proxyReq.Header.Set("X-Navi-Token", token)
	proxyReq.Header.Set("Content-Type", ct)
	dictVoiceClient := dictVoiceNewClient()

	resp, err := dictVoiceClient.Do(proxyReq)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":  "navi_unreachable",
			"detail": err.Error(),
		})
		return nil, false
	}
	return resp, true
}

func dictVoiceWriteUpstreamError(w http.ResponseWriter, resp *http.Response) {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
	httpStatus, code := dictVoiceUpstreamError(resp.StatusCode)
	if resp.StatusCode == http.StatusTooManyRequests {
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			w.Header().Set("Retry-After", ra)
		}
	}
	writeJSON(w, httpStatus, map[string]any{
		"error":  code,
		"status": resp.StatusCode,
		"detail": string(raw),
	})
}

func dictVoiceReadTranscript(w http.ResponseWriter, resp *http.Response) (string, bool) {
	var naviResp struct {
		Transcript string `json:"transcript"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&naviResp); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":  "navi_failed",
			"status": resp.StatusCode,
			"detail": "invalid JSON from Navi: " + err.Error(),
		})
		return "", false
	}

	transcript := naviResp.Transcript
	if transcript == "" {
		writeError(w, http.StatusUnprocessableEntity, "empty_transcript")
		return "", false
	}
	return transcript, true
}

func dictCollectSlotValues(raw any) map[string]string {
	slots := map[string]string{}
	obj, ok := raw.(map[string]any)
	if !ok {
		return slots
	}
	for k, v := range obj {
		if s, isStr := v.(string); isStr {
			slots[k] = s
		}
	}
	return slots
}

func dictCollectModifiers(obj map[string]any) dictModifiers {
	var m dictModifiers
	if sevRaw, ok := obj["severity"].(string); ok && dictIsSeverity(sevRaw) {
		sev := sevRaw
		m.severity = &sev
	}
	if prioRaw, ok := obj["priority"].(float64); ok && prioRaw >= 0 && prioRaw <= 100 {
		p := int(prioRaw)
		m.priority = &p
	}
	if nameRaw, ok := obj["name"].(string); ok && len(nameRaw) > 0 {
		name := nameRaw
		m.nameOverride = &name
	}
	return m
}

func (r *Router) handlePostDictateSave(w http.ResponseWriter, req *http.Request) {
	var raw map[string]any
	if err := readJSONBody(req, &raw); err != nil {
		writeError(w, http.StatusBadRequest, "bad_json")
		return
	}
	if raw == nil {
		writeError(w, http.StatusBadRequest, "bad_body")
		return
	}

	args, verr := dictValidateNewRuleArgs(raw["args"])
	if verr != "" {
		writeError(w, http.StatusBadRequest, verr)
		return
	}

	dsl, emitErr := dictEmitAndValidate(*args)
	if emitErr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":  "invalid_rule",
			"detail": emitErr.Error(),
		})
		return
	}

	rulesDir := r.store.RulesDir()
	if !miscPathExists(rulesDir) {
		_ = os.MkdirAll(rulesDir, 0o755)
	}
	filePath := filepath.Join(rulesDir, args.Name+".rules")
	overwrite := raw["overwrite"] == true
	if miscPathExists(filePath) && !overwrite {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "exists",
			"file":    filePath,
			"message": "A rule with this name already exists. Pass overwrite:true to replace.",
		})
		return
	}
	if err := os.WriteFile(filePath, []byte(dsl), 0o644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":  "write_failed",
			"detail": err.Error(),
		})
		return
	}

	r.hub.Broadcast("rules-changed", nil)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"file":    filePath,
		"ruleId":  args.Name,
		"preview": dsl,
	})
}

var dictReRuleName = lazyRe(`^[a-z0-9][a-z0-9-]*[a-z0-9]$`)

func dictValidateNewRuleArgs(data any) (*dictNewRuleArgs, string) {
	obj, ok := dictAsRecord(data)
	if !ok {
		return nil, "args: expected object"
	}

	out := &dictNewRuleArgs{}
	if errStr := dictValidateRuleIdentity(obj, out); errStr != "" {
		return nil, errStr
	}
	if errStr := dictValidateRuleTexts(obj, out); errStr != "" {
		return nil, errStr
	}
	priority, errStr := dictValidateRulePriority(obj)
	if errStr != "" {
		return nil, errStr
	}
	out.Priority = priority

	prompt, perr := dictValidateOptionalString(obj["prompt"], "prompt")
	if perr != "" {
		return nil, perr
	}
	substitute, serr := dictValidateOptionalString(obj["substitute"], "substitute")
	if serr != "" {
		return nil, serr
	}
	out.Prompt = prompt
	out.Substitute = substitute
	return out, ""
}

func dictValidateRuleIdentity(obj map[string]any, out *dictNewRuleArgs) string {
	name, ok := dictAsString(obj["name"])
	if !ok {
		return "args.name: expected string"
	}
	if len([]rune(name)) < 3 || !dictReRuleName().MatchString(name) {
		return "args.name: must be kebab-case (3+ chars, lowercase letters, digits, hyphens)"
	}
	out.Name = name

	out.Decision, _ = dictAsString(obj["decision"])
	if !dictIsDecision(out.Decision) {
		return "args.decision: invalid value"
	}
	out.Target, _ = dictAsString(obj["target"])
	if !dictIsTarget(out.Target) {
		return "args.target: invalid value"
	}
	out.Field, _ = dictAsString(obj["field"])
	if !dictIsField(out.Field) {
		return "args.field: invalid value"
	}
	out.Operator, _ = dictAsString(obj["operator"])
	if !dictIsOperator(out.Operator) {
		return "args.operator: invalid value"
	}
	out.Severity, _ = dictAsString(obj["severity"])
	if !dictIsSeverity(out.Severity) {
		return "args.severity: invalid value"
	}
	return ""
}

func dictValidateRuleTexts(obj map[string]any, out *dictNewRuleArgs) string {
	value, ok := dictAsString(obj["value"])
	if !ok {
		return "args.value: expected string"
	}
	message, ok := dictAsString(obj["message"])
	if !ok {
		return "args.message: expected string"
	}
	out.Value = value
	out.Message = message
	return ""
}

func dictValidateRulePriority(obj map[string]any) (int, string) {
	priority := 50
	if pRaw, present := obj["priority"]; present {
		if pf, isNum := pRaw.(float64); isNum {
			if pf < 0 || pf > 100 {
				return 0, "args.priority: must be 0-100"
			}
			priority = int(pf)
		}
	}
	return priority, ""
}

func dictValidateOptionalString(v any, field string) (*string, string) {
	if v == nil {
		return nil, ""
	}
	s, ok := v.(string)
	if !ok {
		return nil, "args." + field + ": expected string"
	}
	return &s, ""
}

func dictAsRecord(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	if !ok || m == nil {
		return nil, false
	}
	return m, true
}

func dictAsString(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}
