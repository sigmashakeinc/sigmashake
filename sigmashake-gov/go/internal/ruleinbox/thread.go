package ruleinbox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
)

const (
	SidecarSuffix = ".thread.jsonl"

	MaxSidecarBytes  = 256 << 10
	MaxThreadLines   = 200
	MaxMessageRunes  = 4000
	MaxNameRunes     = 64
	MaxEvidenceItems = 10
	MaxEvidenceRunes = 300

	maxHeaderLines = 20
	maxLastRunes   = 160

	RoleAgent = "agent"
	RoleSSG   = "ssg"

	ssgAuthor    = "SSG"
	defaultActor = "agent"
)

type Message struct {
	ID       string   `json:"id"`
	Author   string   `json:"author"`
	Role     string   `json:"role"`
	Run      string   `json:"run,omitempty"`
	TS       int64    `json:"ts"`
	Text     string   `json:"text"`
	Evidence []string `json:"evidence,omitempty"`
	SHA      string   `json:"sha,omitempty"`
	Stale    bool     `json:"stale,omitempty"`
}

type ThreadInfo struct {
	Count int      `json:"count"`
	Last  *Message `json:"last,omitempty"`
}

type Thread struct {
	Messages []Message `json:"messages"`
	Merged   int       `json:"merged,omitempty"`
}

type sidecarLine struct {
	Author   string          `json:"author"`
	Run      string          `json:"run"`
	Ts       json.RawMessage `json:"ts"`
	Text     string          `json:"text"`
	Evidence []string        `json:"evidence"`
	SHA      string          `json:"sha"`
}

func sidecarPath(source string) string { return source + SidecarSuffix }

func cleanText(s string, maxRunes int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' {
			return -1
		}
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	return cutRunes(secretmask.Mask(strings.TrimSpace(s)), maxRunes)
}

func cleanLine(s string, maxRunes int) string {
	return strings.Join(strings.Fields(cleanText(s, maxRunes)), " ")
}

func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func parseTS(raw json.RawMessage) (ms int64, ok bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || string(t) == "null" {
		return 0, true
	}
	var s string
	if json.Unmarshal(t, &s) == nil {
		if when, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return when.UnixMilli(), true
		}
		return 0, false
	}
	f, err := strconv.ParseFloat(string(t), 64)
	if err != nil || f < 0 {
		return 0, false
	}
	if f < 1e11 {
		f *= 1000
	}
	return int64(f), true
}

type fileThread struct {
	msgs    []Message
	skipped int
	mtime   int64
}

func messageID(role, source string, n int, ts int64, text string) string {
	return shaHex([]byte(role + "|" + source + "|" + strconv.Itoa(n) + "|" + strconv.FormatInt(ts, 10) + "|" + text))[:12]
}

func readSidecar(source, fileSHA string, createdAt int64, header []string) fileThread {
	var ft fileThread
	data, mtime, truncated := readCapped(sidecarPath(source))
	ft.mtime = mtime
	if truncated {
		ft.skipped++
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if len(ft.msgs) >= MaxThreadLines {
			ft.skipped++
			continue
		}
		m, ok := parseSidecarLine(line, source, fileSHA, len(ft.msgs), mtime)
		if !ok {
			ft.skipped++
			continue
		}
		ft.msgs = append(ft.msgs, m)
	}
	if len(ft.msgs) == 0 {
		if m, ok := headerMessage(source, fileSHA, createdAt, header); ok {
			ft.msgs = append(ft.msgs, m)
		}
	}
	return ft
}

var afterCappedLstat = func(string) {}

