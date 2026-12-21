package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type TlibTestKindId = string

const (
	TlibKindUnit          TlibTestKindId = "unit"
	TlibKindIntegration   TlibTestKindId = "integration"
	TlibKindComponent     TlibTestKindId = "component"
	TlibKindE2e           TlibTestKindId = "e2e"
	TlibKindRegression    TlibTestKindId = "regression"
	TlibKindApi           TlibTestKindId = "api"
	TlibKindLoad          TlibTestKindId = "load"
	TlibKindStress        TlibTestKindId = "stress"
	TlibKindSpike         TlibTestKindId = "spike"
	TlibKindSoak          TlibTestKindId = "soak"
	TlibKindScalability   TlibTestKindId = "scalability"
	TlibKindChaos         TlibTestKindId = "chaos"
	TlibKindFailover      TlibTestKindId = "failover"
	TlibKindDr            TlibTestKindId = "dr"
	TlibKindConfiguration TlibTestKindId = "configuration"
	TlibKindOnboarding    TlibTestKindId = "onboarding"
	TlibKindSast          TlibTestKindId = "sast"
	TlibKindDast          TlibTestKindId = "dast"
	TlibKindPen           TlibTestKindId = "pen"
	TlibKindDependencies  TlibTestKindId = "dependencies"
)

type TlibTestRunner = string

const (
	TlibRunnerBun        TlibTestRunner = "bun"
	TlibRunnerVitest     TlibTestRunner = "vitest"
	TlibRunnerPlaywright TlibTestRunner = "playwright"
	TlibRunnerUnknown    TlibTestRunner = "unknown"
	TlibRunnerAggregate  TlibTestRunner = "aggregate"
)

type TlibTestCaseStatus = string

const (
	TlibStatusPassed  TlibTestCaseStatus = "passed"
	TlibStatusFailed  TlibTestCaseStatus = "failed"
	TlibStatusSkipped TlibTestCaseStatus = "skipped"
	TlibStatusTodo    TlibTestCaseStatus = "todo"
)

type TlibTestCaseGranularity = string

const (
	TlibGranularityTest TlibTestCaseGranularity = "test"
	TlibGranularityFile TlibTestCaseGranularity = "file"
)

type TlibTestCaseResult struct {
	Name           string   `json:"name"`
	Status         string   `json:"status"`
	DurationMs     *float64 `json:"durationMs"`
	File           *string  `json:"file"`
	SubCount       *int     `json:"subCount,omitempty"`
	FailureMessage string   `json:"failureMessage,omitempty"`
}

type TlibTestRunSummary struct {
	Total      int      `json:"total"`
	Passed     int      `json:"passed"`
	Failed     int      `json:"failed"`
	Skipped    int      `json:"skipped"`
	Todo       int      `json:"todo"`
	DurationMs *float64 `json:"durationMs"`
	FileCount  *int     `json:"fileCount"`
}

type TlibTestRunReport struct { //goperf:ignore GP001 wire key order
	Slug            string               `json:"slug"`
	Kind            TlibTestKindId       `json:"kind"`
	Script          string               `json:"script"`
	Broad           bool                 `json:"broad"`
	GeneratedAt     int64                `json:"generatedAt"`
	ExitCode        int                  `json:"exitCode"`
	Ok              bool                 `json:"ok"`
	Runner          TlibTestRunner       `json:"runner"`
	CaseGranularity string               `json:"caseGranularity"`
	Summary         TlibTestRunSummary   `json:"summary"`
	Cases           []TlibTestCaseResult `json:"cases"`
	CasesTruncated  bool                 `json:"casesTruncated"`
	OutputTail      []string             `json:"outputTail"`
	HostOs          string               `json:"hostOs,omitempty"`
	HostId          string               `json:"hostId,omitempty"`
}

type TlibParsedTestOutput struct {
	Runner          TlibTestRunner
	CaseGranularity TlibTestCaseGranularity
	Summary         TlibTestRunSummary
	Cases           []TlibTestCaseResult
	CasesTruncated  bool
	OutputTail      []string
	Errors          int
	OwnFailed       *int
}

const tlibMaxCases = 1500
const tlibMaxTail = 60
const tlibMaxFailLines = 24
const tlibMaxFailLineLen = 240

