package server

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
)

const (
	trafficRoadVersion     = 1
	trafficRoadMaxLanes    = 4
	trafficRoadMaxStrips   = 32
	trafficRoadMaxHolding  = 4
	trafficRoadCallsignMax = 48
	trafficRoadReasonMax   = 80
	trafficRoadMaxAgeMs    = 10000
)

func trafficRoadEnum(vals ...string) map[string]bool {
	m := make(map[string]bool, len(vals))
	for _, v := range vals {
		m[v] = true
	}
	return m
}

var (
	trafficRoadLaneSet     = trafficRoadEnum("build", "test", "push", "light")
	trafficRoadControlSet  = trafficRoadEnum("signal", "all-way-stop")
	trafficRoadPhaseSet    = trafficRoadEnum("green", "yellow", "red", "flashing-red")
	trafficRoadMovementSet = trafficRoadEnum("through", "protected-left", "right-on-red")
	trafficRoadAdviceSet   = trafficRoadEnum("go", "prepare-to-stop", "stop", "stop-then-go-in-turn", "turn-on-red-after-stop")
	trafficRoadWalkSet     = trafficRoadEnum("walk", "dont-walk", "unknown")
	trafficRoadStripSet    = trafficRoadEnum("taxi", "holding", "airborne")
)

type trafficRoadLaneSignal struct {
	Lane     string `json:"lane"`
	Movement string `json:"movement"`
	Phase    string `json:"phase"`
	Advice   string `json:"advice"`
	SinceMs  int64  `json:"sinceMs"`
	Free     *int   `json:"free"`
	Slots    *int   `json:"slots"`
	Reason   string `json:"reason"`
}

type trafficRoadCrosswalk struct {
	Signal string `json:"signal"`
	Reason string `json:"reason"`
}

type trafficRoadStrip struct {
	Callsign string   `json:"callsign"`
	Lane     string   `json:"lane"`
	Phase    string   `json:"phase"`
	Seconds  float64  `json:"seconds"`
	Position *int     `json:"position"`
	EtaSec   *float64 `json:"etaSec"`
}

type trafficRoadHolding struct {
	Lane       string   `json:"lane"`
	Count      int      `json:"count"`
	NextEtaSec *float64 `json:"nextEtaSec"`
}

type trafficRoad struct {
	Version       int                     `json:"version"`
	GeneratedAtMs int64                   `json:"generatedAtMs"`
	Control       string                  `json:"control"`
	Lanes         []trafficRoadLaneSignal `json:"lanes"`
	Crosswalk     trafficRoadCrosswalk    `json:"crosswalk"`
	Strips        []trafficRoadStrip      `json:"strips"`
	Holding       []trafficRoadHolding    `json:"holding"`
}

