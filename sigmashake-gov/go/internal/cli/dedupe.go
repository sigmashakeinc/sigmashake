package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

const (
	dedupeJaccardThreshold = 0.7
	dedupeTFIDFThreshold   = 0.6
)

type dedupeCondition struct {
	field    string
	operator string
	value    string
	negate   bool
}

type dedupeRule struct {
	id       string
	target   string
	priority int
	message  string
	groups   [][]dedupeCondition
	ambient  bool
}

type dedupeRuleWithSource struct {
	rule dedupeRule
	file string
}

func newDedupeCmd() *cobra.Command {
	var (
		search  string
		check   bool
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:   "dedupe",
		Short: "Detect duplicate rules (exact / structural / semantic) — also a pre-write check",
		Long: `ssg dedupe — rule deduplication engine.

Three tiers: exact SHA-256 logic match, structural Jaccard similarity, and
semantic TF-IDF cosine similarity. Exits 1 on a Tier 1 or Tier 2 hit so it can
gate CI. Also acts as a pre-write check via --check (reads rule DSL on stdin).`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if check {
				return dedupeRunCheck(jsonOut)
			}
			if search != "" {
				return dedupeRunSearch(search, jsonOut)
			}
			return dedupeRunScan(jsonOut)
		},
	}
	f := cmd.Flags()
	f.StringVar(&search, "search", "", "search rules by keyword (TF-IDF cosine)")
	f.BoolVar(&check, "check", false, "read proposed rule DSL from stdin, check for duplicates")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func dedupeLoadCorpus() []dedupeRuleWithSource {
	rulesDir := defaultRulesDir()
	var corpus []dedupeRuleWithSource
	entries, err := os.ReadDir(rulesDir)
	if err != nil {
		_ = filepath.Walk(rulesDir, func(path string, info os.FileInfo, werr error) error {
			if werr != nil || info.IsDir() || !strings.HasSuffix(path, ".rules") {
				return nil
			}
			corpus = append(corpus, dedupeReadFile(path)...)
			return nil
		})
		return corpus
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
			continue
		}
		corpus = append(corpus, dedupeReadFile(filepath.Join(rulesDir, e.Name()))...)
	}
	return corpus
}

func dedupeReadFile(path string) []dedupeRuleWithSource {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []dedupeRuleWithSource
	for _, r := range dedupeParseSource(string(data)) {
		if r.ambient {
			continue
		}
		out = append(out, dedupeRuleWithSource{rule: r, file: path})
	}
	return out
}

func dedupeParseSource(src string) []dedupeRule {
	var rules []dedupeRule
	lines := strings.Split(src, "\n")
	i := 0
	for i < len(lines) {
		line := strings.TrimSpace(lines[i])
		i++
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, "rule ") || !strings.HasSuffix(line, "{") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		r := dedupeRule{id: parts[1], target: "any", priority: 50}
		r, i = dedupeParseRuleBody(lines, i, r)
		rules = append(rules, r)
	}
	return rules
}

func dedupeParseRuleBody(lines []string, i int, r dedupeRule) (dedupeRule, int) {
	var current [][]dedupeCondition

	for i < len(lines) {
		body := strings.TrimSpace(lines[i])
		i++
		if body == "}" {
			break
		}
		if body == "" || strings.HasPrefix(body, "#") {
			continue
		}
		current = dedupeApplyBodyLine(&r, current, body)
	}
	if len(current) > 0 {
		r.groups = append(r.groups, current...)
	}
	return r, i
}

func dedupeApplyBodyLine(r *dedupeRule, current [][]dedupeCondition, body string) [][]dedupeCondition {
	upper := strings.ToUpper(body)

	switch {
	case strings.HasPrefix(upper, "IF "):
		if len(current) > 0 {
			r.groups = append(r.groups, current...)
		}
		return dedupeParseExpr(body[len("IF "):])
	case strings.HasPrefix(upper, "OR "):
		return append(current, dedupeParseExpr(body[len("OR "):])...)
	case strings.HasPrefix(upper, "AND "):
		return dedupeCrossProduct(current, dedupeParseExpr(body[len("AND "):]))
	}
	if len(current) > 0 {
		r.groups = append(r.groups, current...)
		current = nil
	}
	dedupeApplyDirective(r, body, upper)
	return current
}