var (
	tlibAnsiRe         = lazyRe(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	tlibStreamPrefixRe = lazyRe(`^\[(?:stdout|stderr)\]\s?`)

	tlibGlyphLineRe = lazyRe(`^(?:([✓✔✗✘×❯»↓⏭✎])|\((pass|fail|skip|todo)\))\s+(.+)$`)

	tlibVitestFileRe = lazyRe(`^([✓✗×❯↓])\s+(\S.*?)\s+\((\d+)\s+tests?\b([^)]*)\)\s*([\d.]+\s*m?s)?\s*$`)

	tlibBunFileHeaderRe = lazyRe(`^(\S+\.(?:test|spec)\.(?:[cm]?[jt]sx?)):$`)

	tlibBunRanRe = lazyRe(`^Ran\s+(\d+)\s+tests?\s+across\s+(\d+)\s+files?\.?(?:\s*\[([\d.]+)\s*(ms|s)\])?`)

	tlibBunCountRe = lazyRe(`^(\d+)\s+(pass|fail|skip|todo)(?:ed)?\b`)

	tlibBracketDurationRe = lazyRe(`\[([\d.]+)\s*(ms|s|µs|us|ns)\]\s*$`)

	tlibAggregateLegRe = lazyRe(`^ONBOARD_QA_LEG\s+(\S+)\s+verdict=(pass|fail)\s+skipped=(\d+)\s+passed=(\d+)\s+failed=(\d+)\s+todo=(\d+)\s*$`)

	tlibPlaywrightHeaderRe = lazyRe(`^Running\s+(\d+)\s+tests?\s+using`)

	tlibPlaywrightSummaryRe = lazyRe(`^(\d+)\s+(passed|failed|flaky|skipped|interrupted)\b(?:.*\(([\d.]+)\s*(ms|s|m)\))?`)

	tlibVitestTestsRe  = lazyRe(`^Tests\s+(.+)$`)
	tlibVitestSegRe    = lazyRe(`(\d+)\s+(passed|failed|skipped|todo)`)
	tlibVitestTotalRe  = lazyRe(`\((\d+)\)\s*$`)
	tlibVitestFilesRe  = lazyRe(`^Test Files\s+(.+)$`)
	tlibVitestDurRe    = lazyRe(`^Duration\s+([\d.]+)\s*(ms|s)`)
	tlibVitestDurTokRe = lazyRe(`([\d.]+)\s*(ms|s)?`)

	tlibPwRowRe  = lazyRe(`^\d+\s+(?:\[[^\]]+\]\s+)?(?:›\s+)?(.+)$`)
	tlibPwFileRe = lazyRe(`(?i)([^\s›]+\.(?:spec|test)\.[a-z]+)(?::\d+:\d+)?`)

	tlibVitestExtraFailRe = lazyRe(`(?i)\bfail`)
	tlibVitestExtraSkipRe = lazyRe(`(?i)\bskip`)
	tlibVitestExtraPassRe = lazyRe(`(?i)\bpass`)
)

type TlibParser struct {
	runner  TlibTestRunner
	cases   []TlibTestCaseResult
	trunc   bool
	tail    []string
	bunFile string

	unhandledErrors, bunErrors int
	failRowFiles               map[string]bool

	bunPass     *int
	bunFail     *int
	bunSkip     *int
	bunTodo     *int
	bunRanTotal *int
	bunRanFiles *int
	bunRanMs    *float64

	vitestTotal       *int
	vitestPass        int
	vitestFail        int
	vitestSkip        int
	vitestTodo        int
	vitestFileCount   *int
	vitestDurMs       *float64
	vitestFilesFailed *int

	pwPass  int
	pwFail  int
	pwSkip  int
	pwFlaky int
	pwDurMs *float64

	aggPass, aggFail, aggSkip, aggTodo, aggLegs int

	captureFor   *TlibTestCaseResult
	captureLines []string
}

func TlibNewParser() *TlibParser {
	return &TlibParser{runner: TlibRunnerUnknown}
}

func TlibFeedParser(p *TlibParser, rawLine string) {
	clean := tlibStripLine(rawLine)
	tlibPushTail(p, clean)
	line := strings.TrimSpace(clean)
	if len(line) == 0 {
		return
	}

	tlibCountRunLevelErrors(p, line)

	line, captured := tlibCaptureFailureLine(p, line)
	if captured {
		return
	}

	tlibDetectRunnerBanner(p, line)

	if tlibTryRunnerLine(p, line) {
		return
	}
	if m := tlibBunFileHeaderRe().FindStringSubmatch(line); m != nil {
		p.bunFile = m[1]
		return
	}
	tlibTryGlyphLine(p, line)
}

func tlibTryRunnerLine(p *TlibParser, line string) bool {
	if (p.runner == TlibRunnerUnknown || p.runner == TlibRunnerAggregate) && tlibTryAggregateLine(p, line) {
		return true
	}

	return tlibTryVitestFileLine(p, line) || tlibTryVitestSummary(p, line) ||
		tlibTryBunSummary(p, line) || tlibTryPlaywrightSummary(p, line)
}

func tlibCaptureFailureLine(p *TlibParser, line string) (string, bool) {
	if p.captureFor == nil {
		return line, false
	}
	if tlibIsStructuralLine(line) {
		tlibFlushCapture(p)
		return line, false
	}
	if len(p.captureLines) < tlibMaxFailLines {
		if len([]rune(line)) > tlibMaxFailLineLen {
			line = string([]rune(line)[:tlibMaxFailLineLen]) + "…"
		}
		p.captureLines = append(p.captureLines, line)
	}
	return line, true
}

func tlibDetectRunnerBanner(p *TlibParser, line string) {
	if p.runner != TlibRunnerUnknown {
		return
	}
	if strings.HasPrefix(line, "bun test v") {
		p.runner = TlibRunnerBun
	} else if tlibRunRe().MatchString(line) {
		p.runner = TlibRunnerVitest
	} else if tlibPlaywrightHeaderRe().MatchString(line) {
		p.runner = TlibRunnerPlaywright
	}
}

func TlibFinishParser(p *TlibParser) TlibParsedTestOutput {
	tlibFlushCapture(p)
	granularity := TlibGranularityTest
	if p.runner == TlibRunnerVitest || p.runner == TlibRunnerAggregate {
		granularity = TlibGranularityFile
	}
	summary := tlibBuildSummary(p)
	cases := p.cases
	if cases == nil {
		cases = []TlibTestCaseResult{}
	}
	tail := make([]string, len(p.tail))
	copy(tail, p.tail)
	return TlibParsedTestOutput{
		Runner:          p.runner,
		CaseGranularity: granularity,
		Summary:         summary,
		Cases:           cases,
		CasesTruncated:  p.trunc,
		OutputTail:      tail,
		Errors:          max(p.unhandledErrors, p.bunErrors) + tlibUnattributedFailRows(p),
		OwnFailed:       tlibOwnFailed(p),
	}
}

func tlibCountRunLevelErrors(p *TlibParser, line string) {
	if tlibBunUnhandledErrorRe().MatchString(line) || tlibVitestUnhandledErrorRe().MatchString(line) {
		p.unhandledErrors++
	}
	for _, re := range []func() *regexp.Regexp{tlibBunErrorCountRe, tlibVitestErrorCountRe, tlibPlaywrightErrorCountRe} {
		if m := re().FindStringSubmatch(line); m != nil {
			p.bunErrors = max(p.bunErrors, tlibParseIntSafe(m[1]))
			break
		}
	}
	if m := tlibVitestFailRowRe().FindStringSubmatch(line); m != nil {
		if p.failRowFiles == nil {
			p.failRowFiles = map[string]bool{}
		}
		p.failRowFiles[tlibVitestFailRowFile(m[1])] = true
	}
}

func tlibUnattributedFailRows(p *TlibParser) int {
	if p.runner != TlibRunnerVitest {
		return 0
	}
	failed := map[string]bool{}
	for _, c := range p.cases {
		if c.Status == "failed" && c.File != nil {
			failed[tlibVitestFailRowFile(*c.File)] = true
		}
	}
	n := 0
	for f := range p.failRowFiles {
		if !failed[f] {
			n++
		}
	}
	return n
}

func tlibOwnFailed(p *TlibParser) *int {
	if p.runner == TlibRunnerBun && tlibHasBunCounts(p) {
		n := tlibDerefInt(p.bunFail)
		return &n
	}
	if p.runner == TlibRunnerVitest && p.vitestTotal != nil {
		return p.vitestFilesFailed
	}
	return nil
}

func tlibFailedCount(text string) int {
	if m := tlibVitestFilesFailedRe().FindStringSubmatch(text); m != nil {
		return tlibParseIntSafe(m[1])
	}
	return 0
}

func tlibVitestFailRowFile(text string) string {
	head, _, _ := strings.Cut(text, " > ")
	head = tlibFailRowBracketRe().ReplaceAllString(head, "")
	return strings.Join(strings.Fields(head), " ")
}

func tlibStripLine(raw string) string {
	s := tlibAnsiRe().ReplaceAllString(raw, "")
	return tlibStreamPrefixRe().ReplaceAllString(s, "")
}

func tlibPushTail(p *TlibParser, line string) {
	p.tail = append(p.tail, line)
	if len(p.tail) > tlibMaxTail {
		p.tail = p.tail[1:]
	}
}

func tlibAddCase(p *TlibParser, c TlibTestCaseResult) {
	if len(p.cases) < tlibMaxCases {
		p.cases = append(p.cases, c)
		return
	}
	p.trunc = true
	if c.Status == TlibStatusFailed {
		for i, x := range p.cases {
			if x.Status != TlibStatusFailed {
				p.cases = append(p.cases[:i], p.cases[i+1:]...)
				p.cases = append(p.cases, c)
				return
			}
		}
	}
}

func tlibFlushCapture(p *TlibParser) {
	if p.captureFor != nil && len(p.captureLines) > 0 {
		msg := strings.TrimSpace(strings.Join(p.captureLines, "\n"))
		if msg != "" {
			p.captureFor.FailureMessage = msg
		}
	}
	p.captureFor = nil
	p.captureLines = nil
}

var tlibBunErrorCountRe = lazyRe(`^(\d+)\s+errors?$`)
var tlibBunUnhandledErrorRe = lazyRe(`(?i)^#\s*Unhandled error\b`)
var tlibVitestErrorCountRe = lazyRe(`^Errors\s+(\d+)\s+errors?\b`)
var tlibVitestUnhandledErrorRe = lazyRe(`^⎯+\s*Unhandled Errors?\b`)
var tlibPlaywrightErrorCountRe = lazyRe(`^(\d+)\s+errors?\s+(?:was|were)\s+not\s+a\s+part\s+of\s+any\s+test\b`)
var tlibVitestFailRowRe = lazyRe(`^FAIL\s+(\S.*)$`)
var tlibFailRowBracketRe = lazyRe(`\s+\[[^\]]*\]\s*$`)
var tlibVitestFilesFailedRe = lazyRe(`(\d+)\s+failed\b`)
var tlibRunRe = lazyRe(`^RUN\s+v\d`)
var tlibTestsSummaryRe = lazyRe(`^Tests\s+`)
var tlibTestFilesSummaryRe = lazyRe(`^Test Files\s+`)
var tlibDurationLineRe = lazyRe(`^Duration\s+[\d.]`)

func tlibIsStructuralLine(line string) bool {
	if strings.HasPrefix(line, "bun test v") {
		return true
	}
	for _, re := range tlibStructuralRes {
		if re().MatchString(line) {
			return true
		}
	}
	return false
}

var tlibStructuralRes = [...]func() *regexp.Regexp{
	tlibGlyphLineRe,
	tlibVitestFileRe,
	tlibBunFileHeaderRe,
	tlibBunRanRe,
	tlibBunCountRe,
	tlibAggregateLegRe,
	tlibPlaywrightSummaryRe,
	tlibPlaywrightHeaderRe,
	tlibRunRe,
	tlibTestsSummaryRe,
	tlibTestFilesSummaryRe,
	tlibDurationLineRe,
}

func tlibToMs(valueStr, unit string) float64 {
	n := tlibParseFloat(valueStr)
	if math.IsInf(n, 0) || math.IsNaN(n) {
		return 0
	}
	switch unit {
	case "s":
		return n * 1000
	case "m":
		return n * 60_000
	case "µs", "us":
		return n / 1000
	case "ns":
		return n / 1_000_000
	default:
		return n
	}
}

func tlibParseFloat(s string) float64 {
	if s == "" {
		return 0
	}
	i := 0
	neg := false
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		neg = s[i] == '-'
		i++
	}
	intPart, fracPart, fracDiv, started := tlibScanDigits(s[i:])
	if !started {
		return 0
	}
	v := float64(intPart)
	if fracDiv > 1 {
		v += float64(fracPart) / fracDiv
	}
	if neg {
		v = -v
	}
	return v
}

