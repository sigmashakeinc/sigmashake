package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

var selfProtRuleIDs = []string{
	"ssg_self_preservation_cli",
	"ssg_self_preservation_state",
	"ssg_self_preservation_desktop",
}

const selfProtRulesDSL = `rule ssg_self_preservation_cli {
  enabled true
  priority 96
  severity error
  CATEGORY destructive-ops
  TAGS self-preservation, attack.t1562, attack.ta0005
  DENY execution
  IF command CONTAINS "ssg uninstall"
  OR command REGEX "(npm|pnpm|yarn|bun|brew) +(uninstall|remove|rm|unlink) +.*sigmashake"
  OR command REGEX "(npm|pnpm|yarn|bun) +(uninstall|remove|rm|un) +.*@sigmashake/ssg"
  MESSAGE "BLOCKED: removing the SigmaShake (ssg) CLI disables governance on this machine. Self-protection is ON. A human can uninstall from a real terminal; to let the agent do it, turn self-protection off (dashboard shield button) or run 'ssg rule disable ssg_self_preservation_cli'."
}

rule ssg_self_preservation_state {
  enabled true
  priority 96
  severity error
  CATEGORY destructive-ops
  TAGS self-preservation, attack.t1485, attack.ta0040
  DENY execution
  IF command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]+[^;&|<>'\"\\\\$` + "`" + `\\(\\n]*([<>'\"\\\\$` + "`" + `\\(][\\s\\S]*)?[.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]"
  OR command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]+[^;&|<>'\"\\\\$` + "`" + `\\(\\n]*([<>'\"\\\\$` + "`" + `\\(][\\s\\S]*)?([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./-]|$)"
  OR command CONTAINS "&>" AND command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]+[\\s\\S]*[.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]"
  OR command CONTAINS "&>" AND command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]+[\\s\\S]*([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./-]|$)"
  OR command REGEX "(^|[^a-zA-Z])find[ \\t]+[^;&|<>'\"\\\\$` + "`" + `\\(\\n]*([<>'\"\\\\$` + "`" + `\\(][\\s\\S]*)?([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]|([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./-]|$))[^;&|<>'\"\\\\$` + "`" + `\\(\\n]*([<>'\"\\\\$` + "`" + `\\(][\\s\\S]*)?(-delete|-(exec|ok)(dir)?[ \\t]([^;&|]*[^a-zA-Z])?(rm|unlink|rmdir|shred)['\"]?[ \\t])"
  OR command REGEX "([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE][^;&]*|([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./|-][^;&]*)?)[|][ \\t]*xargs([^;&|]*[^a-zA-Z])?(rm|unlink|rmdir|shred)([^a-zA-Z0-9_.-]|$)"
  OR command REGEX "(^|[^a-zA-Z])(cd|pushd)[ \\t]+[^;&|]*[.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE][/.'\"]*(rules)?[/.'\"]*[ \\t]*([0-9]*[<>][^;|\\n]*)?[;&|\\n]([\\s\\S]*[^a-zA-Z])?([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]"
  OR command REGEX "(^|[^a-zA-Z])([rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE])[ \\t]+[^&|\\n]*([\\\\]|;[ \\t]*[\"]?[^ \\t;&|\\n\"]*)([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]|[sS][sS][gG][.][eE][xX][eE])"
  OR command REGEX "(^|[^a-zA-Z])([dD][eE][lL][ \\t]|[eE][rR][aA][sS][eE][ \\t]|[rR][mM][dD][iI][rR][ \\t]+([^&|\\n]*[ \\t,;=])?(/[qQ])?/[sS][ \\t,;=/])[^&|\\n]*([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]|[sS][sS][gG][.][eE][xX][eE])"
  MESSAGE "BLOCKED: deleting the ssg binary or the ~/.sigmashake state dir disables governance and destroys keys and the audit log. Self-protection is ON. Turn it off from the dashboard shield button if this is intentional."
}

rule ssg_self_preservation_desktop {
  enabled true
  priority 96
  severity error
  CATEGORY destructive-ops
  TAGS self-preservation, attack.t1562
  DENY execution
  IF command REGEX "(brew +(uninstall|remove)|apt(-get)? +(remove|purge)|dpkg +-r|flatpak +uninstall) +.*sigmashake"
  OR command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM]) +.*[sS]igma[sS]hake.*[.]([aA]pp|AppImage|[eE][xX][eE])"
  MESSAGE "BLOCKED: removing the SigmaShake Desktop app takes the governance UI and supervisor offline. Self-protection is ON. Turn it off from the dashboard shield button if this is intentional."
}
`