func dedupeApplyDirective(r *dedupeRule, body, upper string) {
	switch {
	case body == "AMBIENT":
		r.ambient = true
	case strings.HasPrefix(body, "priority "):
		var p int
		if _, err := fmt.Sscanf(strings.Fields(body)[1], "%d", &p); err == nil {
			r.priority = p
		}
	case strings.HasPrefix(upper, "MESSAGE "):
		r.message = extractQuotedValue(strings.TrimSpace(body[len("MESSAGE "):]))
	default:
		if _, tgt, ok := ruleDecisionLineParts(body); ok {
			r.target = tgt
		}
	}
}

func dedupeParseExpr(expr string) [][]dedupeCondition {
	expr = strings.TrimSpace(expr)
	for strings.HasPrefix(expr, "(") && strings.HasSuffix(expr, ")") {
		expr = strings.TrimSpace(expr[1 : len(expr)-1])
	}
	var group []dedupeCondition
	for _, atom := range dedupeSplitAnd(expr) {
		if c, ok := dedupeParseAtom(atom); ok {
			group = append(group, c)
		}
	}
	if len(group) == 0 {
		return nil
	}
	return [][]dedupeCondition{group}
}

func dedupeSplitAnd(expr string) []string {
	var parts []string
	var buf strings.Builder
	inQuote := false
	tokens := strings.Fields(expr)
	flush := func() {
		if s := strings.TrimSpace(buf.String()); s != "" {
			parts = append(parts, s)
		}
		buf.Reset()
	}
	for _, tok := range tokens {
		q := strings.Count(tok, `"`)
		if !inQuote && tok == "AND" {
			flush()
			continue
		}
		if buf.Len() > 0 {
			buf.WriteByte(' ')
		}
		buf.WriteString(tok)
		if q%2 == 1 {
			inQuote = !inQuote
		}
	}
	flush()
	return parts
}

func dedupeParseAtom(atom string) (dedupeCondition, bool) {
	atom = strings.TrimSpace(atom)
	negate := false
	if strings.HasPrefix(strings.ToUpper(atom), "NOT ") {
		negate = true
		atom = strings.TrimSpace(atom[len("NOT "):])
	}
	sp := strings.IndexByte(atom, ' ')
	if sp < 0 {
		return dedupeCondition{}, false
	}
	field := atom[:sp]
	rest := strings.TrimSpace(atom[sp+1:])
	if strings.HasPrefix(strings.ToUpper(rest), "NOT ") {
		negate = true
		rest = strings.TrimSpace(rest[len("NOT "):])
	}
	sp2 := strings.IndexByte(rest, ' ')
	if sp2 < 0 {
		return dedupeCondition{}, false
	}
	op := strings.ToUpper(rest[:sp2])
	if op == "MATCHES" {
		op = "REGEX"
	}
	value := extractQuotedValue(strings.TrimSpace(rest[sp2+1:]))
	return dedupeCondition{field: field, operator: op, value: value, negate: negate}, true
}

func dedupeCrossProduct(left, right [][]dedupeCondition) [][]dedupeCondition {
	if len(left) == 0 {
		return right
	}
	if len(right) == 0 {
		return left
	}
	product := make([][]dedupeCondition, 0, len(left)*len(right))
	for _, a := range left {
		for _, b := range right {
			combined := make([]dedupeCondition, 0, len(a)+len(b))
			combined = append(combined, a...)
			combined = append(combined, b...)
			product = append(product, combined)
		}
	}
	return product
}

func dedupeCanonicalize(r dedupeRule) string {
	normalizedGroups := make([][]string, 0, len(r.groups))
	for _, g := range r.groups {
		conds := make([]string, 0, len(g))
		for _, c := range g {
			neg := ""
			if c.negate {
				neg = "NOT_"
			}
			conds = append(conds, fmt.Sprintf("%s:%s%s:%s", c.field, neg, c.operator, strings.ToLower(c.value)))
		}
		sort.Strings(conds)
		normalizedGroups = append(normalizedGroups, conds)
	}
	sort.Slice(normalizedGroups, func(i, j int) bool {
		return strings.Join(normalizedGroups[i], "\x00") < strings.Join(normalizedGroups[j], "\x00")
	})
	b, _ := json.Marshal(map[string]any{
		"target": r.target,
		"groups": normalizedGroups,
	})
	return string(b)
}