func tlibScanDigits(s string) (intPart, fracPart int64, fracDiv float64, started bool) {
	fracDiv = 1
	inFrac := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			started = true
			if !inFrac {
				intPart = intPart*10 + int64(c-'0')
			} else {
				fracPart = fracPart*10 + int64(c-'0')
				fracDiv *= 10
			}
		} else if c == '.' && !inFrac {
			inFrac = true
		} else {
			break
		}
	}
	return intPart, fracPart, fracDiv, started
}

var tlibPassGlyphs = map[rune]bool{'✓': true, '✔': true}
var tlibFailGlyphs = map[rune]bool{'✗': true, '✘': true, '×': true, '❯': true}
var tlibSkipGlyphs = map[rune]bool{'»': true, '↓': true, '⏭': true}
var tlibTodoGlyphs = map[rune]bool{'✎': true}

func tlibGlyphStatus(glyph string) (TlibTestCaseStatus, bool) {
	r := []rune(glyph)
	if len(r) == 0 {
		return "", false
	}
	ch := r[0]
	if tlibPassGlyphs[ch] {
		return TlibStatusPassed, true
	}
	if tlibFailGlyphs[ch] {
		return TlibStatusFailed, true
	}
	if tlibSkipGlyphs[ch] {
		return TlibStatusSkipped, true
	}
	if tlibTodoGlyphs[ch] {
		return TlibStatusTodo, true
	}
	return "", false
}

func tlibWordStatus(word string) TlibTestCaseStatus {
	switch word {
	case "fail":
		return TlibStatusFailed
	case "skip":
		return TlibStatusSkipped
	case "todo":
		return TlibStatusTodo
	default:
		return TlibStatusPassed
	}
}

func tlibTryVitestFileLine(p *TlibParser, line string) bool {
	m := tlibVitestFileRe().FindStringSubmatch(line)
	if m == nil {
		return false
	}
	if p.runner == TlibRunnerAggregate {
		return true
	}
	p.runner = TlibRunnerVitest
	namePart := m[2]
	countStr := m[3]

	status := tlibVitestRowStatus(m[1], m[4])
	durMs := tlibVitestRowDuration(m[5])

	count := tlibParseIntSafe(countStr)
	fileField := strings.SplitN(namePart, " > ", 2)[0]
	c := TlibTestCaseResult{
		Name:       namePart,
		Status:     status,
		DurationMs: durMs,
		File:       &fileField,
		SubCount:   &count,
	}
	tlibAddCase(p, c)
	return true
}

