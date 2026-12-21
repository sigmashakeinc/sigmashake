package emergency

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"
)

const (
	ReasonPrompt      = "prompt"
	ReasonCommandArgs = "command-args"
)

var (
	initialWindow int64 = 2 << 20
	maxChunk      int64 = 4 << 20
)

type Prompt struct {
	Key        string
	At         time.Time
	Reason     string
	Hash       string
	Match      bool
	MatchLines []string
}

func MatchLineHashes(text string) []string {
	var out []string
	for _, line := range strings.Split(StripPasted(text), "\n") {
		if strings.TrimSpace(line) != "" && Match(line) {
			out = append(out, TextHash(line))
		}
	}
	return out
}

func TextHash(text string) string {
	norm := strings.Join(strings.Fields(text), " ")
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:16])
}

type record struct {
	Type                    string          `json:"type"`
	UUID                    string          `json:"uuid"`
	Timestamp               string          `json:"timestamp"`
	IsMeta                  bool            `json:"isMeta"`
	IsSidechain             bool            `json:"isSidechain"`
	IsCompactSummary        bool            `json:"isCompactSummary"`
	IsVisibleInTranscript   bool            `json:"isVisibleInTranscriptOnly"`
	AgentID                 string          `json:"agentId"`
	SourceToolAssistantUUID string          `json:"sourceToolAssistantUUID"`
	ToolUseResult           json.RawMessage `json:"toolUseResult"`
	Origin                  json.RawMessage `json:"origin"`
	TurnOrigin              string          `json:"turnOrigin"`
	PromptSource            string          `json:"promptSource"`
	Message                 struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

var systemTags = []string{
	"<local-command-", "<bash-", "<task-notification", "<system-", "<command-stdout",
	"<command-stderr", "<user-prompt-submit-hook", "<ide_", "<new-diagnostics", "[Request interrupted",
}

func ScanPrompts(data []byte) []Prompt {
	var out []Prompt
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		if p, ok := promptOf(line); ok {
			out = append(out, p)
		}
	}
	return out
}

func promptOf(line []byte) (Prompt, bool) {
	if !bytes.Contains(line, []byte(`"type":"user"`)) || bytes.Contains(line, []byte(`"toolUseResult"`)) {
		return Prompt{}, false
	}
	rec, ok := humanRecord(line)
	if !ok {
		return Prompt{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, rec.Timestamp)
	if err != nil {
		return Prompt{}, false
	}
	text, reason, ok := operatorText(rec)
	if !ok {
		return Prompt{}, false
	}
	hash := TextHash(text)
	key := rec.UUID
	if key == "" {
		key = "t" + at.UTC().Format("20060102T150405.000000000") + "-" + hash[:8]
	}
	return Prompt{
		Key: key, At: at, Reason: reason, Hash: hash,
		Match: Match(StripPasted(text)), MatchLines: MatchLineHashes(text),
	}, true
}

func HumanRecord(line []byte) (uuid, ts string, ok bool) {
	rec, ok := humanRecord(line)
	if !ok {
		return "", "", false
	}
	return rec.UUID, rec.Timestamp, true
}

func humanRecord(line []byte) (*record, bool) {
	var rec record
	if json.Unmarshal(line, &rec) != nil || !operatorRecord(&rec) {
		return nil, false
	}
	return &rec, true
}

func operatorRecord(rec *record) bool {
	return rec.Type == "user" && !flaggedRecord(rec) && !toolOrSubagent(rec) && humanOrigin(rec)
}

func flaggedRecord(rec *record) bool {
	return rec.IsMeta || rec.IsSidechain || rec.IsCompactSummary || rec.IsVisibleInTranscript
}

func toolOrSubagent(rec *record) bool {
	return rec.AgentID != "" || rec.SourceToolAssistantUUID != "" ||
		(len(rec.ToolUseResult) > 0 && string(rec.ToolUseResult) != "null")
}

func humanOrigin(rec *record) bool {
	if kind, present := originKind(rec.Origin); present && kind != "human" {
		return false
	}
	if rec.TurnOrigin != "" && rec.TurnOrigin != "human" {
		return false
	}
	return rec.PromptSource != "system"
}

func originKind(raw json.RawMessage) (kind string, present bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false
	}
	var obj struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Kind != "" {
		return obj.Kind, true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	return "unknown", true
}

func operatorText(rec *record) (text, reason string, ok bool) {
	var raw string
	if json.Unmarshal(rec.Message.Content, &raw) == nil {
		return classifyText(raw)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(rec.Message.Content, &blocks) != nil {
		return "", "", false
	}
	var parts []string
	reason = ReasonPrompt
	for _, b := range blocks {
		switch b.Type {
		case "tool_result":
			return "", "", false
		case "text":
			t, r, keep := classifyText(b.Text)
			if !keep {
				continue
			}
			if r == ReasonCommandArgs {
				reason = r
			}
			parts = append(parts, t)
		}
	}
	if len(parts) == 0 {
		return "", "", false
	}
	return strings.Join(parts, "\n"), reason, true
}

func classifyText(s string) (text, reason string, ok bool) {
	t := strings.TrimSpace(s)
	if t == "" {
		return "", "", false
	}
	if strings.HasPrefix(t, "<command-name>") || strings.HasPrefix(t, "<command-message>") {
		return tagText(t, "command-args"), ReasonCommandArgs, true
	}
	for _, tag := range systemTags {
		if strings.HasPrefix(t, tag) {
			return "", "", false
		}
	}
	return s, ReasonPrompt, true
}

func tagText(s, tag string) string {
	_, rest, found := strings.Cut(s, "<"+tag+">")
	if !found {
		return ""
	}
	v, _, _ := strings.Cut(rest, "</"+tag+">")
	return strings.TrimSpace(v)
}

type Tail struct {
	path string
	off  int64
	init bool
	skip bool
}

func (t *Tail) Read(path string) (data []byte, mod time.Time, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, time.Time{}, false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return nil, time.Time{}, false
	}
	t.sync(path, fi.Size())
	data, ok = t.readNew(f, fi.Size())
	return data, fi.ModTime(), ok
}

func (t *Tail) sync(path string, size int64) {
	if path != t.path || size < t.off || !t.init {
		t.path, t.init = path, true
		t.off = max(size-initialWindow, 0)
		t.skip = t.off > 0
	}
}

func (t *Tail) readNew(f *os.File, size int64) ([]byte, bool) {
	if size == t.off {
		return nil, true
	}
	buf := make([]byte, min(size-t.off, maxChunk))
	got, err := f.ReadAt(buf, t.off)
	if err != nil && err != io.EOF {
		return nil, false
	}
	buf = t.dropPartialHead(buf[:got])
	end := bytes.LastIndexByte(buf, '\n')
	if end < 0 {
		if int64(got) >= maxChunk {
			t.off += int64(got)
			t.skip = true
		}
		return nil, true
	}
	t.off += int64(got - len(buf) + end + 1)
	return buf[:end+1], true
}

func (t *Tail) dropPartialHead(buf []byte) []byte {
	if !t.skip {
		return buf
	}
	i := bytes.IndexByte(buf, '\n')
	if i < 0 {
		return buf[:0]
	}
	t.skip = false
	return buf[i+1:]
}
