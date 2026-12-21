package daemon

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

var logMaxFileBytes int64 = 16 << 20

var logSecReserveBytes int64 = 4 << 20

const logKeepDays = 30

var (
	logDayFileRe  = regexp.MustCompile(`^desktop\.(\d{4}-\d{2}-\d{2})\.log$`)
	logDropped    atomic.Uint64
	logDropWarned atomic.Bool
	logPrunedDay  string
)

func LogDropped() uint64 { return logDropped.Load() }

func dropLogLine(reason string) {
	logDropped.Add(1)
	if logDropWarned.CompareAndSwap(false, true) {
		fmt.Fprintf(os.Stderr, "desktop log: a line was dropped (%s); later drops are only counted\n", reason)
	}
}

func pruneOldLogs(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := now.UTC().AddDate(0, 0, -logKeepDays).Format("2006-01-02")
	for _, e := range entries {
		m := logDayFileRe.FindStringSubmatch(e.Name())
		if m == nil || e.IsDir() || m[1] >= cutoff {
			continue
		}
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
}

const logStampLayout = "2006-01-02T15:04:05.000Z"

var logNow = time.Now

var logWriteMu sync.Mutex

const credNames = `token|access_token|id_token|refresh_token|session_token|ssg_token|license|key|api_key|apikey|api-key|accesskey|access_key|access-key|privatekey|private_key|private-key|secret|password|passwd|pwd|credential|authorization|auth|signature|bearer|jwt`

const logNameChars = `[A-Za-z0-9_.\-\x{80}-\x{10FFFF}]`

const logSegChars = `[A-Za-z0-9\x{80}-\x{10FFFF}]`

func logCaseClass(word string) string {
	var b strings.Builder
	for _, r := range word {
		switch {
		case r == 'k':
			b.WriteString(`[Kk\x{212A}]`)
		case r == 's':
			b.WriteString(`[Ss\x{17F}]`)
		case r >= 'a' && r <= 'z':
			b.WriteString("[" + string(r-'a'+'A') + string(r) + "]")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

var logWords = func() string {
	words := strings.Split(credNames, "|")
	for i, w := range words {
		words[i] = logCaseClass(w)
	}
	return `(?:` + strings.Join(words, "|") + `)`
}()

const (
	logLineMax      = 8192
	logCutBack      = 256
	logCutMarker    = " [line truncated]"
	logCarryMax     = 64
	logRedactedLine = "[redacted]"
)

var (
	logBearerRe = regexp.MustCompile(`(^|[^A-Za-z0-9_])(` + logCaseClass("bearer") + `[ \t]+)[A-Za-z0-9._~+/=\-]{1,}`)
	logPairRe   = regexp.MustCompile(`(^|[^A-Za-z0-9_.\-\x{80}-\x{10FFFF}])(` + logNameChars + `*` + logWords + logNameChars + `*=)("[^"\n]*"?|'[^'\n]*'?|[^&\t\n\f\r "'<>]+)`)
	logJSONRe   = regexp.MustCompile(`("` + logNameChars + `*` + logWords + logNameChars + `*"[ \t]*:[ \t]*)("(?:[^"\\\n]|\\[^\n])*"?|[^ \t\n\f\r,}\]"]+)`)
	logColonRe  = regexp.MustCompile(`(^|[^A-Za-z0-9_\-\x{80}-\x{10FFFF}])((?:` + logSegChars + `+[-_])*` + logWords + `(?:[-_]` + logSegChars + `+)*[ \t]*:[ \t]*(?:(?:` + logCaseClass("bearer") + `|` + logCaseClass("basic") + `)[ \t]+)?)("[^"\n]*"?|'[^'\n]*'?|[^ \t\n\f\r"'<>,;&]+)`)
	logJWTRe    = regexp.MustCompile(`(^|[^A-Za-z0-9_])(eyJ[A-Za-z0-9_\-]{5,}(?:\.[A-Za-z0-9_\-]*){0,2})`)
)

func capLogLine(line string) (string, bool) {
	if len(line) <= logLineMax {
		return line, false
	}
	kept := line[:logLineMax]
	if i := strings.LastIndexAny(kept[logLineMax-logCutBack:], " \t"); i >= 0 {
		kept = kept[:logLineMax-logCutBack+i]
	}
	return strings.ToValidUTF8(kept, "�"), true
}

func RedactLogLine(text string) string {
	var r logRedactor
	if !strings.Contains(text, "\n") {
		return r.line(strings.TrimSuffix(text, "\r"))
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = r.line(strings.TrimSuffix(l, "\r"))
	}
	return strings.Join(lines, "\n")
}

type logOpen struct{ kind byte }

const logOpenJSON = 'j'

func (o logOpen) active() bool { return o.kind != 0 }

type logRedactor struct {
	carry   logOpen
	carried int
}

func (r *logRedactor) line(raw string) string {
	s, cut := capLogLine(repairUTF8(raw))
	head := ""
	if r.carry.active() {
		end := closingEnd(s, r.carry)
		if end < 0 {
			r.carried++
			if r.carried >= logCarryMax {
				r.carry, r.carried = logOpen{}, 0
			}
			return logRedactedLine
		}
		r.carry, r.carried = logOpen{}, 0
		head, s = logRedactedLine, s[end:]
	}
	out, open := redactPatterns(s)
	r.carry = open
	if cut {
		out += logCutMarker
	}
	return head + out
}

func closingEnd(s string, o logOpen) int {
	if o.kind != logOpenJSON {
		if i := strings.IndexByte(s, o.kind); i >= 0 {
			return i + 1
		}
		return -1
	}
	backslashes := 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\':
			backslashes++
			continue
		case s[i] == '"' && backslashes%2 == 0:
			return i + 1
		}
		backslashes = 0
	}
	return -1
}

func repairUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r != utf8.RuneError || n != 1 {
			b.WriteString(s[i : i+n])
			i += n
			continue
		}
		b.WriteRune(utf8.RuneError)
		i += invalidPartLen(s[i:])
	}
	return b.String()
}