func tlibVitestRowStatus(glyph, extra string) TlibTestCaseStatus {
	status := TlibStatusPassed
	if s, ok := tlibGlyphStatus(glyph); ok {
		status = s
	}
	if tlibVitestExtraFailRe().MatchString(extra) {
		status = TlibStatusFailed
	} else if status != TlibStatusFailed &&
		tlibVitestExtraSkipRe().MatchString(extra) &&
		!tlibVitestExtraPassRe().MatchString(extra) {
		status = TlibStatusSkipped
	}
	return status
}

func tlibVitestRowDuration(durTok string) *float64 {
	if durTok == "" {
		return nil
	}
	dm := tlibVitestDurTokRe().FindStringSubmatch(durTok)
	if dm == nil {
		return nil
	}
	unit := dm[2]
	if unit == "" {
		unit = "ms"
	}
	v := tlibToMs(dm[1], unit)
	return &v
}

func tlibTryGlyphLine(p *TlibParser, line string) bool {
	m := tlibGlyphLineRe().FindStringSubmatch(line)
	if m == nil {
		return false
	}
	if p.runner == TlibRunnerVitest {
		return true
	}
	status := tlibGlyphLineStatus(m)
	rest := strings.TrimSpace(m[3])
	durMs, rest := tlibGlyphLineDuration(p, rest)
	var file *string
	if p.bunFile != "" {
		f := p.bunFile
		file = &f
	}
	name, file := tlibGlyphLineName(p, rest, file)
	c := TlibTestCaseResult{
		Name:       name,
		Status:     status,
		DurationMs: durMs,
		File:       file,
	}
	tlibAddCase(p, c)
	if status == TlibStatusFailed {
		p.captureFor = &p.cases[len(p.cases)-1]
	} else {
		p.captureFor = nil
	}
	return true
}

func tlibGlyphLineStatus(m []string) TlibTestCaseStatus {
	if m[1] == "" {
		return tlibWordStatus(m[2])
	}
	if s, ok := tlibGlyphStatus(m[1]); ok {
		return s
	}
	return TlibStatusPassed
}

func tlibGlyphLineDuration(p *TlibParser, rest string) (*float64, string) {
	dm := tlibBracketDurationRe().FindStringSubmatchIndex(rest)
	if dm == nil {
		return nil, rest
	}
	subM := tlibBracketDurationRe().FindStringSubmatch(rest)
	v := tlibToMs(subM[1], subM[2])
	rest = strings.TrimSpace(rest[:dm[0]])
	if p.runner == TlibRunnerUnknown {
		p.runner = TlibRunnerBun
	}
	return &v, rest
}

func tlibGlyphLineName(p *TlibParser, rest string, file *string) (string, *string) {
	name := rest
	if p.runner == TlibRunnerPlaywright {
		if pw := tlibPwRowRe().FindStringSubmatch(rest); pw != nil {
			name = strings.TrimSpace(pw[1])
			if fTok := tlibPwFileRe().FindStringSubmatch(name); fTok != nil {
				f := fTok[1]
				file = &f
			}
		}
	}
	return name, file
}

func tlibTryBunSummary(p *TlibParser, line string) bool {
	return tlibTryBunRanLine(p, line) || tlibTryBunCountLine(p, line)
}

func tlibTryBunRanLine(p *TlibParser, line string) bool {
	ran := tlibBunRanRe().FindStringSubmatch(line)
	if ran == nil {
		return false
	}
	if p.runner == TlibRunnerUnknown {
		p.runner = TlibRunnerBun
	}
	t := tlibParseIntSafe(ran[1])
	files := tlibParseIntSafe(ran[2])
	p.bunRanTotal = &t
	p.bunRanFiles = &files
	if ran[3] != "" {
		unit := ran[4]
		if unit == "" {
			unit = "ms"
		}
		v := tlibToMs(ran[3], unit)
		p.bunRanMs = &v
	}
	return true
}

func tlibTryBunCountLine(p *TlibParser, line string) bool {
	cnt := tlibBunCountRe().FindStringSubmatch(line)
	if cnt == nil || (p.runner != TlibRunnerBun && p.runner != TlibRunnerUnknown) {
		return false
	}
	n := tlibParseIntSafe(cnt[1])
	switch cnt[2] {
	case "pass":
		p.bunPass = &n
	case "fail":
		p.bunFail = &n
	case "skip":
		p.bunSkip = &n
	case "todo":
		p.bunTodo = &n
	}
	if p.runner == TlibRunnerUnknown {
		p.runner = TlibRunnerBun
	}
	return true
}

func tlibTryVitestSummary(p *TlibParser, line string) bool {
	if p.runner == TlibRunnerAggregate &&
		(tlibVitestTestsRe().MatchString(line) || tlibVitestFilesRe().MatchString(line)) {
		return true
	}
	return tlibTryVitestTestsLine(p, line) || tlibTryVitestFilesLine(p, line) || tlibTryVitestDurLine(p, line)
}

func tlibTryVitestTestsLine(p *TlibParser, line string) bool {
	tests := tlibVitestTestsRe().FindStringSubmatch(line)
	if tests == nil {
		return false
	}
	p.runner = TlibRunnerVitest
	rest := tests[1]
	for _, seg := range tlibVitestSegRe().FindAllStringSubmatch(rest, -1) {
		n := tlibParseIntSafe(seg[1])
		switch seg[2] {
		case "passed":
			p.vitestPass = n
		case "failed":
			p.vitestFail = n
		case "skipped":
			p.vitestSkip = n
		case "todo":
			p.vitestTodo = n
		}
	}
	if total := tlibVitestTotalRe().FindStringSubmatch(rest); total != nil {
		t := tlibParseIntSafe(total[1])
		p.vitestTotal = &t
	}
	return true
}

func tlibTryVitestFilesLine(p *TlibParser, line string) bool {
	files := tlibVitestFilesRe().FindStringSubmatch(line)
	if files == nil {
		return false
	}
	p.runner = TlibRunnerVitest
	if total := tlibVitestTotalRe().FindStringSubmatch(files[1]); total != nil {
		t := tlibParseIntSafe(total[1])
		p.vitestFileCount = &t
	}
	failed := tlibFailedCount(files[1])
	p.vitestFilesFailed = &failed
	return true
}