type selfProtState struct {
	Present   bool
	Enabled   bool
	RuleCount int
}

func selfProtFilePath(rulesDir string) string {
	return filepath.Join(rulesDir, sleepModeSelfPreservationFilename)
}

type selfProtRuleEntry struct {
	Name    string
	Enabled bool
}

func selfProtParseRules(filePath string) []selfProtRuleEntry {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil
	}
	return selfProtParseRulesContent(string(data))
}

var selfProtExceptionOpenRe = lazyRe(`^EXCEPTION\s+[a-zA-Z0-9_-]+\s*\{$`)

func selfProtIsNestedOpen(trimmed string) bool {
	return trimmed == "{" || selfProtExceptionOpenRe().MatchString(trimmed)
}

func selfProtIsBlank(r rune) bool {
	return unicode.IsSpace(r) || r == 0xFEFF
}

func selfProtTrimLine(line string) string {
	return strings.TrimFunc(line, selfProtIsBlank)
}

func selfProtParseRulesContent(content string) []selfProtRuleEntry {
	var result []selfProtRuleEntry
	lines := strings.Split(content, "\n")
	currentRule := ""
	currentEnabled := true
	depth := 0
	for _, raw := range lines {
		trimmed := selfProtTrimLine(raw)
		if m := rulesRuleOpenName().FindStringSubmatch(trimmed); m != nil {
			currentRule = m[1]
			currentEnabled = true
			depth = 1
			continue
		}
		if currentRule != "" && selfProtIsNestedOpen(trimmed) {
			depth++
			continue
		}
		if currentRule != "" && trimmed == "}" {
			depth--
			if depth > 0 {
				continue
			}
			result = append(result, selfProtRuleEntry{Name: currentRule, Enabled: currentEnabled})
			currentRule = ""
			currentEnabled = true
			continue
		}
		if currentRule != "" && strings.HasPrefix(trimmed, "enabled") {
			currentEnabled = !strings.Contains(trimmed, "false")
		}
	}
	return result
}

func selfProtReadState(rulesDir string) selfProtState {
	file := selfProtFilePath(rulesDir)
	if _, err := os.Stat(file); err != nil {
		return selfProtState{Present: false, Enabled: false, RuleCount: 0}
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return selfProtState{Present: true, Enabled: false, RuleCount: 0}
	}
	entries := selfProtParseRulesContent(string(data))
	allEnabled := len(entries) > 0 &&
		!selfProtContentHasUnclosedBlock(string(data)) &&
		selfProtParses(string(data))
	for _, ru := range entries {
		if !ru.Enabled {
			allEnabled = false
			break
		}
	}
	return selfProtState{
		Present:   true,
		Enabled:   allEnabled,
		RuleCount: len(entries),
	}
}

func selfProtParses(content string) bool {
	if selfProtHasParserDivergentBlank(content) {
		return false
	}
	_, err := rules.ParseRulesText(content, sleepModeSelfPreservationFilename)
	return err == nil
}

func selfProtHasParserDivergentBlank(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		if selfProtLeadingDivergent(line) || selfProtTrailingDivergent(line) {
			return true
		}
	}
	return false
}

func selfProtLeadingDivergent(line string) bool {
	for _, r := range line {
		if r == 0xFEFF || r == 0x85 {
			return true
		}
		if !selfProtIsBlank(r) {
			break
		}
	}
	return false
}

func selfProtTrailingDivergent(line string) bool {
	for rest := line; rest != ""; {
		r, size := utf8.DecodeLastRuneInString(rest)
		if r == 0xFEFF || r == 0x85 {
			return true
		}
		if !selfProtIsBlank(r) {
			break
		}
		rest = rest[:len(rest)-size]
	}
	return false
}

func selfProtSetEnabled(content, ruleName string, enabled bool) string {
	eol := selfProtLineEnding(content)
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")

	enabledWord := "false"
	if enabled {
		enabledWord = "true"
	}

	ed := selfProtEnabledEditor{word: enabledWord, out: make([]string, 0, len(lines)+1)}
	for _, line := range lines {
		ed.feed(line, ruleName)
	}

	return strings.Join(ed.out, eol)
}

