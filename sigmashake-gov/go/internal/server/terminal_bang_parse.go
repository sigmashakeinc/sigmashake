package server

import (
	"bytes"
	"cmp"
	"encoding/json"
	"html"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/emergency"
)

const (
	bangMaxItems        = 50
	bangMaxCommandBytes = 4096
	bangPlaceholder     = "<command>"
)

type bangItem struct { //goperf:ignore GP001 wire key order
	Index     int    `json:"index"`
	Command   string `json:"command"`
	Multiline bool   `json:"multiline"`
	RuleID    string `json:"ruleId"`
	Ran       bool   `json:"ran"`
}

type bangTurn struct {
	ID        string
	StartedAt time.Time
	Items     []bangItem
	Rejected  int
	Omitted   int
	Ended     bool
	BashReply bool
}

type bangRecord struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	AgentID     string `json:"agentId"`
	Message     struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

var bangNotPromptPrefixes = []string{"<bash-", "<local-command", "[Request interrupted"}

func bangText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func bangPromptStart(line []byte, text string) (id, ts string, ok bool) {
	t := strings.TrimSpace(text)
	if t == "" {
		return "", "", false
	}
	for _, p := range bangNotPromptPrefixes {
		if strings.HasPrefix(t, p) {
			return "", "", false
		}
	}
	uuid, ts, human := emergency.HumanRecord(line)
	id = cmp.Or(uuid, ts)
	return id, ts, human && id != ""
}

func bangBashInput(text string) (string, bool) {
	t := strings.TrimSpace(text)
	rest, found := strings.CutPrefix(t, "<bash-input>")
	if !found {
		return "", false
	}
	cmd, _, found := strings.Cut(rest, "</bash-input>")
	return cmd, found
}

type bangCand struct {
	command   string
	seq       int
	multiline bool
	dangling  bool
}

type bangInputSeen struct {
	seq int
	cmd string
}

type bangParser struct {
	turn   bangTurn
	have   bool
	cands  []bangCand
	seen   map[string]bool
	inputs []bangInputSeen
	seq    int
}

func parseBangTurn(data []byte) bangTurn {
	var p bangParser
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		p.feed(bytes.TrimSpace(line))
	}
	return p.finish()
}

func (p *bangParser) feed(line []byte) {
	var rec bangRecord
	if len(line) == 0 || json.Unmarshal(line, &rec) != nil {
		return
	}
	p.seq++
	switch rec.Type {
	case "user":
		p.user(line, &rec)
	case "assistant":
		p.assistant(&rec)
	}
}

func (p *bangParser) user(line []byte, rec *bangRecord) {
	text := bangText(rec.Message.Content)
	if id, ts, ok := bangPromptStart(line, text); ok {
		p.start(id, ts)
		return
	}
	if cmd, ok := bangBashInput(text); ok && p.have && !rec.IsSidechain {
		p.inputs = append(p.inputs, bangInputSeen{seq: p.seq, cmd: cmd})
	}
}

func (p *bangParser) start(id, ts string) {
	p.turn, p.have = bangTurn{ID: id}, true
	if at, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		p.turn.StartedAt = at.UTC()
	}
	p.cands, p.seen, p.inputs = nil, map[string]bool{}, nil
}

func (p *bangParser) assistant(rec *bangRecord) {
	if p.have && !rec.IsSidechain && rec.AgentID == "" {
		p.cands = append(p.cands, bangExtract(bangText(rec.Message.Content), p.seq, p.seen)...)
	}
}

func (p *bangParser) finish() bangTurn {
	p.turn.Items = []bangItem{}
	for i, c := range p.cands {
		if len(p.turn.Items) >= bangMaxItems {
			p.turn.Omitted = len(p.cands) - i
			break
		}
		if c.dangling || !bangSafe(c.command, c.multiline) {
			p.turn.Rejected++
			continue
		}
		p.turn.Items = append(p.turn.Items, bangItem{
			Index: len(p.turn.Items), Command: c.command, Multiline: c.multiline,
			Ran: bangRanAfter(p.inputs, c.seq, c.command),
		})
	}
	return p.turn
}

func bangRanAfter(inputs []bangInputSeen, seq int, command string) bool {
	want := bangNormalize(command)
	for _, in := range inputs {
		if in.seq > seq && (bangNormalize(in.cmd) == want || bangNormalize(html.UnescapeString(in.cmd)) == want) {
			return true
		}
	}
	return false
}