func tlibTryVitestDurLine(p *TlibParser, line string) bool {
	dur := tlibVitestDurRe().FindStringSubmatch(line)
	if dur == nil || p.runner != TlibRunnerVitest {
		return false
	}
	v := tlibToMs(dur[1], dur[2])
	p.vitestDurMs = &v
	return true
}

func tlibTryPlaywrightSummary(p *TlibParser, line string) bool {
	if p.runner != TlibRunnerPlaywright {
		return false
	}
	m := tlibPlaywrightSummaryRe().FindStringSubmatch(line)
	if m == nil {
		return false
	}
	n := tlibParseIntSafe(m[1])
	switch m[2] {
	case "passed":
		p.pwPass = n
	case "failed", "interrupted":
		p.pwFail += n
	case "skipped":
		p.pwSkip = n
	case "flaky":
		p.pwFlaky = n
	}
	if m[3] != "" {
		unit := m[4]
		if unit == "" {
			unit = "ms"
		}
		v := tlibToMs(m[3], unit)
		p.pwDurMs = &v
	}
	return true
}

func tlibTryAggregateLine(p *TlibParser, line string) bool {
	m := tlibAggregateLegRe().FindStringSubmatch(line)
	if m == nil {
		return false
	}
	p.runner = TlibRunnerAggregate
	skipped := tlibParseIntSafe(m[3])
	passed := tlibParseIntSafe(m[4])
	failed := tlibParseIntSafe(m[5])
	todo := tlibParseIntSafe(m[6])
	status := TlibStatusFailed
	if m[2] == "pass" {
		status = TlibStatusPassed
		if passed < 1 {
			status = TlibStatusSkipped
		}
	}
	if m[2] == "fail" && failed == 0 {
		failed = 1
	}
	p.aggLegs++
	p.aggPass += passed
	p.aggSkip += skipped
	p.aggTodo += todo
	p.aggFail += failed
	tlibAddCase(p, TlibTestCaseResult{Name: "onboarding " + m[1] + " leg", Status: status})
	return true
}

func tlibBuildSummary(p *TlibParser) TlibTestRunSummary {
	fromCases := tlibTallyCases(p)
	if p.runner == TlibRunnerAggregate {
		return tlibSummaryAggregate(p)
	}
	if p.runner == TlibRunnerBun && tlibHasBunCounts(p) {
		return tlibSummaryBun(p, fromCases)
	}
	if p.runner == TlibRunnerVitest && p.vitestTotal != nil {
		return tlibSummaryVitest(p, fromCases)
	}
	if p.runner == TlibRunnerPlaywright && tlibHasPlaywrightCounts(p) {
		return tlibSummaryPlaywright(p, fromCases)
	}
	return fromCases
}

func tlibSummaryAggregate(p *TlibParser) TlibTestRunSummary {
	legs := p.aggLegs
	return TlibTestRunSummary{
		Total:     p.aggPass + p.aggFail + p.aggSkip + p.aggTodo,
		Passed:    p.aggPass,
		Failed:    p.aggFail,
		Skipped:   p.aggSkip,
		Todo:      p.aggTodo,
		FileCount: &legs,
	}
}

func tlibSummaryBun(p *TlibParser, fromCases TlibTestRunSummary) TlibTestRunSummary {
	passed := tlibDerefInt(p.bunPass)
	failed := tlibDerefInt(p.bunFail)
	skipped := tlibDerefInt(p.bunSkip)
	todo := tlibDerefInt(p.bunTodo)
	total := tlibDerefInt(p.bunRanTotal)
	if total == 0 {
		total = passed + failed + skipped + todo
	}
	fc := fromCases.FileCount
	if p.bunRanFiles != nil {
		fc = p.bunRanFiles
	}
	return TlibTestRunSummary{
		Total:      total,
		Passed:     passed,
		Failed:     failed,
		Skipped:    skipped,
		Todo:       todo,
		DurationMs: p.bunRanMs,
		FileCount:  fc,
	}
}

func tlibSummaryVitest(p *TlibParser, fromCases TlibTestRunSummary) TlibTestRunSummary {
	fc := fromCases.FileCount
	if p.vitestFileCount != nil {
		fc = p.vitestFileCount
	}
	return TlibTestRunSummary{
		Total:      *p.vitestTotal,
		Passed:     p.vitestPass,
		Failed:     p.vitestFail,
		Skipped:    p.vitestSkip,
		Todo:       p.vitestTodo,
		DurationMs: p.vitestDurMs,
		FileCount:  fc,
	}
}

func tlibSummaryPlaywright(p *TlibParser, fromCases TlibTestRunSummary) TlibTestRunSummary {
	return TlibTestRunSummary{
		Total:      p.pwPass + p.pwFail + p.pwSkip + p.pwFlaky,
		Passed:     p.pwPass,
		Failed:     p.pwFail,
		Skipped:    p.pwSkip,
		Todo:       0,
		DurationMs: p.pwDurMs,
		FileCount:  fromCases.FileCount,
	}
}

func tlibHasBunCounts(p *TlibParser) bool {
	return p.bunPass != nil || p.bunFail != nil || p.bunRanTotal != nil
}

func tlibHasPlaywrightCounts(p *TlibParser) bool {
	return p.pwPass > 0 || p.pwFail > 0 || p.pwSkip > 0 || p.pwFlaky > 0
}

func tlibTallyCases(p *TlibParser) TlibTestRunSummary {
	var passed, failed, skipped, todo int
	var durSum float64
	sawDur := false
	files := map[string]bool{}
	for _, c := range p.cases {
		switch c.Status {
		case TlibStatusPassed:
			passed++
		case TlibStatusFailed:
			failed++
		case TlibStatusSkipped:
			skipped++
		default:
			todo++
		}
		if c.DurationMs != nil {
			durSum += *c.DurationMs
			sawDur = true
		}
		if c.File != nil && *c.File != "" {
			files[*c.File] = true
		}
	}
	var durMs *float64
	if sawDur {
		v := math.Round(durSum*100) / 100
		durMs = &v
	}
	var fileCount *int
	if len(files) > 0 {
		fc := len(files)
		fileCount = &fc
	}
	return TlibTestRunSummary{
		Total:      passed + failed + skipped + todo,
		Passed:     passed,
		Failed:     failed,
		Skipped:    skipped,
		Todo:       todo,
		DurationMs: durMs,
		FileCount:  fileCount,
	}
}

func tlibDerefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func tlibParseIntSafe(s string) int {
	if s == "" {
		return 0
	}
	v := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		v = v*10 + int(c-'0')
	}
	return v
}

var tlibKindToScripts = [][2]interface{}{
	{"unit", []string{"test:unit", "test", "vitest", "bun:test"}},
	{"integration", []string{"test:integration", "test:int", "test:cf", "test:miniflare", "integration", "test:db"}},
	{"component", []string{"test:component", "test:components", "test:smoke", "smoke", "test:component-tests"}},
	{"e2e", []string{"test:e2e", "e2e", "test:playwright", "playwright", "cypress", "test:cypress", "test:e2e-suite"}},
	{"regression", []string{"test:regression", "test:regress", "regression", "test:regression-suite"}},
	{"api", []string{"test:api", "test:contract", "test:openapi", "test:routes", "test:handlers", "contract", "test:rest"}},
	{"load", []string{"test:load", "bench:load", "load", "bench", "benchmark", "test:bench"}},
	{"stress", []string{"test:stress", "stress", "bench:stress"}},
	{"spike", []string{"test:spike", "spike", "bench:spike", "chaos:spike"}},
	{"soak", []string{"test:soak", "soak", "test:endurance", "bench:soak", "endurance"}},
	{"scalability", []string{"test:scale", "test:scalability", "bench:scale", "test:elastic"}},
	{"chaos", []string{"test:chaos", "chaos", "test:chaos-monkey", "failover:chaos"}},
	{"failover", []string{"test:failover", "failover", "test:ha", "ha"}},
	{"dr", []string{"test:dr", "test:disaster-recovery", "dr", "test:backup", "backup:verify"}},
	{"configuration", []string{"test:config", "test:configuration", "test:env", "test:wrangler", "test:mix-config"}},
	{"onboarding", []string{"test:e2e-onboarding", "e2e-onboarding", "test:onboarding", "onboarding", "test:startup", "startup", "test:first-run", "first-run"}},
	{"sast", []string{"test:sast", "lint:sec", "security:static", "lint:security", "audit:sast"}},
	{"dast", []string{"test:dast", "security:dynamic", "audit:dast", "test:probe"}},
	{"pen", []string{"test:pen", "test:pentest", "audit:pen"}},
	{"dependencies", []string{"test:audit", "audit", "audit:deps", "audit:cve", "npm:audit", "yarn:audit", "bun:audit"}},
}

var tlibScriptToKind map[string]TlibTestKindId

func init() {
	tlibScriptToKind = make(map[string]TlibTestKindId)
	for _, row := range tlibKindToScripts {
		kind := row[0].(string)
		scripts := row[1].([]string)
		for _, s := range scripts {
			if _, ok := tlibScriptToKind[s]; !ok {
				tlibScriptToKind[s] = kind
			}
		}
	}
}

func TlibTestKindFromScript(script string) TlibTestKindId {
	return tlibScriptToKind[script]
}