func selfProtLineEnding(content string) string {
	if strings.Contains(content, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

type selfProtEnabledEditor struct {
	word         string
	out          []string
	inTargetRule bool
	foundEnabled bool
	braceDepth   int
}

func (ed *selfProtEnabledEditor) feed(line, ruleName string) {
	trimmed := selfProtTrimLine(line)
	if ed.inTargetRule {
		ed.feedInRule(line, trimmed)
		return
	}
	if m := rulesRuleOpenName().FindStringSubmatch(trimmed); m != nil && m[1] == ruleName {
		ed.inTargetRule = true
		ed.foundEnabled = false
		ed.braceDepth = 1
	}
	ed.out = append(ed.out, line)
}

func (ed *selfProtEnabledEditor) feedInRule(line, trimmed string) {
	if selfProtIsNestedOpen(trimmed) {
		ed.braceDepth++
	}
	if trimmed == "}" {
		ed.braceDepth--
		if ed.braceDepth == 0 {
			if !ed.foundEnabled {
				ed.out = append(ed.out, "  enabled "+ed.word)
			}
			ed.inTargetRule = false
			ed.out = append(ed.out, line)
			return
		}
	}
	if strings.HasPrefix(trimmed, "enabled ") {
		ed.foundEnabled = true
		ed.out = append(ed.out, selfProtReplaceEnabled(line, ed.word))
		return
	}
	ed.out = append(ed.out, line)
}

func selfProtReplaceEnabled(line, word string) string {
	idx := strings.Index(line, "enabled")
	if idx < 0 {
		return line
	}
	prefix := line[:idx]
	rest := line[idx+len("enabled"):]
	j := 0
	for j < len(rest) && (rest[j] == ' ' || rest[j] == '\t') {
		j++
	}
	ws := rest[:j]
	rest = rest[j:]
	switch {
	case strings.HasPrefix(rest, "true"):
		rest = rest[len("true"):]
	case strings.HasPrefix(rest, "false"):
		rest = rest[len("false"):]
	}
	if ws == "" {
		ws = " "
	}
	return prefix + "enabled" + ws + word + rest
}

type selfProtBlock struct {
	Start int
	End   int
}

type selfProtOpenBlock struct {
	Name  string
	Start int
}

func selfProtIsRuleLine(trimmed string) bool {
	if !strings.HasPrefix(trimmed, "rule") {
		return false
	}
	r, size := utf8.DecodeRuneInString(trimmed[len("rule"):])
	if size == 0 {
		return false
	}
	return selfProtIsBlank(r)
}

func selfProtScanBlocks(lines []string) (map[string]selfProtBlock, []selfProtOpenBlock) {
	sc := selfProtBlockScanner{blocks: map[string]selfProtBlock{}}
	for i, line := range lines {
		sc.feed(i, selfProtTrimLine(line))
	}
	if sc.open {
		sc.unclosed = append(sc.unclosed, selfProtOpenBlock{Name: sc.name, Start: sc.start})
	}
	return sc.blocks, sc.unclosed
}

type selfProtBlockScanner struct {
	blocks   map[string]selfProtBlock
	unclosed []selfProtOpenBlock
	open     bool
	name     string
	start    int
	depth    int
}

func (sc *selfProtBlockScanner) feed(i int, trimmed string) {
	if selfProtIsRuleLine(trimmed) {
		sc.startRule(i, trimmed)
		return
	}
	if !sc.open {
		return
	}
	if selfProtIsNestedOpen(trimmed) {
		sc.depth++
	}
	if trimmed == "}" {
		sc.depth--
		if sc.depth == 0 {
			sc.blocks[sc.name] = selfProtBlock{Start: sc.start, End: i}
			sc.open = false
		}
	}
}

func (sc *selfProtBlockScanner) startRule(i int, trimmed string) {
	if sc.open {
		sc.unclosed = append(sc.unclosed, selfProtOpenBlock{Name: sc.name, Start: sc.start})
		sc.open = false
	}
	if m := rulesRuleOpenName().FindStringSubmatch(trimmed); m != nil {
		sc.open = true
		sc.name = m[1]
		sc.start = i
		sc.depth = 1
	}
}

func selfProtFindBlocks(lines []string) map[string]selfProtBlock {
	blocks, _ := selfProtScanBlocks(lines)
	return blocks
}

func selfProtContentHasUnclosedBlock(content string) bool {
	return selfProtHasUnclosedBlock(strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n"))
}

func selfProtUnclosedEnd(lines []string, start int) int {
	end := len(lines)
	for j := start + 1; j < len(lines); j++ {
		if selfProtIsRuleLine(selfProtTrimLine(lines[j])) {
			end = j
			break
		}
	}
	for end-1 > start {
		t := selfProtTrimLine(lines[end-1])
		if t != "" && !strings.HasPrefix(t, "#") {
			break
		}
		end--
	}
	return end
}

func selfProtRepairUnclosed(content string) string {
	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	_, unclosed := selfProtScanBlocks(lines)
	if len(unclosed) == 0 {
		return content
	}
	canonLines := strings.Split(selfProtRulesDSL, "\n")
	canonBlocks := selfProtFindBlocks(canonLines)
	managed := map[string]bool{}
	for _, id := range selfProtRuleIDs {
		managed[id] = true
	}
	changed := false
	for i := len(unclosed) - 1; i >= 0; i-- {
		ob := unclosed[i]
		cb, ok := canonBlocks[ob.Name]
		if !ok || !managed[ob.Name] {
			continue
		}
		end := selfProtUnclosedEnd(lines, ob.Start)
		next := make([]string, 0, len(lines))
		next = append(next, lines[:ob.Start]...)
		next = append(next, canonLines[cb.Start:cb.End+1]...)
		if end < len(lines) && selfProtIsRuleLine(selfProtTrimLine(lines[end])) {
			next = append(next, "")
		}
		next = append(next, lines[end:]...)
		lines = next
		changed = true
	}
	if !changed {
		return content
	}
	return strings.Join(lines, eol)
}

func selfProtBlockText(lines []string, b selfProtBlock) string {
	kept := make([]string, 0, b.End-b.Start+1)
	for _, line := range lines[b.Start : b.End+1] {
		if strings.HasPrefix(selfProtTrimLine(line), "enabled ") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

func selfProtUpgradeManaged(content string) string {
	content = selfProtRepairUnclosed(content)
	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	canonLines := strings.Split(selfProtRulesDSL, "\n")
	canonBlocks := selfProtFindBlocks(canonLines)
	fileBlocks := selfProtFindBlocks(lines)

	for i := len(selfProtRuleIDs) - 1; i >= 0; i-- {
		id := selfProtRuleIDs[i]
		fb, inFile := fileBlocks[id]
		cb, inCanon := canonBlocks[id]
		if !inFile || !inCanon {
			continue
		}
		if selfProtBlockText(lines, fb) == selfProtBlockText(canonLines, cb) {
			continue
		}
		next := make([]string, 0, len(lines))
		next = append(next, lines[:fb.Start]...)
		next = append(next, canonLines[cb.Start:cb.End+1]...)
		next = append(next, lines[fb.End+1:]...)
		lines = next
		fileBlocks = selfProtFindBlocks(lines)
	}
	return strings.Join(lines, eol)
}

func selfProtHasUnclosedBlock(lines []string) bool {
	_, unclosed := selfProtScanBlocks(lines)
	return len(unclosed) > 0
}

func selfProtAddMissingManaged(content string) string {
	eol := selfProtLineEnding(content)
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if selfProtHasUnclosedBlock(lines) {
		return content
	}
	canonLines := strings.Split(selfProtRulesDSL, "\n")
	missing := selfProtMissingBlocks(selfProtFindBlocks(lines), selfProtFindBlocks(canonLines))
	if len(missing) == 0 {
		return content
	}
	for len(lines) > 0 && selfProtTrimLine(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	for _, cb := range missing {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, canonLines[cb.Start:cb.End+1]...)
	}
	lines = append(lines, "")
	return strings.Join(lines, eol)
}

func selfProtMissingBlocks(have, canonBlocks map[string]selfProtBlock) []selfProtBlock {
	var missing []selfProtBlock
	for _, id := range selfProtRuleIDs {
		if _, ok := have[id]; ok {
			continue
		}
		if cb, ok := canonBlocks[id]; ok {
			missing = append(missing, cb)
		}
	}
	return missing
}

func selfProtWriteAtomic(file string, content []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(file), ".self-preservation-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write(content); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Chmod(mode); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, file); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

var errSelfProtUnclosedBlock = errors.New(
	"self-preservation.rules has a rule block with no closing brace that is not a managed rule; fix or remove that block by hand")

var errSelfProtUnparseable = errors.New(
	"self-preservation.rules would not load in the rules parser after the repair; fix or remove the broken text by hand")

func selfProtWrite(rulesDir string, enabled bool) (selfProtState, error) {
	file := selfProtFilePath(rulesDir)

	info, statErr := os.Stat(file)
	if statErr != nil {
		return selfProtWriteAbsent(rulesDir, file, enabled)
	}

	data, err := os.ReadFile(file)
	if err != nil {
		return selfProtState{}, err
	}
	content, err := selfProtWriteContent(string(data), enabled)
	if err != nil {
		return selfProtState{}, err
	}
	if content != string(data) {
		if err := selfProtWriteAtomic(file, []byte(content), info.Mode().Perm()); err != nil {
			return selfProtState{}, err
		}
	}
	return selfProtReadState(rulesDir), nil
}

func selfProtWriteAbsent(rulesDir, file string, enabled bool) (selfProtState, error) {
	if !enabled {
		return selfProtState{Present: false, Enabled: false, RuleCount: 0}, nil
	}
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		return selfProtState{}, err
	}
	if err := os.WriteFile(file, []byte(selfProtRulesDSL), 0o644); err != nil {
		return selfProtState{}, err
	}
	return selfProtReadState(rulesDir), nil
}

func selfProtWriteContent(data string, enabled bool) (string, error) {
	content := selfProtUpgradeManaged(data)
	if enabled {
		content = selfProtAddMissingManaged(content)
		if selfProtContentHasUnclosedBlock(content) {
			return "", errSelfProtUnclosedBlock
		}
	}
	for _, ru := range selfProtParseRulesContent(content) {
		content = selfProtSetEnabled(content, ru.Name, enabled)
	}
	if enabled && !selfProtParses(content) {
		return "", errSelfProtUnparseable
	}
	return content, nil
}

func selfProtResponse(st selfProtState) map[string]any {
	return map[string]any{
		"present":   st.Present,
		"enabled":   st.Enabled,
		"ruleCount": st.RuleCount,
		"ids":       selfProtRuleIDs,
	}
}

func (r *Router) registerSelfProtection() {
	r.mux.HandleFunc("GET /api/json/self-protection", r.handleGetSelfProtection)
	r.mux.HandleFunc("POST /api/json/self-protection", r.handlePostSelfProtection)
}

func (r *Router) handleGetSelfProtection(w http.ResponseWriter, _ *http.Request) {
	st := selfProtReadState(r.rulesDir())
	writeJSON(w, http.StatusOK, selfProtResponse(st))
}

func (r *Router) handlePostSelfProtection(w http.ResponseWriter, req *http.Request) {
	enabled, ok := selfProtReadEnabledBody(w, req)
	if !ok {
		return
	}

	if !enabled && !rulesAllowHumanTamperToggle(req) {
		writeError(w, http.StatusForbidden,
			"DENY: agents cannot disable self-protection. A human must use the dashboard shield from a real browser session.")
		return
	}

	rulesDir := r.rulesDir()
	st, err := selfProtWrite(rulesDir, enabled)
	if err != nil {
		writeError(w, http.StatusInternalServerError,
			"Failed to persist self-protection: "+err.Error())
		return
	}

	if st.Present && r.db != nil {
		if enabled {
			sleepModeSyncSelfPreservation(req.Context(), r.db, rulesDir)
		} else {
			selfProtDisableRows(req.Context(), r)
		}
	}

	r.hub.Broadcast("rules-changed", nil)

	resp := selfProtResponse(st)
	resp["ok"] = true
	writeJSON(w, http.StatusOK, resp)
}

func selfProtReadEnabledBody(w http.ResponseWriter, req *http.Request) (bool, bool) {
	var raw map[string]json.RawMessage
	if err := readJSONBody(req, &raw); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return false, false
	}
	enabledRaw, ok := raw["enabled"]
	if !ok {
		writeError(w, http.StatusBadRequest, "enabled must be a boolean")
		return false, false
	}
	enabledTok := strings.TrimSpace(string(enabledRaw))
	if enabledTok != "true" && enabledTok != "false" {
		writeError(w, http.StatusBadRequest, "enabled must be a boolean")
		return false, false
	}
	var enabled bool
	if err := json.Unmarshal(enabledRaw, &enabled); err != nil {
		writeError(w, http.StatusBadRequest, "enabled must be a boolean")
		return false, false
	}
	return enabled, true
}

const selfProtSealedKernelSource = "ssg:sealed-kernel"

func selfProtDisableRows(ctx context.Context, r *Router) {
	if r.db == nil {
		return
	}
	sqlDB := r.db.SQLDB()
	if sqlDB == nil {
		return
	}
	filePath := selfProtFilePath(r.rulesDir())
	for _, id := range selfProtRuleIDs {
		var current sql.NullString
		if err := sqlDB.QueryRowContext(ctx, `SELECT source_file FROM rules WHERE id = ?`, id).Scan(&current); err != nil {
			continue
		}
		switch {
		case !current.Valid:
			_, _ = sqlDB.ExecContext(ctx,
				`UPDATE rules SET enabled = 0 WHERE id = ? AND source_file IS NULL`, id)
		case current.String == selfProtSealedKernelSource || sleepModeSamePath(current.String, filePath):
			_, _ = sqlDB.ExecContext(ctx,
				`UPDATE rules SET enabled = 0 WHERE id = ? AND source_file = ?`, id, current.String)
		}
	}
}