func trafficRoadBasename(s string) string {
	if !strings.ContainsAny(s, `/\`) {
		return s
	}
	s = strings.TrimRight(s, `/\`)
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	return s
}

func trafficRoadScrubPaths(s string) string {
	words := strings.Fields(s)
	out := make([]string, 0, len(words))
	for i := 0; i < len(words); i++ {
		w := words[i]
		if !strings.ContainsAny(w, `/\`) {
			out = append(out, w)
			continue
		}
		if n := trafficRoadPathContinues(w, words[i+1:]); n > 0 {
			i += n - 1
			continue
		}
		out = append(out, trafficRoadBasename(w))
	}
	return strings.Join(out, " ")
}

const trafficRoadPathScanMax = 4

const (
	trafficRoadWordPlain = iota
	trafficRoadWordJoin
	trafficRoadWordEnd
)

func trafficRoadPathContinues(w string, rest []string) int {
	if len(rest) == 0 || strings.HasSuffix(w, "/") || strings.HasSuffix(w, `\`) {
		return 0
	}
	if i := strings.LastIndexByte(w, '.'); i >= 0 && trafficFileExts[w[i+1:]] {
		return 0
	}
	for j := 0; j < len(rest) && j < trafficRoadPathScanMax; j++ {
		switch trafficRoadPathWordKind(rest[j]) {
		case trafficRoadWordJoin:
			return j + 1
		case trafficRoadWordEnd:
			return 0
		}
	}
	return 0
}

func trafficRoadPathWordKind(word string) int {
	if strings.HasPrefix(word, "[redacted]") || strings.HasPrefix(word, "[url]") {
		return trafficRoadWordJoin
	}
	sep := strings.IndexAny(word, `/\`)
	if sep > 0 {
		head := word[:sep]
		if strings.ContainsAny(head[:1], ".~-") || strings.ContainsAny(head, "=:") {
			return trafficRoadWordEnd
		}
		return trafficRoadWordJoin
	}
	if sep == 0 || word[0] == '-' && len(word) > 1 || strings.ContainsAny(word, "=:") {
		return trafficRoadWordEnd
	}
	return trafficRoadWordPlain
}

func trafficRoadCleanReason(s string) string {
	return trafficRoadCutRunes(trafficMaskNoPath(trafficRoadScrubPaths(trafficMaskNoPath(s))), trafficRoadReasonMax)
}

func trafficRoadCleanCallsign(s string) string {
	return trafficRoadCutRunes(trafficMaskNoPath(trafficRoadScrubPaths(trafficMaskNoPath(s))), trafficRoadCallsignMax)
}

func trafficRoadCutRunes(s string, n int) string {
	s = strings.ToValidUTF8(s, "�")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func trafficRoadNonNeg(v float64) float64 {
	if v < 0 {
		return 0
	}
	return v
}

func trafficRoadNonNegInt(p *int) *int {
	if p == nil || *p < 0 {
		return nil
	}
	v := *p
	return &v
}

func trafficRoadNonNegFloat(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := trafficRoadNonNeg(*p)
	return &v
}

func trafficRoadCleanLanes(in []trafficRoadLaneSignal) []trafficRoadLaneSignal {
	out := make([]trafficRoadLaneSignal, 0, trafficRoadMaxLanes)
	seen := make(map[string]bool, trafficRoadMaxLanes)
	for _, l := range in {
		if len(out) >= trafficRoadMaxLanes {
			break
		}
		if !trafficRoadLaneSet[l.Lane] || !trafficRoadMovementSet[l.Movement] ||
			!trafficRoadPhaseSet[l.Phase] || !trafficRoadAdviceSet[l.Advice] {
			continue
		}
		if seen[l.Lane] {
			continue
		}
		seen[l.Lane] = true
		l.Free = trafficRoadNonNegInt(l.Free)
		l.Slots = trafficRoadNonNegInt(l.Slots)
		l.Reason = trafficRoadCleanReason(l.Reason)
		out = append(out, l)
	}
	return out
}

func trafficRoadCleanStrips(in []trafficRoadStrip) []trafficRoadStrip {
	out := make([]trafficRoadStrip, 0, min(len(in), trafficRoadMaxStrips))
	for _, s := range in {
		if len(out) >= trafficRoadMaxStrips {
			break
		}
		if !trafficRoadLaneSet[s.Lane] || !trafficRoadStripSet[s.Phase] {
			continue
		}
		s.Callsign = trafficRoadCleanCallsign(s.Callsign)
		s.Seconds = trafficRoadNonNeg(s.Seconds)
		s.Position = trafficRoadNonNegInt(s.Position)
		s.EtaSec = trafficRoadNonNegFloat(s.EtaSec)
		out = append(out, s)
	}
	return out
}

func trafficRoadCleanHolding(in []trafficRoadHolding) []trafficRoadHolding {
	out := make([]trafficRoadHolding, 0, trafficRoadMaxHolding)
	for _, h := range in {
		if len(out) >= trafficRoadMaxHolding {
			break
		}
		if !trafficRoadLaneSet[h.Lane] {
			continue
		}
		h.Count = max(h.Count, 0)
		h.NextEtaSec = trafficRoadNonNegFloat(h.NextEtaSec)
		out = append(out, h)
	}
	return out
}

func sanitizeTrafficRoad(raw json.RawMessage) *trafficRoad {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	var in trafficRoad
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	if in.Version != trafficRoadVersion || !trafficRoadControlSet[in.Control] {
		return nil
	}
	out := &trafficRoad{
		Version:       in.Version,
		GeneratedAtMs: in.GeneratedAtMs,
		Control:       in.Control,
		Lanes:         trafficRoadCleanLanes(in.Lanes),
		Crosswalk:     in.Crosswalk,
		Strips:        trafficRoadCleanStrips(in.Strips),
		Holding:       trafficRoadCleanHolding(in.Holding),
	}
	if !trafficRoadWalkSet[out.Crosswalk.Signal] {
		out.Crosswalk.Signal = "unknown"
	}
	out.Crosswalk.Reason = trafficRoadCleanReason(out.Crosswalk.Reason)
	trafficRoadApplyStop(out)
	return out
}

func sanitizeTrafficRoadForGate(raw json.RawMessage, degraded bool) *trafficRoad {
	road := sanitizeTrafficRoad(raw)
	if road == nil || !degraded {
		return road
	}
	road.Control = "all-way-stop"
	trafficRoadApplyStop(road)
	return road
}

func trafficRoadApplyStop(road *trafficRoad) {
	if road.Control != "all-way-stop" {
		return
	}
	for i := range road.Lanes {
		road.Lanes[i].Phase = "flashing-red"
		road.Lanes[i].Advice = "stop-then-go-in-turn"
	}
}

func trafficRoadAtTime(road *trafficRoad, now time.Time) *trafficRoad {
	if road == nil {
		return nil
	}
	age := now.UnixMilli() - road.GeneratedAtMs
	if age <= trafficRoadMaxAgeMs && age >= -trafficRoadMaxAgeMs {
		return road
	}
	dark := *road
	dark.Control = "all-way-stop"
	dark.Lanes = append([]trafficRoadLaneSignal(nil), road.Lanes...)
	trafficRoadApplyStop(&dark)
	return &dark
}

// The token masks below keep a callsign or a reason from carrying a secret or a URL.
// They moved here from the removed Agent World traffic feed with the same behavior.

func trafficMaskIsURL(tok string) bool {
	low := strings.ToLower(tok)
	return strings.Contains(low, "://") || strings.HasPrefix(low, "www.") ||
		strings.HasPrefix(low, "mailto:") || strings.HasPrefix(low, "file:")
}

const trafficMaskInputMax = 400

var trafficMaskKeywordSecret = lazyRe(
	`(?i)(^|[^a-z])((?:(?:bearer|token|key|secret|passw(?:or)?d|pwd|auth|credential|cookie|signature)(?:[=:]\s*|\s+))+)\S+`)

type trafficMaskSecretPrefix struct {
	prefix string
	min    int
	caps   bool
}

var trafficMaskSecretPrefixes = []trafficMaskSecretPrefix{
	{"sk-", 20, false}, {"ghp_", 20, false}, {"gho_", 20, false}, {"ghs_", 20, false},
	{"github_pat_", 20, false}, {"AKIA", 16, true}, {"AIza", 20, false},
	{"glpat-", 20, false},
	{"xoxa-", trafficMaskSlackMin, false}, {"xoxb-", trafficMaskSlackMin, false},
	{"xoxc-", trafficMaskSlackMin, false}, {"xoxd-", trafficMaskSlackMin, false},
	{"xoxe-", trafficMaskSlackMin, false}, {"xoxo-", trafficMaskSlackMin, false},
	{"xoxp-", trafficMaskSlackMin, false}, {"xoxr-", trafficMaskSlackMin, false},
	{"xoxs-", trafficMaskSlackMin, false}, {"xapp-", trafficMaskSlackMin, false},
}

const trafficMaskSlackMin = 3

var trafficFileExts = map[string]bool{
	"go": true, "ts": true, "tsx": true, "js": true, "jsx": true, "mjs": true, "cjs": true,
	"json": true, "md": true, "log": true, "txt": true, "sh": true, "py": true, "rs": true,
	"zig": true, "yaml": true, "yml": true, "toml": true, "gz": true, "tgz": true, "tar": true,
	"zip": true, "css": true, "html": true, "sql": true, "lock": true, "sum": true, "mod": true,
	"c": true, "h": true, "cc": true, "cpp": true, "test": true, "spec": true,
}

func trafficMaskIsDigit(c byte) bool { return c >= '0' && c <= '9' }

func trafficMaskIsLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func trafficMaskIsPercentEscape(s string) bool {
	return len(s) >= 3 && s[0] == '%' && trafficMaskIsHexChar(s[1]) && trafficMaskIsHexChar(s[2])
}

func trafficMaskIsHexChar(c byte) bool {
	return trafficMaskIsDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func trafficMaskBodyLen(s string, caps bool) int {
	n := 0
	for n < len(s) {
		if !caps && trafficMaskIsPercentEscape(s[n:]) {
			n += 3
		} else if trafficMaskIsBodyChar(s[n], caps) {
			n++
		} else {
			break
		}
	}
	return n
}

func trafficMaskIsBodyChar(c byte, caps bool) bool {
	if trafficMaskIsDigit(c) || c >= 'A' && c <= 'Z' {
		return true
	}
	return !caps && (c >= 'a' && c <= 'z' || c == '_' || c == '-')
}

func trafficMaskIsWordSegment(seg string) bool {
	if len(seg) > 12 {
		return false
	}
	for i := 0; i < len(seg); i++ {
		if c := seg[i]; !(c >= 'a' && c <= 'z') && !trafficMaskIsDigit(c) {
			return false
		}
	}
	return true
}

const (
	trafficMaskHexRunMin = 8
	trafficMaskHexRunOne = 12
	trafficMaskHexRunSum = 20
)

func trafficMaskHexRun(seg string) int {
	if len(seg) < trafficMaskHexRunMin {
		return 0
	}
	letter, digit := false, false
	for i := 0; i < len(seg); i++ {
		switch c := seg[i]; {
		case trafficMaskIsDigit(c):
			digit = true
		case c >= 'a' && c <= 'f':
			letter = true
		default:
			return 0
		}
	}
	if letter && digit {
		return len(seg)
	}
	return 0
}

func trafficMaskIsWordStem(s string) bool {
	if !strings.ContainsAny(s, "-_") {
		return false
	}
	word := false
	hex := 0
	for _, seg := range strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' || r == '.' }) {
		if !trafficMaskIsWordSegment(seg) {
			return false
		}
		run := trafficMaskHexRun(seg)
		if run >= trafficMaskHexRunOne {
			return false
		}
		hex += run
		word = word || len(seg) >= 3 && !strings.ContainsAny(seg, "0123456789")
	}
	return word && hex < trafficMaskHexRunSum
}

func trafficMaskFileStem(parts []string) int {
	i := len(parts) - 1
	for i >= 0 && trafficFileExts[parts[i]] {
		i--
	}
	if i < 0 || i == len(parts)-1 {
		return -1
	}
	stem := parts[i]
	if j := strings.LastIndexAny(stem, `/\`); j >= 0 {
		stem = stem[j+1:]
	}
	if !trafficMaskIsWordStem(stem) {
		return -1
	}
	return i
}

func trafficMaskIsFileName(s string) bool {
	return trafficMaskFileStem(strings.Split(strings.TrimRight(s, trafficMaskTrimMarks), ".")) >= 0
}

func trafficMaskHasSecretPrefix(s string, strict bool) bool {
	for _, p := range trafficMaskSecretPrefixes {
		if !strings.HasPrefix(s, p.prefix) {
			continue
		}
		if trafficMaskBodyLen(s[len(p.prefix):], p.caps) >= p.min {
			return true
		}
		return !strict && !trafficMaskIsFileName(s)
	}
	return false
}

const trafficMaskTokenSymbols = "+/_=-"

const trafficMaskStartMarks = "=:/@\"'`,;([<{|"

const trafficMaskTrimMarks = trafficMaskStartMarks + ")]}>"

const trafficMaskPartMarks = ".~:@\"'`,;()[]<>{}|"

func trafficMaskIsJWTShape(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 3 || !strings.HasPrefix(parts[0], "eyJ") || !strings.HasPrefix(parts[1], "eyJ") {
		return false
	}
	for _, p := range parts {
		if !trafficMaskIsBase64URL(p) {
			return false
		}
	}
	return true
}

func trafficMaskIsBase64URL(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; !trafficMaskIsDigit(c) && !trafficMaskIsLetter(c) && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func trafficMaskStartsSecret(s string, strict bool) bool {
	return trafficMaskHasSecretPrefix(s, strict) ||
		trafficMaskIsJWTShape(strings.TrimRight(s, trafficMaskTrimMarks))
}

func trafficMaskIsStartMark(tok string, i int) bool {
	if tok[i] == '-' {
		return strings.Trim(tok[:i], "-") == ""
	}
	return strings.IndexByte(trafficMaskStartMarks, tok[i]) >= 0
}

func trafficMaskSecretAfterMark(tok string) bool {
	if trafficMaskStartsSecret(tok, false) {
		return true
	}
	for i := 0; i < len(tok)-1; i++ {
		if trafficMaskIsStartMark(tok, i) && trafficMaskStartsSecret(tok[i+1:], tok[i] == '/') {
			return true
		}
	}
	return false
}

func trafficMaskIsLongID(part string) bool {
	if len(part) < 20 {
		return false
	}
	letter, digit := false, false
	for i := 0; i < len(part); i++ {
		c := part[i]
		switch {
		case trafficMaskIsDigit(c):
			digit = true
		case trafficMaskIsLetter(c):
			letter = true
		case strings.IndexByte(trafficMaskTokenSymbols, c) < 0:
			return false
		}
	}
	return letter && digit
}

func trafficMaskIsSecretToken(tok string) bool {
	if trafficMaskSecretAfterMark(tok) {
		return true
	}
	parts := strings.FieldsFunc(tok, func(r rune) bool {
		return r < utf8.RuneSelf && strings.IndexByte(trafficMaskPartMarks, byte(r)) >= 0
	})
	stem := trafficMaskFileStem(parts)
	for i, part := range parts {
		if i == stem {
			part = trafficMaskStemDir(part)
		}
		if trafficMaskIsLongID(part) {
			return true
		}
	}
	return false
}

func trafficMaskStemDir(part string) string {
	if j := strings.LastIndexAny(part, `/\`); j >= 0 {
		return part[:j+1]
	}
	return ""
}

func trafficMaskNoPath(s string) string {
	return trafficMaskWith(s, trafficMaskInputMax, func(tok string) string {
		if trafficMaskIsURL(tok) {
			return "[url]"
		}
		return tok
	})
}

func trafficMaskWith(s string, max int, maskTok func(tok string) string) string {
	s = strings.ToValidUTF8(s, " ")
	if r := []rune(s); len(r) > trafficMaskInputMax {
		s = string(r[:trafficMaskInputMax])
	}
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), unicode.IsSpace(r):
			return ' '
		case unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
	s = secretmask.Mask(s)
	toks := strings.Fields(s)
	for i, tok := range toks {
		toks[i] = maskTok(tok)
	}
	s = trafficMaskKeywordSecret().ReplaceAllString(strings.Join(toks, " "), "${1}${2}[redacted]")
	toks = strings.Fields(s)
	for i, tok := range toks {
		if trafficMaskIsSecretToken(tok) {
			toks[i] = "[redacted]"
		}
	}
	out := strings.Join(toks, " ")
	if utf8.RuneCountInString(out) > max {
		out = strings.TrimSpace(string([]rune(out)[:max]))
	}
	return out
}