func TlibKindsCoveredByBroadTest(scriptNames []string) []TlibTestKindId {
	seen := map[TlibTestKindId]bool{TlibKindUnit: true}
	for _, name := range scriptNames {
		if name != "test" && !strings.HasPrefix(name, "test:") {
			continue
		}
		if k := TlibTestKindFromScript(name); k != "" {
			seen[k] = true
		}
	}
	out := make([]TlibTestKindId, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	return out
}

var tlibKindDirPatterns = map[TlibTestKindId][]string{
	"unit":          {"/unit/", "/unit.", "unit.test.", "unit.spec."},
	"integration":   {"/integration/", "/int/", "/miniflare/", "/cf/", "/db/"},
	"component":     {"/component/", "/components/", "/smoke/"},
	"e2e":           {"/e2e/", "/playwright/", "/cypress/"},
	"regression":    {"/regression/", "/regress/"},
	"api":           {"/api/", "/contract/", "/routes/", "/handlers/"},
	"load":          {"/load/", "/bench/", "/benchmark/"},
	"stress":        {"/stress/"},
	"spike":         {"/spike/"},
	"soak":          {"/soak/", "/endurance/"},
	"scalability":   {"/scalability/", "/scale/", "/elastic/"},
	"chaos":         {"/chaos/"},
	"failover":      {"/failover/", "/ha/"},
	"dr":            {"/dr/", "/disaster/", "/backup/"},
	"configuration": {"/configuration/", "/config/", "/env/", "/wrangler/"},
	"onboarding":    {"/onboarding/", "/e2e-onboarding/", "/startup/"},
	"sast":          {"/sast/"},
	"dast":          {"/dast/", "/probe/"},
	"pen":           {"/pen/", "/pentest/"},
	"dependencies":  {"/dependencies/", "/deps/", "/audit/", "/cve/"},
}

func TlibCaseBelongsToKind(file string, kind TlibTestKindId) bool {
	if file == "" {
		return false
	}
	patterns, ok := tlibKindDirPatterns[kind]
	if !ok {
		return false
	}
	normalised := strings.ReplaceAll(file, "\\", "/")
	for _, p := range patterns {
		if strings.Contains(normalised, p) {
			return true
		}
	}
	return false
}

func TlibCaseBelongsToAnyKind(file string) bool {
	if file == "" {
		return false
	}
	for kind := range tlibKindDirPatterns {
		if TlibCaseBelongsToKind(file, kind) {
			return true
		}
	}
	return false
}

func TlibFilterCasesToKind(cases []TlibTestCaseResult, kind TlibTestKindId) []TlibTestCaseResult {
	out := make([]TlibTestCaseResult, 0)
	for _, c := range cases {
		file := ""
		if c.File != nil {
			file = *c.File
		}
		if TlibCaseBelongsToKind(file, kind) {
			out = append(out, c)
		}
	}
	return out
}

func TlibSentinelFilenameForKind(kind TlibTestKindId) string {
	return ".last-test-result-" + kind
}

func TlibReportFilenameForKind(kind TlibTestKindId) string {
	return ".last-test-report-" + kind + ".json"
}

func TlibHistoryFilenameForKind(kind TlibTestKindId) string {
	return ".test-history-" + kind + ".jsonl"
}

var tlibAllKinds = func() []TlibTestKindId {
	seen := map[TlibTestKindId]bool{}
	out := make([]TlibTestKindId, 0, 20)
	for _, row := range tlibKindToScripts {
		k := row[0].(string)
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}()

func TlibAllKindSentinelFilenames() []TlibKindFilename {
	out := make([]TlibKindFilename, len(tlibAllKinds))
	for i, k := range tlibAllKinds {
		out[i] = TlibKindFilename{Kind: k, Filename: TlibSentinelFilenameForKind(k)}
	}
	return out
}

func TlibAllKindReportFilenames() []TlibKindFilename {
	out := make([]TlibKindFilename, len(tlibAllKinds))
	for i, k := range tlibAllKinds {
		out[i] = TlibKindFilename{Kind: k, Filename: TlibReportFilenameForKind(k)}
	}
	return out
}

func TlibAllKindHistoryFilenames() []TlibKindFilename {
	out := make([]TlibKindFilename, len(tlibAllKinds))
	for i, k := range tlibAllKinds {
		out[i] = TlibKindFilename{Kind: k, Filename: TlibHistoryFilenameForKind(k)}
	}
	return out
}

type TlibKindFilename struct {
	Kind     TlibTestKindId
	Filename string
}

type TlibTestHistoryEntry struct { //goperf:ignore GP001 wire key order
	At         int64    `json:"at"`
	Ok         bool     `json:"ok"`
	ExitCode   int      `json:"exitCode"`
	Script     string   `json:"script"`
	Broad      bool     `json:"broad"`
	Runner     string   `json:"runner"`
	Total      int      `json:"total"`
	Passed     int      `json:"passed"`
	Failed     int      `json:"failed"`
	Skipped    int      `json:"skipped"`
	Todo       int      `json:"todo"`
	DurationMs *float64 `json:"durationMs"`
}

const tlibMaxHistory = 150

func tlibIsHistoryEntry(v map[string]json.RawMessage) bool {
	for _, key := range [...]string{"at", "exitCode", "total", "passed", "failed", "skipped", "todo"} {
		var n json.Number
		if !tlibHistoryField(v, key, &n) {
			return false
		}
	}
	for _, key := range [...]string{"ok", "broad"} {
		var b bool
		if !tlibHistoryField(v, key, &b) {
			return false
		}
	}
	for _, key := range [...]string{"script", "runner"} {
		var s string
		if !tlibHistoryField(v, key, &s) {
			return false
		}
	}
	return tlibHistoryDurMs(v)
}

func tlibHistoryField(v map[string]json.RawMessage, key string, out any) bool {
	raw, ok := v[key]
	if !ok {
		return false
	}
	return json.Unmarshal(raw, out) == nil
}

func tlibHistoryDurMs(v map[string]json.RawMessage) bool {
	raw, ok := v["durationMs"]
	if !ok {
		return false
	}
	if string(raw) == "null" {
		return true
	}
	var f float64
	return json.Unmarshal(raw, &f) == nil
}

func TlibReadTestHistory(projectDir string, kind TlibTestKindId) []TlibTestHistoryEntry {
	out, _ := tlibReadHistory(projectDir, kind)
	return out
}

const tlibHistoryReadCap = 8 << 20

func tlibReadHistory(projectDir string, kind TlibTestKindId) ([]TlibTestHistoryEntry, error) {
	root, err := filepath.EvalSymlinks(projectDir)
	if err != nil {
		return nil, err
	}
	raw, err := safeReadUnderRoot(root, TlibHistoryFilenameForKind(kind), tlibHistoryReadCap)
	if err != nil {
		return nil, err
	}
	return tlibParseHistory(raw), nil
}

func tlibParseHistory(data []byte) []TlibTestHistoryEntry {
	var out []TlibTestHistoryEntry
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		trimmed := strings.TrimSpace(scanner.Text())
		if trimmed == "" {
			continue
		}
		var raw map[string]json.RawMessage
		if json.Unmarshal([]byte(trimmed), &raw) != nil {
			continue
		}
		if !tlibIsHistoryEntry(raw) {
			continue
		}
		var entry TlibTestHistoryEntry
		if json.Unmarshal([]byte(trimmed), &entry) == nil {
			out = append(out, entry)
		}
	}
	return out
}

func TlibAppendTestHistory(projectDir string, kind TlibTestKindId, entry TlibTestHistoryEntry) {
	func() {
		existing, err := tlibReadHistory(projectDir, kind)
		if errors.Is(err, errSafeSymlink) {
			wsrunWarnLeaf("append", TlibHistoryFilenameForKind(kind), err)
			return
		}
		next := append(existing, entry)
		if len(next) > tlibMaxHistory {
			next = next[len(next)-tlibMaxHistory:]
		}
		lines := make([]string, len(next))
		for i, e := range next {
			b, err := json.Marshal(e)
			if err != nil {
				return
			}
			lines[i] = string(b)
		}
		body := strings.Join(lines, "\n") + "\n"
		root, err := filepath.EvalSymlinks(projectDir)
		if err != nil {
			return
		}
		name := TlibHistoryFilenameForKind(kind)
		if err = safeWriteUnderRoot(root, name, []byte(body), 0o644); err != nil {
			wsrunWarnLeaf("append", name, err)
		}
	}()
}

type tlibKindSpec struct {
	id           string
	dirs         []string
	suffix       string
	elixirSuffix string
}

var tlibKindSpecs = []tlibKindSpec{
	{"unit", []string{"unit"}, "unit", "unit"},
	{"integration", []string{"integration"}, "integration", "integration"},
	{"component", []string{"component"}, "component", "component"},
	{"e2e", []string{"e2e"}, "e2e", "e2e"},
	{"regression", []string{"regression"}, "regression", "regression"},
	{"api", []string{"api"}, "api", "api"},
	{"load", []string{"load", "bench"}, "load", "load"},
	{"stress", []string{"stress"}, "stress", "stress"},
	{"spike", []string{"spike"}, "spike", "spike"},
	{"soak", []string{"soak"}, "soak", "soak"},
	{"scalability", []string{"scalability", "scale"}, "scalability", "scalability"},
	{"chaos", []string{"chaos"}, "chaos", "chaos"},
	{"failover", []string{"failover", "ha"}, "failover", "failover"},
	{"dr", []string{"dr", "disaster-recovery"}, "dr", "dr"},
	{"configuration", []string{"configuration", "config"}, "configuration", "configuration"},
	{"onboarding", []string{"onboarding", "e2e-onboarding", "startup"}, "onboarding", "onboarding"},
	{"sast", []string{"sast", "security/static"}, "sast", "sast"},
	{"dast", []string{"dast", "security/dynamic"}, "dast", "dast"},
	{"pen", []string{"pen", "pentest"}, "pen", "pen"},
	{"dependencies", []string{"dependencies", "audit"}, "dependencies", "dependencies"},
}

var tlibSkipDirs = map[string]bool{
	"node_modules": true,
	"_build":       true,
	"target":       true,
	".git":         true,
	"deps":         true,
	"priv":         true,
}

var tlibTestRoots = []string{"test", "tests", "__tests__"}

var tlibTestFileRe = lazyRe(`\.(test|spec)\.(ts|tsx|js|mjs|cjs)$|_test\.exs$|(^|/)test_[^/]+\.py$|_test\.py$|\.rs$|_test\.go$|[A-Za-z0-9]Tests?\.cs$|[A-Za-z0-9]Tests?\.swift$`)

var tlibTestRootSegRe = lazyRe(`/(test|tests|__tests__)/`)

func tlibMakeSuffixRe(suffix string) *regexp.Regexp {
	return regexp.MustCompile(`\.` + regexp.QuoteMeta(suffix) + `\.(test|spec)\.(ts|tsx|js|mjs|cjs)$`)
}
func tlibMakeElixirRe(elixirSuffix string) *regexp.Regexp {
	return regexp.MustCompile(`_` + regexp.QuoteMeta(elixirSuffix) + `_test\.exs$`)
}
func tlibMakePythonRe(suffix string) *regexp.Regexp {
	return regexp.MustCompile(`(^|/)test_` + regexp.QuoteMeta(suffix) + `(_[^/]*)?\.py$`)
}
func tlibMakeRustRe(suffix string) *regexp.Regexp {
	return regexp.MustCompile(`(^|/)` + regexp.QuoteMeta(suffix) + `(_[^/]*)?\.rs$`)
}

func tlibMakeGoRe(suffix string) *regexp.Regexp {
	return regexp.MustCompile(`_` + regexp.QuoteMeta(suffix) + `_test\.go$`)
}

func tlibListFiles(dir string, maxDepth int) []string {
	if maxDepth < 0 {
		return nil
	}
	results := []string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return results
	}
	for _, e := range entries {
		name := e.Name()
		if tlibSkipDirs[name] {
			continue
		}
		full := filepath.Join(dir, name)
		fi, err := os.Stat(full)
		if err != nil {
			continue
		}
		if fi.IsDir() {
			results = append(results, tlibListFiles(full, maxDepth-1)...)
		} else {
			results = append(results, full)
		}
	}
	return results
}