func invalidPartLen(s string) int {
	lo, hi, need := leadByteRange(s[0])
	n := 1
	for ; n <= need && n < len(s); n++ {
		if s[n] < lo || s[n] > hi {
			break
		}
		lo, hi = 0x80, 0xBF
	}
	return n
}

func leadByteRange(b byte) (lo, hi byte, need int) {
	switch {
	case b >= 0xF0:
		return fourByteLead(b)
	case b >= 0xE0:
		return threeByteLead(b)
	case b >= 0xC2 && b <= 0xDF:
		return 0x80, 0xBF, 1
	}
	return 0x80, 0xBF, 0
}

func threeByteLead(b byte) (lo, hi byte, need int) {
	switch b {
	case 0xE0:
		return 0xA0, 0xBF, 2
	case 0xED:
		return 0x80, 0x9F, 2
	}
	return 0x80, 0xBF, 2
}

func fourByteLead(b byte) (lo, hi byte, need int) {
	switch {
	case b == 0xF0:
		return 0x90, 0xBF, 3
	case b >= 0xF1 && b <= 0xF3:
		return 0x80, 0xBF, 3
	case b == 0xF4:
		return 0x80, 0x8F, 3
	}
	return 0x80, 0xBF, 0
}

func redactPatterns(s string) (string, logOpen) {
	var open logOpen
	if strings.Contains(strings.ToLower(s), "bearer") {
		s = logBearerRe.ReplaceAllString(s, "${1}${2}[redacted]")
	}
	if strings.IndexByte(s, '=') >= 0 {
		var o logOpen
		if s, o = maskMatches(s, logPairRe, logRulePair); o.active() {
			open = o
		}
	}
	hasColon := strings.IndexByte(s, ':') >= 0
	if hasColon && strings.IndexByte(s, '"') >= 0 {
		var o logOpen
		if s, o = maskMatches(s, logJSONRe, logRuleJSON); o.active() {
			open = o
		}
	}
	if hasColon {
		var o logOpen
		if s, o = maskMatches(s, logColonRe, logRuleColon); o.active() {
			open = o
		}
	}
	if strings.Contains(s, "eyJ") {
		s = logJWTRe.ReplaceAllString(s, "${1}[redacted-jwt]")
	}
	return s, open
}

