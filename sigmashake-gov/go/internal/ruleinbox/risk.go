package ruleinbox

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

type Risk struct {
	Destructive bool     `json:"destructive"`
	Why         []string `json:"why"`
}

const (
	CategoryDestructive = "destructive-ops"
	CategoryNone        = "uncategorized"

	whyUnreadable = "The rule text cannot be read."
	whyCategory   = "Its category is Destructive operations."
)

type destructiveToken struct {
	why string
	re  *regexp.Regexp
	raw *regexp.Regexp
}

func rx(p string) *regexp.Regexp { return regexp.MustCompile(p) }

var destructiveTokens = []destructiveToken{
	{"It deletes files and folders without asking.",
		rx(`\brm (?:rf|fr|r f|f r|recursive force|force recursive)\b`), rmFlagsRE},
	{"It deletes files and folders without asking.", rx(`\bremove item\b.{0,80}\b(?:rec(?:u(?:r(?:se?)?)?)?|r)\b`), nil},
	{"It deletes files and folders without asking.", rx(`\b(?:rmdir|rd|del|erase)\b(?: /[a-z])* /s\b`), nil},
	{"It drops a database table or database.", rx(`\bdrop (?:table|database|schema)\b`), nil},
	{"It empties a database table.", rx(`\btruncate(?: table)?\b`), nil},
	{"It deletes rows from a database table.", rx(`\bdelete from\b`), nil},
	{"It force-pushes over git history.", rx(`\bgit\b.{0,40}\bpush\b.{0,60} (?:force|f)\b`), nil},
	{"It force-pushes over git history.", nil, rx(`\bgit\b[^\n]{0,40}\bpush\b[^\n]{0,60}\s-[a-z]*f`)},
	{"It force-pushes over git history.", nil, rx(`\bgit\b[^\n]{0,40}\bpush\b[^\n]{0,60}(?:\s\\?\+|\\s[+*]?\\\+)\S`)},
	{"It throws away local git changes.", rx(`\bgit\b.{0,40}\breset\b.{0,40}\bhard\b`), nil},
	{"It throws away local git changes.", rx(`\bgit\b.{0,40}\bclean\b.{0,20} \w*f\w*\b`), nil},
	{"It formats or overwrites a disk.", rx(`\b(?:mkfs|wipefs|shred)\b`), nil},
	{"It formats or overwrites a disk.", rx(`\bdd\b.{0,60}\bof=`), nil},
	{"It opens all permissions on a folder tree.", rx(`\bchmod\b.{0,12}\b(?:r[a-z]{0,3}|recursive)\b.{0,12}\b777\b`), nil},
	{"It opens all permissions on a folder tree.", rx(`\bchmod\b.{0,12}\b777\b.{0,12}\b(?:r[a-z]{0,3}|recursive)\b`), nil},
}

var rmFlagsRE = func() *regexp.Regexp {
	const sp = `(?:\s+|\\s[+*]?)`
	const rec, frc = `(?:-[a-z]*r[a-z]*|--recursive)`, `(?:-[a-z]*f[a-z]*|--force)`
	const both = `-[a-z]*(?:r[a-z]*f|f[a-z]*r)`
	const path = `(?:[^\s-]\S*` + sp + `){0,2}`
	const gap = `(?:\S+` + sp + `){0,3}`
	return rx(`\brm` + sp + path + `(?:` + both + `|` + rec + sp + gap + frc + `|` + frc + sp + gap + rec + `)`)
}()

var (
	spaceClassRE = regexp.MustCompile(`\[:space:\]`)
	escapeRE     = regexp.MustCompile(`\\.`)
	otherRE      = regexp.MustCompile(`[^a-z0-9=/]+`)
)

func normalizeRuleText(s string) string {
	s = strings.ToLower(s)
	s = spaceClassRE.ReplaceAllString(s, " ")
	s = escapeRE.ReplaceAllString(s, " ")
	return " " + strings.TrimSpace(otherRE.ReplaceAllString(s, " ")) + " "
}

func destructiveWhys(text string) []string {
	norm := normalizeRuleText(text)
	low := strings.ToLower(text)
	var out []string
	for _, t := range destructiveTokens {
		if (t.re != nil && t.re.MatchString(norm)) || (t.raw != nil && t.raw.MatchString(low)) {
			out = append(out, t.why)
		}
	}
	return out
}

func (pf *parsedFile) categoryFile() string {
	if pf.catFile != "" {
		return filepath.Base(pf.catFile)
	}
	return pf.path
}

func (pf *parsedFile) ruleCategory(pr rules.ParsedRule) string {
	var explicit *string
	if pr.Category != "" {
		explicit = &pr.Category
	}
	f := pf.categoryFile()
	return rules.EffectiveCategory(rules.CategoryRule{
		ID: pr.ID, Target: pr.Target, Category: explicit, SourceFile: f,
	}, f)
}

func (pf *parsedFile) ruleText(i int) string {
	pr := pf.rules[i]
	if i < len(pf.spans) {
		return pr.ID + "\n" + pf.blockText(pf.spans[i])
	}
	return pr.ID + "\n" + pr.Message
}

func assess(pf *parsedFile, changed map[string]bool) (Risk, string, string) {
	if pf == nil || pf.err != nil {
		return Risk{Destructive: true, Why: []string{whyUnreadable}}, "", CategoryNone
	}
	risk := Risk{Why: []string{}}
	first, cat := "", ""
	for i, pr := range pf.rules {
		rc, whys := pf.ruleWhys(i)
		if len(whys) > 0 && first == "" {
			first = pr.ID
		}
		risk.add(whys)
		if cat == "" && (changed == nil || changed[pr.ID]) {
			cat = rc
		}
	}
	return risk, first, finalCategory(risk, cat)
}

func (pf *parsedFile) ruleWhys(i int) (string, []string) {
	rc := pf.ruleCategory(pf.rules[i])
	var whys []string
	if rc == CategoryDestructive {
		whys = append(whys, whyCategory)
	}
	return rc, append(whys, destructiveWhys(pf.ruleText(i))...)
}

func (r *Risk) add(whys []string) {
	for _, w := range whys {
		r.Destructive = true
		if !slices.Contains(r.Why, w) {
			r.Why = append(r.Why, w)
		}
	}
}

func finalCategory(risk Risk, cat string) string {
	switch {
	case risk.Destructive:
		return CategoryDestructive
	case cat == "":
		return CategoryNone
	}
	return cat
}
