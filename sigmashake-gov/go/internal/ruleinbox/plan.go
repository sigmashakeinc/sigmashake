package ruleinbox

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
)

var targetNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}\.rules$`)

var targetHeaderRE = regexp.MustCompile(`^#\s*ssg-target:\s*(\S+)\s*$`)

const stagedMarker = "staged-pending-operator-placement"

type span struct {
	id     string
	lo, hi int
}

type parsedFile struct {
	path    string
	lines   []string
	rules   []rules.ParsedRule
	spans   []span
	err     error
	catFile string
}

func parseText(path, text string) *parsedFile {
	pf := &parsedFile{path: path, lines: strings.Split(text, "\n")}
	prs, err := rules.ParseRulesText(text, path)
	if err != nil {
		pf.err = err
		return pf
	}
	pf.rules = prs
	prevEnd := -1
	for _, pr := range prs {
		lo, hi := pr.StartLine-1, pr.EndLine-1
		if lo < 0 || hi < lo || hi >= len(pf.lines) || lo <= prevEnd {
			pf.err = fmt.Errorf("cannot locate the block of rule %q", pr.ID)
			return pf
		}
		for lo-1 > prevEnd && isBlockComment(pf.lines[lo-1]) {
			lo--
		}
		pf.spans = append(pf.spans, span{id: pr.ID, lo: lo, hi: hi})
		prevEnd = hi
	}
	return pf
}

func isBlockComment(line string) bool {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "#") {
		return false
	}
	if targetHeaderRE.MatchString(t) {
		return false
	}
	body := strings.TrimSpace(strings.TrimPrefix(t, "#"))
	if strings.HasPrefix(body, "version ") || body == "version" {
		return false
	}
	if strings.HasPrefix(body, stagedMarker) {
		return false
	}
	return true
}

func (pf *parsedFile) blockText(s span) string {
	return strings.Join(pf.lines[s.lo:s.hi+1], "\n")
}

func (pf *parsedFile) spanFor(id string) (span, bool) {
	for _, s := range pf.spans {
		if s.id == id {
			return s, true
		}
	}
	return span{}, false
}

func normalize(text string) string {
	var out []string
	for _, ln := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(ln); t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n")
}

func summaryOf(lines []string) string {
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if !strings.HasPrefix(t, "#") || !isBlockComment(t) {
			continue
		}
		s := strings.TrimSpace(strings.TrimLeft(t, "# \t"))
		if s == "" {
			continue
		}
		return cutRunes(secretmask.Mask(s), maxSummary)
	}
	return ""
}

func shaHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func planSha(stagedSha, target string, blocks []Block) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n", stagedSha, target)
	for _, b := range blocks {
		fmt.Fprintf(h, "%s\x00%s\x00%d\x00%s\x01", b.RuleID, b.Change, len(b.OldText), b.OldText)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func needsTargetPin(stagedSha string, candidates []string) string {
	return shaHex([]byte(stagedSha + "\n?\n" + strings.Join(candidates, "\n")))
}

func proposalID(path string, content []byte) string {
	sum := sha256.Sum256(append([]byte(path+"\n"), content...))
	return hex.EncodeToString(sum[:])[:16]
}

func targetNameFor(stagedPath string, pf *parsedFile) (string, error) {
	limit := len(pf.lines)
	if len(pf.rules) > 0 && pf.rules[0].StartLine-1 < limit {
		limit = pf.rules[0].StartLine - 1
	}
	name := ""
	for _, ln := range pf.lines[:limit] {
		if m := targetHeaderRE.FindStringSubmatch(strings.TrimSpace(ln)); m != nil {
			name = m[1]
			break
		}
	}
	if name == "" {
		base := filepath.Base(stagedPath)
		stem, _, _ := strings.Cut(base, ".")
		name = stem + ".rules"
	}
	if !targetNameRE.MatchString(name) || strings.Contains(name, "..") {
		return "", fmt.Errorf("target name %q is not a bare *.rules file name", name)
	}
	return name, nil
}

type planOpts struct {
	skip   map[string]bool
	target string
}

type planned struct {
	prop       Proposal
	newContent []byte
	content    []byte
	candidates []string
	prevText   []byte
	ruleIDs    []string
	bulkWhy    string
	staged     *parsedFile
	exists     bool
	hidden     bool
}

func buildPlan(cfg Config, scope *scopeIndex, path string, content []byte, mtimeMs int64) planned {
	return buildPlanOpts(cfg, scope, path, content, mtimeMs, planOpts{})
}

func buildPlanOpts(cfg Config, scope *scopeIndex, path string, content []byte, mtimeMs int64, opts planOpts) planned {
	p := planInner(cfg, scope, path, content, mtimeMs, opts)
	if p.prop.Status == StatusNeedsTarget && len(p.candidates) > 0 {
		p.prop.PlanSHA = needsTargetPin(p.prop.SHA, p.candidates)
		p.prop.TargetCandidates = make([]string, len(p.candidates))
		for i, c := range p.candidates {
			p.prop.TargetCandidates[i] = relTo(cfg.ProjectRoot, c)
		}
	}
	return p
}

func planInner(cfg Config, scope *scopeIndex, path string, content []byte, mtimeMs int64, opts planOpts) planned {
	p := planned{bulkWhy: "the proposal is not pending", content: content}
	p.prop = Proposal{
		ID:        proposalID(path, content),
		SHA:       shaHex(content),
		Source:    path,
		CreatedAt: mtimeMs,
		Blocks:    []Block{},
	}
	staged := parseText(path, string(content))
	p.staged = staged
	p.prop.Summary = summaryOf(staged.lines)
	p.prop.header = headerOf(staged.lines)
	if p.checkStaged(staged) {
		return p
	}
	p.prop.Preview = previewOf(p.prop.Summary, staged)
	name, nerr := targetNameFor(path, staged)
	if nerr != nil {
		p.fail(StatusInvalid, nerr.Error())
		return p
	}
	if len(opts.skip) > 0 && !p.dropRules(path, staged, opts.skip) {
		return p
	}
	staged = p.staged
	target, ok := p.chooseTarget(cfg, scope, staged, name, opts)
	if !ok {
		return p
	}

	tgt, ok := p.readTarget(scope, target)
	if !ok {
		return p
	}

	differs := p.addBlocks(staged, tgt)
	p.prop.PlanSHA = planSha(p.prop.SHA, target, p.prop.Blocks)
	if !differs {
		p.prop.Status = StatusApplied
		return p
	}
	p.finishPending(scope, staged, tgt, p.content)
	return p
}

func (p *planned) chooseTarget(cfg Config, scope *scopeIndex, staged *parsedFile, name string, opts planOpts) (string, bool) {
	target := opts.target
	if target == "" {
		var ok bool
		if target, ok = p.pickTarget(cfg, scope, name); !ok {
			p.setCandidates(scope, staged, scope.byName[nameKey(name)])
			return "", false
		}
	}
	p.prop.Target = target
	staged.catFile = target
	p.prop.TargetRel = relTo(cfg.ProjectRoot, target)
	if opts.target == "" && p.checkIDElsewhere(cfg, scope, staged, target) {
		return "", false
	}
	return target, true
}

func (p *planned) dropRules(path string, staged *parsedFile, skip map[string]bool) bool {
	drop := make([]bool, len(staged.lines))
	for _, s := range staged.spans {
		if skip[s.id] {
			for i := s.lo; i <= s.hi; i++ {
				drop[i] = true
			}
		}
	}
	var keep []string
	for i, ln := range staged.lines {
		if !drop[i] {
			keep = append(keep, ln)
		}
	}
	text := strings.Join(keep, "\n")
	reduced := parseText(path, text)
	if reduced.err != nil || len(reduced.rules) == 0 {
		p.fail(StatusSuperseded, "a newer proposal replaces every rule of this file")
		return false
	}
	p.content, p.staged = []byte(text), reduced
	p.ruleIDs = p.ruleIDs[:0]
	for _, pr := range reduced.rules {
		p.ruleIDs = append(p.ruleIDs, pr.ID)
	}
	return true
}

func (p *planned) setCandidates(scope *scopeIndex, staged *parsedFile, base []string) {
	if len(base) == 0 {
		for _, pr := range staged.rules {
			base = append(base, scope.idFiles[pr.ID]...)
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, f := range base {
		if seen[f] {
			continue
		}
		seen[f] = true
		if holdsAllHeldIDs(scope, staged, f) {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	p.candidates = out
}

func holdsAllHeldIDs(scope *scopeIndex, staged *parsedFile, f string) bool {
	for _, pr := range staged.rules {
		if holders := scope.idFiles[pr.ID]; len(holders) > 0 && !containsStr(holders, f) {
			return false
		}
	}
	return true
}

func (p *planned) fail(status, msg string) {
	p.prop.Status = status
	p.prop.Error = msg
}

func (p *planned) checkStaged(staged *parsedFile) bool {
	if staged.err != nil {
		p.fail(StatusInvalid, "parse error: "+staged.err.Error())
		return true
	}
	if len(staged.rules) == 0 {
		p.fail(StatusInvalid, "no rule block found")
		return true
	}
	seen := map[string]bool{}
	for _, pr := range staged.rules {
		if seen[pr.ID] {
			p.fail(StatusInvalid, fmt.Sprintf("duplicate rule id %q in the staged file", pr.ID))
			return true
		}
		seen[pr.ID] = true
		p.ruleIDs = append(p.ruleIDs, pr.ID)
	}
	return false
}

func (p *planned) pickTarget(cfg Config, scope *scopeIndex, name string) (string, bool) {
	target := filepath.Join(cfg.RulesDir, name)
	switch matches := scope.byName[nameKey(name)]; len(matches) {
	case 0:
	case 1:
		target = matches[0]
	default:
		p.fail(StatusNeedsTarget, fmt.Sprintf(
			"target name %s matches %d files (%s). Keep one of them", name, len(matches), strings.Join(matches, ", ")))
		return "", false
	}
	return target, true
}

func (p *planned) checkIDElsewhere(cfg Config, scope *scopeIndex, staged *parsedFile, target string) bool {
	for _, id := range p.ruleIDs {
		for _, other := range scope.idFiles[id] {
			if other != target {
				p.resolveElsewhere(cfg, scope, staged, id, other)
				return true
			}
		}
	}
	return false
}

func (p *planned) resolveElsewhere(cfg Config, scope *scopeIndex, staged *parsedFile, id, other string) {
	if holder, ok := appliedElsewhere(scope, staged); ok {
		if holder != "" {
			p.prop.Target = holder
			p.prop.TargetRel = relTo(cfg.ProjectRoot, holder)
		}
		p.prop.Status = StatusApplied
		return
	}
	p.prop.TargetHint = relTo(cfg.ProjectRoot, other)
	p.setCandidates(scope, staged, nil)
	p.fail(StatusNeedsTarget, fmt.Sprintf(
		"rule id %q already exists in %s. Name that file as the target: "+
			"add the line \"# ssg-target: %s\" before the first rule",
		id, other, filepath.Base(other)))
}

func (p *planned) readTarget(scope *scopeIndex, target string) (*parsedFile, bool) {
	var tgt *parsedFile
	if fi, err := os.Lstat(target); err == nil {
		if !fi.Mode().IsRegular() {
			p.fail(StatusInvalid, "target "+target+" is not a regular file")
			return nil, false
		}
		tgt = scope.parsed[target]
		if tgt == nil {
			p.fail(StatusInvalid, "target "+target+" cannot be read")
			return nil, false
		}
		if tgt.err != nil {
			p.fail(StatusInvalid, "target "+target+" does not parse: "+tgt.err.Error())
			return nil, false
		}
		p.exists = true
		p.prevText = []byte(strings.Join(tgt.lines, "\n"))
	}
	return tgt, true
}

func (p *planned) addBlocks(staged, tgt *parsedFile) bool {
	differs := false
	for _, s := range staged.spans {
		b := Block{RuleID: s.id, Change: "add", NewText: staged.blockText(s)}
		if tgt != nil {
			if old, ok := tgt.spanFor(s.id); ok {
				b.Change = "replace"
				b.OldText = tgt.blockText(old)
			}
		}
		if blockChanged(b) {
			differs = true
		}
		p.prop.Blocks = append(p.prop.Blocks, b)
	}
	return differs
}

func (p *planned) finishPending(scope *scopeIndex, staged, tgt *parsedFile, content []byte) {
	p.prop.Status = StatusPending
	p.prop.Kind = kindOf(p.prop.Blocks)
	p.bulkWhy = bulkWhyOf(staged, tgt, scope.floor)
	if tgt == nil {
		p.newContent = content
	} else {
		p.newContent = mergeBlocks(tgt, staged)
	}
}

func appliedElsewhere(scope *scopeIndex, staged *parsedFile) (string, bool) {
	return holdersOf(scope, staged, ruleLines)
}

func holdersOf(scope *scopeIndex, staged *parsedFile, key func(string) string) (string, bool) {
	holders := map[string]bool{}
	for _, s := range staged.spans {
		want := key(staged.blockText(s))
		found := false
		for _, f := range scope.idFiles[s.id] {
			pf := scope.parsed[f]
			if old, ok := pf.spanFor(s.id); ok && key(pf.blockText(old)) == want {
				found = true
				holders[f] = true
			}
		}
		if !found {
			return "", false
		}
	}
	if len(holders) == 1 {
		for f := range holders {
			return f, true
		}
	}
	return "", true
}

func mergeBlocks(tgt, staged *parsedFile) []byte {
	type repl struct {
		s    span
		text string
	}
	var repls []repl
	var appended []string
	for _, s := range staged.spans {
		text := staged.blockText(s)
		if old, ok := tgt.spanFor(s.id); ok {
			repls = append(repls, repl{old, text})
		} else {
			appended = append(appended, text)
		}
	}
	sort.Slice(repls, func(i, j int) bool { return repls[i].s.lo > repls[j].s.lo })
	lines := append([]string(nil), tgt.lines...)
	for _, r := range repls {
		next := append([]string(nil), lines[:r.s.lo]...)
		next = append(next, strings.Split(r.text, "\n")...)
		next = append(next, lines[r.s.hi+1:]...)
		lines = next
	}
	out := strings.Join(lines, "\n")
	if len(appended) > 0 {
		out = strings.TrimRight(out, "\n")
		if out != "" {
			out += "\n\n"
		}
		out += strings.Join(appended, "\n\n")
	}
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return []byte(out)
}

func relTo(root, path string) string {
	if root == "" {
		return path
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	return filepath.ToSlash(rel)
}