func dedupeRuleHash(r dedupeRule) string {
	sum := sha256.Sum256([]byte(dedupeCanonicalize(r)))
	return hex.EncodeToString(sum[:])
}

func dedupeConditionTokens(r dedupeRule) map[string]bool {
	tok := map[string]bool{}
	for _, g := range r.groups {
		for _, c := range g {
			neg := ""
			if c.negate {
				neg = "NOT_"
			}
			tok[fmt.Sprintf("%s:%s%s:%s", c.field, neg, c.operator, strings.ToLower(c.value))] = true
		}
	}
	return tok
}

func dedupeJaccard(a, b dedupeRule) float64 {
	if a.target != b.target {
		return 0
	}
	ta := dedupeConditionTokens(a)
	tb := dedupeConditionTokens(b)
	union := map[string]bool{}
	for t := range ta {
		union[t] = true
	}
	for t := range tb {
		union[t] = true
	}
	if len(union) == 0 {
		return 0
	}
	inter := 0
	for t := range ta {
		if tb[t] {
			inter++
		}
	}
	return float64(inter) / float64(len(union))
}

func dedupeSharedConditions(a, b dedupeRule) []string {
	bSet := map[string]bool{}
	for _, g := range b.groups {
		for _, c := range g {
			bSet[dedupeCondString(c)] = true
		}
	}
	seen := map[string]bool{}
	var shared []string
	for _, g := range a.groups {
		for _, c := range g {
			s := dedupeCondString(c)
			if bSet[s] && !seen[s] {
				seen[s] = true
				shared = append(shared, s)
			}
		}
	}
	return shared
}

func dedupeCondString(c dedupeCondition) string {
	neg := ""
	if c.negate {
		neg = "NOT "
	}
	return fmt.Sprintf("%s %s%s %q", c.field, neg, c.operator, c.value)
}

type dedupeTfIdf struct {
	vocab   []string
	vectors map[string][]float64
}

func dedupeExtractTokens(r dedupeRule) []string {
	toks := make([]string, 0, 3+len(r.groups))
	toks = append(toks, dedupeTokenize(r.message)...)
	toks = append(toks, strings.FieldsFunc(r.id, func(c rune) bool { return c == '-' || c == '_' })...)
	toks = append(toks, r.target)
	for _, g := range r.groups {
		for _, c := range g {
			toks = append(toks, c.field)
			if c.negate {
				toks = append(toks, "not")
			}
			toks = append(toks, strings.ToLower(c.operator))
			toks = append(toks, dedupeTokenize(c.value)...)
		}
	}
	out := make([]string, 0, len(toks))
	for _, t := range toks {
		t = strings.ToLower(t)
		if len(t) > 1 {
			out = append(out, t)
		}
	}
	return out
}