func readSafe(path string, limit int) ([]byte, os.FileInfo, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	afterCappedLstat(path)
	f, err := openReadNoBlock(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	if fi2, serr := f.Stat(); serr != nil || !fi2.Mode().IsRegular() || !os.SameFile(fi, fi2) {
		return nil, nil, fmt.Errorf("%s changed while it was opened", filepath.Base(path))
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, nil, err
	}
	return data, fi, nil
}

func readCapped(path string) (data []byte, mtimeMs int64, truncated bool) {
	data, fi, err := readSafe(path, MaxSidecarBytes)
	if err != nil {
		return nil, 0, false
	}
	mtimeMs = fi.ModTime().UnixMilli()
	if len(data) > MaxSidecarBytes {
		data = data[:MaxSidecarBytes]
		if i := bytes.LastIndexByte(data, '\n'); i >= 0 {
			data = data[:i]
		} else {
			data = nil
		}
		truncated = true
	}
	return data, mtimeMs, truncated
}

func parseSidecarLine(line []byte, source, fileSHA string, n int, mtime int64) (Message, bool) {
	var raw sidecarLine
	if err := json.Unmarshal(line, &raw); err != nil {
		return Message{}, false
	}
	ts, ok := parseTS(raw.Ts)
	text := cleanText(raw.Text, MaxMessageRunes)
	if !ok || text == "" {
		return Message{}, false
	}
	limit := time.Now().UnixMilli()
	if mtime > 0 && mtime < limit {
		limit = mtime
	}
	if ts == 0 || ts > limit {
		ts = limit
	}
	m := Message{
		Author: agentAuthor(cleanLine(raw.Author, MaxNameRunes)), Role: RoleAgent,
		Run: cleanLine(raw.Run, MaxNameRunes), TS: ts, Text: text,
		SHA: cleanLine(raw.SHA, MaxNameRunes),
	}
	m.Evidence = cleanEvidence(raw.Evidence)
	m.Stale = m.SHA != "" && m.SHA != fileSHA
	m.ID = messageID(RoleAgent, source, n, ts, text)
	return m, true
}

func cleanEvidence(in []string) []string {
	var out []string
	for _, e := range in {
		if len(out) >= MaxEvidenceItems {
			break
		}
		if e = cleanLine(e, MaxEvidenceRunes); e != "" {
			out = append(out, e)
		}
	}
	return out
}

var reservedAuthors = map[string]bool{
	"ssg": true, "sigmashake": true, "operator": true, "you": true, "admin": true, "system": true,
}

const (
	claimedPrefix  = defaultActor + " (claimed: "
	maxAuthorRunes = 80
)

func agentAuthor(name string) string {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return defaultActor
	case hasReservedToken(name):
		room := maxAuthorRunes - utf8.RuneCountInString(claimedPrefix) - 1
		return claimedPrefix + cutRunes(name, room) + ")"
	}
	return name
}

func hasReservedToken(name string) bool {
	toks := strings.FieldsFunc(foldName(name), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, t := range toks {
		if reservedAuthors[t] {
			return true
		}
	}
	return false
}

func foldName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Cf, r):
			continue
		case r >= 0xFF01 && r <= 0xFF5E:
			r -= 0xFEE0
		case r >= 0x1D400 && r < 0x1D6A4:
			if n := (r - 0x1D400) % 52; n < 26 {
				r = 'A' + n
			} else {
				r = 'a' + n - 26
			}
		case r >= 0x1D7CE && r <= 0x1D7FF:
			r = '0' + (r-0x1D7CE)%10
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

func headerMessage(source, fileSHA string, createdAt int64, header []string) (Message, bool) {
	text := cleanText(strings.Join(header, "\n"), MaxMessageRunes)
	if text == "" {
		return Message{}, false
	}
	return Message{
		ID:     messageID(RoleAgent, source, 0, createdAt, text),
		Author: defaultActor, Role: RoleAgent, TS: createdAt, Text: text, SHA: "",
	}, true
}

func headerOf(lines []string) []string {
	var out []string
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		if !strings.HasPrefix(t, "#") {
			break
		}
		if !isBlockComment(t) {
			continue
		}
		if body := strings.TrimSpace(strings.TrimLeft(t, "# \t")); body != "" {
			if body = cleanText(body, MaxEvidenceRunes); body != "" {
				out = append(out, body)
			}
		}
		if len(out) >= maxHeaderLines {
			break
		}
	}
	return out
}

func ssgMessage(p *Proposal, n int, ts int64, text string) Message {
	return Message{
		ID: messageID(RoleSSG, p.Source, n, ts, text), Author: ssgAuthor,
		Role: RoleSSG, TS: ts, Text: text,
	}
}