func tlibDirHasTestFiles(dir string) bool {
	for _, f := range tlibListFiles(dir, 1) {
		if tlibTestFileRe().MatchString(filepath.ToSlash(f)) {
			return true
		}
	}
	return false
}

func tlibIsDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func TlibDetectTestKinds(projectDir string) map[string]bool {
	result := map[string]bool{}

	slashFiles := tlibSlashTestFiles(projectDir)
	if len(slashFiles) == 0 || !tlibAnyTestFile(slashFiles) {
		return result
	}

	anyKindMatched := false

	for _, spec := range tlibKindSpecs {
		if tlibKindDirMatch(projectDir, spec) || tlibKindSuffixMatch(spec, slashFiles) {
			result[spec.id] = true
			anyKindMatched = true
		}
	}

	if !result["unit"] && (tlibHasNonKindTestFile(slashFiles) || !anyKindMatched) {
		result["unit"] = true
	}

	return result
}

func tlibSlashTestFiles(projectDir string) []string {
	allTestFiles := tlibCollectTestFiles(projectDir)
	slashFiles := make([]string, len(allTestFiles))
	for i, f := range allTestFiles {
		slashFiles[i] = filepath.ToSlash(f)
	}
	return slashFiles
}

func tlibAnyTestFile(slashFiles []string) bool {
	for _, f := range slashFiles {
		if tlibTestFileRe().MatchString(f) {
			return true
		}
	}
	return false
}

func tlibCollectTestFiles(projectDir string) []string {
	var allTestFiles []string
	for _, root := range tlibTestRoots {
		rootDir := filepath.Join(projectDir, root)
		if !tlibIsDir(rootDir) {
			continue
		}
		allTestFiles = append(allTestFiles, tlibListFiles(rootDir, 3)...)
	}
	topE2eDir := filepath.Join(projectDir, "e2e")
	if tlibIsDir(topE2eDir) {
		allTestFiles = append(allTestFiles, tlibListFiles(topE2eDir, 3)...)
	}
	return allTestFiles
}

func tlibKindDirMatch(projectDir string, spec tlibKindSpec) bool {
	for _, root := range tlibTestRoots {
		for _, dirName := range spec.dirs {
			candidate := filepath.Join(projectDir, root, filepath.FromSlash(dirName))
			if tlibIsDir(candidate) && tlibDirHasTestFiles(candidate) {
				return true
			}
		}
	}
	if spec.id == "e2e" {
		candidate := filepath.Join(projectDir, filepath.FromSlash("e2e"))
		if tlibIsDir(candidate) && tlibDirHasTestFiles(candidate) {
			return true
		}
	}
	return false
}

func tlibKindSuffixMatch(spec tlibKindSpec, slashFiles []string) bool {
	suffixRe := tlibMakeSuffixRe(spec.suffix)
	elixirRe := tlibMakeElixirRe(spec.elixirSuffix)
	pythonRe := tlibMakePythonRe(spec.suffix)
	rustRe := tlibMakeRustRe(spec.suffix)
	goRe := tlibMakeGoRe(spec.suffix)
	for _, f := range slashFiles {
		if suffixRe.MatchString(f) || elixirRe.MatchString(f) || pythonRe.MatchString(f) || rustRe.MatchString(f) || goRe.MatchString(f) {
			return true
		}
	}
	return false
}

func tlibHasNonKindTestFile(slashFiles []string) bool {
	kindDirNames := map[string]bool{}
	for _, spec := range tlibKindSpecs {
		for _, d := range spec.dirs {
			kindDirNames[d] = true
		}
	}
	for _, f := range slashFiles {
		loc := tlibTestRootSegRe().FindStringIndex(f)
		if loc == nil {
			continue
		}
		parts := strings.Split(f[loc[0]:], "/")
		if len(parts) < 3 {
			return true
		}
		after := parts[2:]
		firstSeg := after[0]
		if len(after) == 1 {
			return true
		}
		if !kindDirNames[firstSeg] {
			return true
		}
	}
	return false
}