func dedupeTokenize(text string) []string {
	fields := strings.FieldsFunc(strings.ToLower(text), func(c rune) bool {
		switch c {
		case ' ', '\t', '\n', '\r', '-', '_', '.', '/', '\\', '\'', '*', '?',
			'!', ',', ';', ':', '(', ')', '[', ']', '{', '}', '+', '"':
			return true
		}
		return false
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if len(f) > 1 {
			out = append(out, f)
		}
	}
	return out
}

func dedupeBuildTfIdf(rules []dedupeRule) dedupeTfIdf {
	docTokens := make(map[string][]string, len(rules))
	for _, r := range rules {
		docTokens[r.id] = dedupeExtractTokens(r)
	}
	vocabSet := map[string]bool{}
	for _, toks := range docTokens {
		for _, t := range toks {
			vocabSet[t] = true
		}
	}
	vocab := make([]string, 0, len(vocabSet))
	for t := range vocabSet {
		vocab = append(vocab, t)
	}
	sort.Strings(vocab)

	n := len(docTokens)
	if n == 0 {
		n = 1
	}
	df := dedupeDocFreq(docTokens)

	vectors := make(map[string][]float64, len(docTokens))
	for id, toks := range docTokens {
		vectors[id] = dedupeTfIdfVector(toks, vocab, df, n)
	}
	return dedupeTfIdf{vocab: vocab, vectors: vectors}
}

func dedupeDocFreq(docTokens map[string][]string) map[string]int {
	df := map[string]int{}
	for _, toks := range docTokens {
		seen := map[string]bool{}
		for _, t := range toks {
			if !seen[t] {
				seen[t] = true
				df[t]++
			}
		}
	}
	return df
}

func dedupeTfIdfVector(toks, vocab []string, df map[string]int, n int) []float64 {
	tf := map[string]int{}
	for _, t := range toks {
		tf[t]++
	}
	length := len(toks)
	if length == 0 {
		length = 1
	}
	vec := make([]float64, len(vocab))
	for i, term := range vocab {
		tfVal := float64(tf[term]) / float64(length)
		dfVal := df[term]
		idf := 0.0
		if dfVal > 0 {
			idf = math.Log(float64(n) / float64(dfVal))
		}
		vec[i] = tfVal * idf
	}
	return vec
}

func dedupeCosine(a, b []float64) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

type dedupePair struct {
	aID, bID         string
	aFile, bFile     string
	hash, similarity any
	shared           []string
	score            float64
}

func dedupeRunScan(jsonOut bool) error {
	corpus := dedupeLoadCorpus()
	if len(corpus) == 0 {
		if jsonOut {
			b, _ := json.Marshal(map[string]any{"rules": 0, "duplicates": []any{}, "clean": true})
			fmt.Println(string(b))
		} else {
			fmt.Printf("No .rules files found in %s\nRun: ssg init\n", defaultRulesDir())
		}
		return nil
	}

	tier1, tier1Pairs := dedupeScanTier1(corpus)

	rules := make([]dedupeRule, len(corpus))
	for i, e := range corpus {
		rules[i] = e.rule
	}
	idx := dedupeBuildTfIdf(rules)

	knownPairs := map[string]bool{}
	for k := range tier1Pairs {
		knownPairs[k] = true
	}

	tier2 := dedupeScanTier2(corpus, tier1Pairs, knownPairs)
	tier3 := dedupeScanTier3(corpus, idx, knownPairs)

	clean := len(tier1) == 0 && len(tier2) == 0
	total := len(tier1) + len(tier2) + len(tier3)

	if jsonOut {
		dedupePrintScanJSON(len(corpus), total, clean, tier1, tier2, tier3)
	} else {
		dedupePrintScanHuman(corpus, total, clean, tier1, tier2, tier3)
	}

	if !clean {
		osExit(1)
	}
	return nil
}

func dedupeScanTier1(corpus []dedupeRuleWithSource) ([]dedupePair, map[string]bool) {
	hashMap := map[string][]dedupeRuleWithSource{}
	for _, e := range corpus {
		h := dedupeRuleHash(e.rule)
		hashMap[h] = append(hashMap[h], e)
	}
	var tier1 []dedupePair
	for h, bucket := range hashMap {
		if len(bucket) < 2 {
			continue
		}
		for i := 0; i < len(bucket); i++ {
			for j := i + 1; j < len(bucket); j++ {
				tier1 = append(tier1, dedupePair{
					aID: bucket[i].rule.id, aFile: bucket[i].file,
					bID: bucket[j].rule.id, bFile: bucket[j].file,
					hash: h,
				})
			}
		}
	}
	tier1Pairs := map[string]bool{}
	for _, p := range tier1 {
		tier1Pairs[dedupePairKey(p.aID, p.bID)] = true
	}
	return tier1, tier1Pairs
}

func dedupeScanTier2(corpus []dedupeRuleWithSource, tier1Pairs, knownPairs map[string]bool) []dedupePair {
	var tier2 []dedupePair
	for i := 0; i < len(corpus); i++ {
		for j := i + 1; j < len(corpus); j++ {
			a, b := corpus[i], corpus[j]
			if a.rule.target != b.rule.target {
				continue
			}
			key := dedupePairKey(a.rule.id, b.rule.id)
			jScore := dedupeJaccard(a.rule, b.rule)
			if jScore >= dedupeJaccardThreshold && !tier1Pairs[key] {
				tier2 = append(tier2, dedupePair{
					aID: a.rule.id, aFile: a.file, bID: b.rule.id, bFile: b.file,
					score: jScore, shared: dedupeSharedConditions(a.rule, b.rule),
				})
				knownPairs[key] = true
			}
		}
	}
	return tier2
}

func dedupeScanTier3(corpus []dedupeRuleWithSource, idx dedupeTfIdf, knownPairs map[string]bool) []dedupePair {
	var tier3 []dedupePair
	for i := 0; i < len(corpus); i++ {
		for j := i + 1; j < len(corpus); j++ {
			a, b := corpus[i], corpus[j]
			if cScore, ok := dedupeCosineCandidate(idx, a, b, knownPairs); ok {
				tier3 = append(tier3, dedupePair{
					aID: a.rule.id, aFile: a.file, bID: b.rule.id, bFile: b.file,
					score: cScore,
				})
			}
		}
	}
	return tier3
}

func dedupeCosineCandidate(idx dedupeTfIdf, a, b dedupeRuleWithSource, knownPairs map[string]bool) (float64, bool) {
	if a.rule.target != b.rule.target {
		return 0, false
	}
	key := dedupePairKey(a.rule.id, b.rule.id)
	if knownPairs[key] {
		return 0, false
	}
	va, oka := idx.vectors[a.rule.id]
	vb, okb := idx.vectors[b.rule.id]
	if !oka || !okb {
		return 0, false
	}
	cScore := dedupeCosine(va, vb)
	return cScore, cScore >= dedupeTFIDFThreshold
}

func dedupePrintScanJSON(rules, total int, clean bool, tier1, tier2, tier3 []dedupePair) {
	t1 := make([]map[string]any, 0, len(tier1))
	for _, p := range tier1 {
		hash, _ := p.hash.(string)
		if len(hash) > 16 {
			hash = hash[:16]
		}
		t1 = append(t1, map[string]any{
			"a":    map[string]string{"id": p.aID, "file": p.aFile},
			"b":    map[string]string{"id": p.bID, "file": p.bFile},
			"hash": hash,
		})
	}
	t2 := make([]map[string]any, 0, len(tier2))
	for _, p := range tier2 {
		shared := p.shared
		if shared == nil {
			shared = []string{}
		}
		t2 = append(t2, map[string]any{
			"a":          map[string]string{"id": p.aID, "file": p.aFile},
			"b":          map[string]string{"id": p.bID, "file": p.bFile},
			"similarity": dedupeRound4(p.score),
			"shared":     shared,
		})
	}
	t3 := make([]map[string]any, 0, len(tier3))
	for _, p := range tier3 {
		t3 = append(t3, map[string]any{
			"a":          map[string]string{"id": p.aID, "file": p.aFile},
			"b":          map[string]string{"id": p.bID, "file": p.bFile},
			"similarity": dedupeRound4(p.score),
		})
	}
	b, _ := json.Marshal(map[string]any{
		"rules": rules, "duplicates": total, "clean": clean,
		"tier1": t1, "tier2": t2, "tier3": t3,
	})
	fmt.Println(string(b))
}

func dedupePrintScanHuman(corpus []dedupeRuleWithSource, total int, clean bool, tier1, tier2, tier3 []dedupePair) {
	fmt.Printf("\nRule Deduplication Report — %d rules across %d file(s)\n",
		len(corpus), dedupeCountFiles(corpus))
	fmt.Printf("  Technology: %s\n\n", dedupeTechBreakdown(corpus))

	dedupePrintTier1Human(tier1)
	dedupePrintTier2Human(tier2)
	dedupePrintTier3Human(tier3)
	if total == 0 {
		fmt.Println("No duplicates found. All rules are unique.")
	} else {
		note := "(exit 1 — run ssg dedupe --fix to remove Tier 1 exact duplicates)"
		if clean {
			note = "(exit 0 — Tier 3 only, informational)"
		}
		fmt.Printf("%d duplicate pair(s) found. %s\n", total, note)
	}
}

func dedupePrintTier1Human(tier1 []dedupePair) {
	if len(tier1) == 0 {
		return
	}
	fmt.Println("Exact duplicates (Tier 1 — SHA-256 match):")
	for _, p := range tier1 {
		hash, _ := p.hash.(string)
		if len(hash) > 12 {
			hash = hash[:12]
		}
		fmt.Printf("  %s ↔ %s  [hash: %s...]\n", p.aID, p.bID, hash)
		fmt.Printf("    %s\n", p.aFile)
		fmt.Printf("    %s\n", p.bFile)
	}
	fmt.Println()
}

func dedupePrintTier2Human(tier2 []dedupePair) {
	if len(tier2) == 0 {
		return
	}
	fmt.Printf("Structural near-duplicates (Tier 2 — Jaccard ≥ %g):\n", dedupeJaccardThreshold)
	for _, p := range tier2 {
		fmt.Printf("  %s ↔ %s  [%.2f similarity]\n", p.aID, p.bID, p.score)
		if len(p.shared) > 0 {
			fmt.Println("    shared conditions:")
			for _, s := range p.shared {
				fmt.Printf("      %s\n", s)
			}
		}
	}
	fmt.Println()
}

func dedupePrintTier3Human(tier3 []dedupePair) {
	if len(tier3) == 0 {
		return
	}
	fmt.Printf("Semantic near-duplicates (Tier 3 — TF-IDF cosine ≥ %g):\n", dedupeTFIDFThreshold)
	for _, p := range tier3 {
		fmt.Printf("  %s ↔ %s  [%.2f similarity]\n", p.aID, p.bID, p.score)
	}
	fmt.Println()
}

func dedupeRunCheck(jsonOut bool) error {
	raw, err := io.ReadAll(os.Stdin)
	if err != nil || strings.TrimSpace(string(raw)) == "" {
		fmt.Fprintln(os.Stderr, "--check requires rule text on stdin")
		osExit(1)
	}
	parsed := dedupeParseSource(string(raw))
	proposed := dedupeFirstNonAmbient(parsed)
	if proposed == nil {
		fmt.Fprintln(os.Stderr, "--check: no valid rule found in stdin")
		osExit(1)
	}

	corpus := dedupeLoadCorpus()
	proposedHash := dedupeRuleHash(*proposed)

	for _, e := range corpus {
		if dedupeRuleHash(e.rule) == proposedHash {
			dedupeReportCheckTier1(e, jsonOut)
			osExit(1)
		}
	}
	for _, e := range corpus {
		score := dedupeJaccard(*proposed, e.rule)
		if score >= dedupeJaccardThreshold {
			dedupeReportCheckTier2(e, score, dedupeSharedConditions(*proposed, e.rule), jsonOut)
			osExit(1)
		}
	}
	fmt.Println(dedupePrettyPrint(*proposed))
	return nil
}

func dedupeFirstNonAmbient(parsed []dedupeRule) *dedupeRule {
	for i := range parsed {
		if !parsed[i].ambient {
			return &parsed[i]
		}
	}
	return nil
}

func dedupeReportCheckTier1(e dedupeRuleWithSource, jsonOut bool) {
	if jsonOut {
		b, _ := json.Marshal(map[string]any{
			"tier": 1, "duplicate_of": e.rule.id, "file": e.file, "similarity": 1.0,
		})
		fmt.Println(string(b))
		return
	}
	fmt.Fprintf(os.Stderr, "DUPLICATE (Tier 1): identical logic to rule %q in %s\n", e.rule.id, e.file)
}

func dedupeReportCheckTier2(e dedupeRuleWithSource, score float64, shared []string, jsonOut bool) {
	if jsonOut {
		if shared == nil {
			shared = []string{}
		}
		b, _ := json.Marshal(map[string]any{
			"tier": 2, "duplicate_of": e.rule.id, "file": e.file,
			"similarity": score, "shared": shared,
		})
		fmt.Println(string(b))
		return
	}
	fmt.Fprintf(os.Stderr, "NEAR-DUPLICATE (Tier 2, Jaccard %.2f): overlaps with %q in %s\n",
		score, e.rule.id, e.file)
	if len(shared) > 0 {
		fmt.Fprintf(os.Stderr, "  Shared conditions: %s\n", strings.Join(shared, ", "))
	}
}

func dedupePrettyPrint(r dedupeRule) string {
	lines := make([]string, 0, len(r.groups)+6)
	lines = append(lines, fmt.Sprintf("rule %s {", r.id))
	lines = append(lines, fmt.Sprintf("  priority %d", r.priority))
	lines = append(lines, "  severity warning")
	lines = append(lines, fmt.Sprintf("  LOG %s", r.target))
	for i, g := range r.groups {
		prefix := "IF"
		if i > 0 {
			prefix = "OR"
		}
		conds := make([]string, 0, len(g))
		for _, c := range g {
			neg := ""
			if c.negate {
				neg = "NOT "
			}
			conds = append(conds, fmt.Sprintf("%s %s%s %q", c.field, neg, c.operator, c.value))
		}
		lines = append(lines, fmt.Sprintf("  %s %s", prefix, strings.Join(conds, " AND ")))
	}
	lines = append(lines, fmt.Sprintf("  MESSAGE %q", r.message))
	lines = append(lines, "}")
	return strings.Join(lines, "\n")
}

func dedupeRunSearch(query string, jsonOut bool) error {
	corpus := dedupeLoadCorpus()
	if len(corpus) == 0 {
		if jsonOut {
			b, _ := json.Marshal(map[string]any{"query": query, "results": []any{}})
			fmt.Println(string(b))
		} else {
			fmt.Println("No rules found.")
		}
		return nil
	}
	rules := make([]dedupeRule, len(corpus))
	fileOf := map[string]string{}
	for i, e := range corpus {
		rules[i] = e.rule
		fileOf[e.rule.id] = e.file
	}
	idx := dedupeBuildTfIdf(rules)

	results := dedupeSearchIndex(idx, query, 10)

	if jsonOut {
		out := make([]map[string]any, 0, len(results))
		for _, r := range results {
			out = append(out, map[string]any{
				"id": r.id, "score": dedupeRound4(r.score), "file": fileOf[r.id],
			})
		}
		b, _ := json.Marshal(map[string]any{"query": query, "results": out})
		fmt.Println(string(b))
		return nil
	}

	if len(results) == 0 {
		fmt.Printf("No rules matched %q\n", query)
		return nil
	}
	fmt.Printf("\nRule Search: %q\n\n", query)
	fmt.Println("Score  | Tech   | Rule ID                         | File")
	fmt.Println("-------|--------|----------------------------------|-----------------------------------")
	for _, r := range results {
		score := padLeft(fmt.Sprintf("%.3f", r.score), 5)
		tech := padRight(dedupeExtractTechnology(fileOf[r.id]), 6)
		id := padRight(r.id, 32)
		fmt.Printf("%s | %s | %s | %s\n", score, tech, id, fileOf[r.id])
	}
	return nil
}

type dedupeSearchResult struct {
	id    string
	score float64
}

func dedupeSearchIndex(idx dedupeTfIdf, query string, topN int) []dedupeSearchResult {
	qTokens := dedupeTokenize(query)
	if len(qTokens) == 0 {
		return nil
	}
	queryVec := make([]float64, len(idx.vocab))
	for i, term := range idx.vocab {
		count := 0
		for _, t := range qTokens {
			if t == term {
				count++
			}
		}
		queryVec[i] = float64(count) / float64(len(qTokens))
	}
	var results []dedupeSearchResult
	for id, vec := range idx.vectors {
		score := dedupeCosine(queryVec, vec)
		if score > 0 {
			results = append(results, dedupeSearchResult{id: id, score: score})
		}
	}
	sort.Slice(results, func(i, j int) bool { return results[i].score > results[j].score })
	if len(results) > topN {
		results = results[:topN]
	}
	return results
}

func dedupePairKey(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + "\x00" + b
}

func dedupeRound4(f float64) float64 {
	return math.Round(f*10000) / 10000
}

func dedupeCountFiles(corpus []dedupeRuleWithSource) int {
	seen := map[string]bool{}
	for _, e := range corpus {
		seen[e.file] = true
	}
	return len(seen)
}

func dedupeExtractTechnology(filePath string) string {
	base := strings.TrimSuffix(filepath.Base(filePath), ".rules")
	u := strings.IndexByte(base, '_')
	if u < 1 {
		return "other"
	}
	return base[:u]
}

func dedupeTechBreakdown(corpus []dedupeRuleWithSource) string {
	counts := map[string]int{}
	var order []string
	for _, e := range corpus {
		tech := dedupeExtractTechnology(e.file)
		if counts[tech] == 0 {
			order = append(order, tech)
		}
		counts[tech]++
	}
	sort.SliceStable(order, func(i, j int) bool { return counts[order[i]] > counts[order[j]] })
	parts := make([]string, 0, len(order))
	for _, tech := range order {
		parts = append(parts, fmt.Sprintf("%s(%d)", tech, counts[tech]))
	}
	return strings.Join(parts, ", ")
}

func padLeft(s string, width int) string {
	if len(s) >= width {
		return s
	}
	return strings.Repeat(" ", width-len(s)) + s
}