type logRule uint8

const (
	logRulePair logRule = iota
	logRuleJSON
	logRuleColon
)

func maskMatches(s string, re *regexp.Regexp, rule logRule) (string, logOpen) {
	matches := re.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s, logOpen{}
	}
	var b strings.Builder
	b.Grow(len(s))
	var open logOpen
	copied, maskEnd := 0, 0
	for _, m := range matches {
		if m[0] < maskEnd {
			continue
		}
		if rule == logRuleJSON {
			b.WriteString(s[copied:m[3]])
			b.WriteString(`"[redacted]"`)
			open = logOpen{}
			if jsonValueOpen(s[m[4]:m[5]]) {
				open = logOpen{kind: logOpenJSON}
			}
			copied, maskEnd = m[5], m[5]
			continue
		}
		name, val := s[m[4]:m[5]], s[m[6]:m[7]]
		b.WriteString(s[copied:m[5]])
		b.WriteString(logRedactedLine)
		end := m[7]
		open = logOpen{}
		switch {
		case val[0] == '"' || val[0] == '\'':
			if len(val) < 2 || val[len(val)-1] != val[0] {
				open = logOpen{kind: val[0]}
			}
		case isPasswordClassName(name):
			end = extendOverWords(s, end, false)
		case rule == logRulePair && foldLogName(val) == "basic" && strings.Contains(foldLogName(name), "authorization"):
			end = extendOverWords(s, end, true)
		}
		copied, maskEnd = end, end
	}
	b.WriteString(s[copied:])
	return b.String(), open
}

func jsonValueOpen(v string) bool {
	if v == "" || v[0] != '"' {
		return false
	}
	for i := 1; i < len(v); i++ {
		switch v[i] {
		case '\\':
			i++
		case '"':
			return false
		}
	}
	return true
}

func foldLogName(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 'A' && r <= 'Z':
			r += 'a' - 'A'
		case r == 0x212A:
			r = 'k'
		case r == 0x17F:
			r = 's'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isPasswordClassName(name string) bool {
	f := foldLogName(name)
	for _, w := range [...]string{"password", "passwd", "pwd", "secret", "credential"} {
		if strings.Contains(f, w) {
			return true
		}
	}
	return false
}

func extendOverWords(s string, end int, once bool) int {
	for {
		i := end
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i == end {
			return end
		}
		j := i
		for j < len(s) && !strings.ContainsRune(" \t\n\f\r=&\"'<>:", rune(s[j])) {
			j++
		}
		if j == i || (j < len(s) && (s[j] == '=' || s[j] == ':')) {
			return end
		}
		end = j
		if once {
			return end
		}
	}
}

func LogPathForToday() string {
	day := logNow().UTC().Format("2006-01-02")
	return filepath.Join(SigmashakeHome(), fmt.Sprintf("desktop.%s.log", day))
}

func logLine(text string) { logLineLimit(text, logMaxFileBytes) }

func logLineLimit(text string, limit int64) {
	logWriteMu.Lock()
	defer logWriteMu.Unlock()
	p := LogPathForToday()
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	if day := logNow().UTC().Format("2006-01-02"); day != logPrunedDay {
		logPrunedDay = day
		pruneOldLogs(filepath.Dir(p), logNow())
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		dropLogLine("open failed")
		return
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() >= limit {
		dropLogLine("size cap reached")
		return
	}
	if _, err := fmt.Fprintf(f, "[%s] %s\n", logNow().UTC().Format(logStampLayout), RedactLogLine(text)); err != nil {
		dropLogLine("write failed")
	}
}

type stdLogWriter struct{}

func (stdLogWriter) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		logLine(line)
	}
	return len(p), nil
}

func MirrorStdLog() {
	log.SetFlags(0)
	log.SetOutput(io.MultiWriter(os.Stderr, stdLogWriter{}))
}