func triageText(p *Proposal) string {
	var s string
	switch p.Status {
	case StatusPending:
		if p.BulkSafe {
			s = "This rule is bulk safe. You can install it with other bulk safe rules."
		} else {
			s = "This rule installs one at a time."
			if p.BulkWhy != "" {
				s += " Reason: " + p.BulkWhy
			}
		}
	case StatusNeedsTarget:
		s = "This rule needs a target file. " + p.Error
	case StatusInvalid:
		s = "This file cannot be installed. " + p.Error
	}
	if p.SupersededBy != "" {
		s += " A newer proposal for the same target replaces this one."
	}
	return cleanText(s, MaxMessageRunes)
}

func ssgMessages(p *Proposal, skipped int, skipTS int64) []Message {
	var out []Message
	add := func(ts int64, text string) {
		if text != "" {
			out = append(out, ssgMessage(p, len(out), ts, text))
		}
	}
	add(p.CreatedAt, "Added to the inbox.")
	add(p.CreatedAt, triageText(p))
	if len(p.Risk.Why) > 0 {
		add(p.CreatedAt, cleanText("Risk check: "+strings.Join(p.Risk.Why, " "), MaxMessageRunes))
	}
	if n := len(p.dups); n > 0 {
		ts := p.CreatedAt
		for _, d := range p.dups {
			ts = max(ts, d.CreatedAt)
		}
		noun := "proposals"
		if n == 1 {
			noun = "proposal"
		}
		add(ts, fmt.Sprintf("%d duplicate %s merged.", n, noun))
	}
	if skipped > 0 {
		add(max(skipTS, p.CreatedAt), fmt.Sprintf("%d lines of the thread file were skipped.", skipped))
	}
	return out
}

func buildThread(p *Proposal) Thread {
	files := []fileThread{readSidecar(p.Source, p.SHA, p.CreatedAt, p.header)}
	for _, d := range p.dups {
		files = append(files, readSidecar(d.Source, d.SHA, d.CreatedAt, d.header))
	}
	var agent []Message
	skipped, skipTS := 0, int64(0)
	for _, ft := range files {
		//goperf:ignore GP003 each file adds a variable number of messages, and a nil agent list is kept for an empty thread
		agent = append(agent, ft.msgs...)
		skipped += ft.skipped
		skipTS = max(skipTS, ft.mtime)
	}
	ssg := ssgMessages(p, skipped, skipTS)
	agent, ssg = capThread(p, agent, ssg)
	msgs := append(agent, ssg...)
	sort.SliceStable(msgs, func(i, j int) bool { return msgs[i].TS < msgs[j].TS })
	return Thread{Messages: msgs, Merged: len(p.dups)}
}

func capThread(p *Proposal, agent, ssg []Message) ([]Message, []Message) {
	if len(agent)+len(ssg) <= MaxThreadLines {
		return agent, ssg
	}
	sort.SliceStable(agent, func(i, j int) bool { return agent[i].TS < agent[j].TS })
	room := max(MaxThreadLines-len(ssg)-1, 0)
	dropped := len(agent) - room
	agent = agent[dropped:]
	ts := p.CreatedAt
	if len(agent) > 0 {
		ts = agent[0].TS - 1
	}
	note := fmt.Sprintf("%d older messages not shown.", dropped)
	return agent, append(ssg, ssgMessage(p, len(ssg), ts, note))
}

func infoOf(t Thread) ThreadInfo {
	info := ThreadInfo{Count: len(t.Messages)}
	if len(t.Messages) > 0 {
		last := t.Messages[len(t.Messages)-1]
		last.Text = cutRunes(last.Text, maxLastRunes)
		last.Evidence = nil
		info.Last = &last
	}
	return info
}

func ThreadOf(cfg Config, id string) (Thread, error) {
	mu.Lock()
	defer mu.Unlock()
	all, err := scanLocked(cfg)
	if err != nil {
		return Thread{}, errf(CodeIO, "%v", err)
	}
	for i := range all {
		if all[i].ID == id {
			return buildThread(&all[i]), nil
		}
	}
	return Thread{}, errf(CodeNotFound, "unknown proposal %s", id)
}