func bangNormalize(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

type bangExtractor struct {
	seq  int
	seen map[string]bool
	out  []bangCand
}

func (x *bangExtractor) add(cmd string, multiline bool) {
	if cmd == "" || cmd == bangPlaceholder || x.seen[cmd] {
		return
	}
	x.seen[cmd] = true
	x.out = append(x.out, bangCand{command: cmd, multiline: multiline, seq: x.seq, dangling: bangContinues(cmd)})
}

func (x *bangExtractor) inline(line string) {
	for _, span := range bangInlineSpans(line) {
		if rest, ok := strings.CutPrefix(span, "! "); ok {
			x.add(strings.TrimSpace(rest), false)
		}
	}
}

func (x *bangExtractor) fenced(lines []string, i int, fence string) int {
	rest, ok := strings.CutPrefix(strings.TrimLeft(lines[i], " \t"), "! ")
	if !ok {
		return i
	}
	cmd, next := bangJoinContinued(rest, lines, i+1, fence)
	body, end := bangBody(lines, next, fence)
	if body != "" {
		x.add(strings.TrimSpace(cmd)+"\n"+body, true)
	} else {
		x.add(strings.TrimSpace(cmd), false)
	}
	return end - 1
}

func bangExtract(text string, seq int, seen map[string]bool) []bangCand {
	x := bangExtractor{seq: seq, seen: seen}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	fence := ""
	for i := 0; i < len(lines); i++ {
		if marker := bangFenceMarker(lines[i]); marker != "" {
			fence = bangFenceNext(fence, marker, lines[i])
			continue
		}
		if fence == "" {
			x.inline(lines[i])
			continue
		}
		i = x.fenced(lines, i, fence)
	}
	return x.out
}

func bangFenceNext(fence, marker, line string) string {
	switch {
	case fence == "":
		return marker
	case bangFenceCloses(line, fence):
		return ""
	}
	return fence
}

func bangFenceMarker(line string) string {
	t := strings.TrimLeft(line, " ")
	if len(line)-len(t) > 3 || len(t) < 3 || (t[0] != '`' && t[0] != '~') {
		return ""
	}
	n := 0
	for n < len(t) && t[n] == t[0] {
		n++
	}
	if n < 3 {
		return ""
	}
	return t[:n]
}

func bangFenceCloses(line, marker string) bool {
	t := strings.TrimSpace(line)
	return len(t) >= len(marker) && strings.Trim(t, marker[:1]) == "" && t[0] == marker[0]
}

func bangJoinContinued(first string, lines []string, next int, fence string) (string, int) {
	cmd := first
	for bangContinues(cmd) && next < len(lines) && !bangFenceCloses(lines[next], fence) {
		cmd = strings.TrimSuffix(cmd, "\\") + lines[next]
		next++
	}
	return cmd, next
}

func bangContinues(s string) bool {
	n := len(s) - len(strings.TrimRight(s, "\\"))
	return n%2 == 1
}

func bangBody(lines []string, from int, fence string) (body string, end int) {
	end = from
	for end < len(lines) && !bangFenceCloses(lines[end], fence) &&
		!strings.HasPrefix(strings.TrimLeft(lines[end], " \t"), "! ") {
		end++
	}
	return strings.TrimRight(strings.Join(lines[from:end], "\n"), " \t\n"), end
}

func bangInlineSpans(line string) []string {
	var spans []string
	for i := 0; i < len(line); {
		if line[i] != '`' {
			i++
			continue
		}
		n := bangRunLen(line, i)
		j := bangFindRun(line, i+n, n)
		if j < 0 {
			i += n
			continue
		}
		spans = append(spans, bangSpanContent(line[i+n:j]))
		i = j + n
	}
	return spans
}

func bangFindRun(line string, from, n int) int {
	for j := from; j < len(line); {
		if line[j] != '`' {
			j++
			continue
		}
		m := bangRunLen(line, j)
		if m == n {
			return j
		}
		j += m
	}
	return -1
}

func bangSpanContent(content string) string {
	if len(content) > 2 && content[0] == ' ' && content[len(content)-1] == ' ' && strings.TrimSpace(content) != "" {
		return content[1 : len(content)-1]
	}
	return content
}

func bangRunLen(s string, i int) int {
	n := 0
	for i+n < len(s) && s[i+n] == '`' {
		n++
	}
	return n
}

func bangSafe(cmd string, multiline bool) bool {
	if len(cmd) > bangMaxCommandBytes || !utf8.ValidString(cmd) ||
		strings.Contains(cmd, "[200~") || strings.Contains(cmd, "[201~") {
		return false
	}
	for _, r := range cmd {
		if r == '\t' || (r == '\n' && multiline) {
			continue
		}
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp,
			unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point) {
			return false
		}
	}
	return true
}
