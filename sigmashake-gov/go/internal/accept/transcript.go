package accept

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	transcriptTailBytes = 4 << 20
	transcriptCacheMax  = 256
	maxSubagentFiles    = 64
)

type pendingCall struct {
	id        string
	name      string
	input     map[string]any
	at        time.Time
	turnStart time.Time
	turn      int
	stale     bool
	side      bool
}

type transcriptStamp struct {
	path string
	size int64
	mod  time.Time
}

type transcriptScan struct {
	calls      []pendingCall
	unreadable bool
}

type transcriptEntry struct {
	stamp transcriptStamp
	scan  transcriptScan
}

type transcriptCache struct {
	mu      sync.Mutex
	entries map[string]transcriptEntry
}

func (c *transcriptCache) get(key string, stamp transcriptStamp) (transcriptScan, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ent, ok := c.entries[key]; ok && ent.stamp == stamp {
		return ent.scan, true
	}
	return transcriptScan{}, false
}

func (c *transcriptCache) put(key string, stamp transcriptStamp, scan transcriptScan) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || len(c.entries) >= transcriptCacheMax {
		c.entries = map[string]transcriptEntry{}
	}
	c.entries[key] = transcriptEntry{stamp: stamp, scan: scan}
}

type transcriptLine struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	Timestamp   string `json:"timestamp"`
	Message     struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type transcriptBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
}

func transcriptPathOf(v terminal.AcceptView) (string, bool) {
	cfg := v.ClaudeConfigDir
	if cfg == "" || !filepath.IsAbs(cfg) || !terminal.ValidAgentSessionID(v.ClaudeSessionID) {
		return "", false
	}
	root := filepath.Join(cfg, "projects")
	dirs, err := os.ReadDir(root)
	if err != nil {
		return "", false
	}
	found := ""
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		p := filepath.Join(root, d.Name(), v.ClaudeSessionID+".jsonl")
		fi, err := os.Lstat(p)
		if err != nil {
			continue
		}
		if !fi.Mode().IsRegular() || found != "" {
			return "", false
		}
		found = p
	}
	return found, found != ""
}

func subagentFilesOf(mainPath, sessionID string) ([]string, bool) {
	dir := filepath.Join(filepath.Dir(mainPath), sessionID, "subagents")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	var files []string
	for _, ent := range entries {
		if !strings.HasSuffix(ent.Name(), ".jsonl") {
			continue
		}
		if !ent.Type().IsRegular() {
			return nil, false
		}
		if len(files) >= maxSubagentFiles {
			return nil, false
		}
		files = append(files, filepath.Join(dir, ent.Name()))
	}
	return files, true
}

func readTranscriptTail(path string) ([]byte, transcriptStamp, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, transcriptStamp{}, false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return nil, transcriptStamp{}, false
	}
	stamp := transcriptStamp{path: path, size: fi.Size(), mod: fi.ModTime()}
	buf, ok := tailBuf(f, fi.Size())
	if !ok {
		return nil, stamp, false
	}
	return buf, stamp, true
}

func tailBuf(f *os.File, size int64) ([]byte, bool) {
	from := int64(0)
	if size > transcriptTailBytes {
		from = size - transcriptTailBytes
	}
	buf := make([]byte, size-from)
	if _, err := f.ReadAt(buf, from); err != nil && err != io.EOF {
		return nil, false
	}
	if len(buf) > 0 && buf[len(buf)-1] != '\n' {
		return nil, false
	}
	if from > 0 {
		return dropPartialHead(buf)
	}
	return buf, true
}

func dropPartialHead(buf []byte) ([]byte, bool) {
	cut := bytes.IndexByte(buf, '\n')
	if cut < 0 {
		return nil, false
	}
	return buf[cut+1:], true
}

func transcriptTime(stamp string) time.Time {
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return time.Time{}
	}
	return at
}

type transcriptScanner struct {
	side      bool
	scan      transcriptScan
	calls     []pendingCall
	answered  map[string]bool
	listed    map[string]bool
	turnStart time.Time
	prompts   int
}

func scanTranscript(data []byte, side bool) transcriptScan {
	s := &transcriptScanner{side: side, answered: map[string]bool{}, listed: map[string]bool{}}
	for _, raw := range bytes.Split(data, []byte{'\n'}) {
		s.feed(raw)
	}
	return s.finish()
}

func mentionsToolBlock(raw []byte) bool {
	return bytes.Contains(raw, []byte(`"tool_use"`)) || bytes.Contains(raw, []byte(`"tool_result"`))
}

func isPromptLine(line transcriptLine, blocksOK bool, blocks []transcriptBlock) bool {
	return line.Type == "user" && !line.IsSidechain && !(blocksOK && onlyToolResults(blocks))
}

func (s *transcriptScanner) feed(raw []byte) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return
	}
	var line transcriptLine
	if json.Unmarshal(raw, &line) != nil {
		if mentionsToolBlock(raw) {
			s.scan.unreadable = true
		}
		return
	}
	if line.Type == "user" {
		s.turnStart = transcriptTime(line.Timestamp)
	}
	var blocks []transcriptBlock
	blocksOK := json.Unmarshal(line.Message.Content, &blocks) == nil
	if isPromptLine(line, blocksOK, blocks) {
		s.prompts++
	}
	if !blocksOK {
		return
	}
	for _, b := range blocks {
		s.take(b, line)
	}
}

func (s *transcriptScanner) listable(b transcriptBlock, line transcriptLine) bool {
	return b.Type == "tool_use" && b.ID != "" && line.Type == "assistant" && !s.listed[b.ID]
}

func (s *transcriptScanner) take(b transcriptBlock, line transcriptLine) {
	switch {
	case b.Type == "tool_result" && b.ToolUseID != "":
		s.answered[b.ToolUseID] = true
	case s.listable(b, line):
		s.listed[b.ID] = true
		c := newPendingCall(b, line.Timestamp)
		c.turnStart = s.turnStart
		c.turn = s.prompts
		c.side = s.side || line.IsSidechain
		s.calls = append(s.calls, c)
	}
}

func (s *transcriptScanner) finish() transcriptScan {
	for _, c := range s.calls {
		if !s.answered[c.id] {
			c.stale = c.turn < s.prompts
			s.scan.calls = append(s.scan.calls, c)
		}
	}
	return s.scan
}

func onlyToolResults(blocks []transcriptBlock) bool {
	if len(blocks) == 0 {
		return false
	}
	for _, b := range blocks {
		if b.Type != "tool_result" {
			return false
		}
	}
	return true
}

func newPendingCall(b transcriptBlock, stamp string) pendingCall {
	c := pendingCall{id: b.ID, name: b.Name, at: transcriptTime(stamp)}
	var in map[string]any
	if json.Unmarshal(b.Input, &in) == nil {
		c.input = in
	}
	return c
}

func (e *Engine) scanTranscriptFile(path string, side bool) (transcriptScan, bool) {
	fi, err := os.Stat(path)
	if err != nil {
		return transcriptScan{}, false
	}
	stamp := transcriptStamp{path: path, size: fi.Size(), mod: fi.ModTime()}
	if scan, ok := e.tcache.get(path, stamp); ok {
		return scan, true
	}
	data, read, ok := readTranscriptTail(path)
	if !ok {
		return transcriptScan{}, false
	}
	scan := scanTranscript(data, side)
	e.tcache.put(path, read, scan)
	return scan, true
}

func (e *Engine) pendingCalls(v terminal.AcceptView) ([]pendingCall, bool) {
	path, ok := transcriptPathOf(v)
	if !ok {
		return nil, false
	}
	subs, ok := subagentFilesOf(path, v.ClaudeSessionID)
	if !ok {
		return nil, false
	}
	var calls []pendingCall
	for i, p := range append([]string{path}, subs...) {
		scan, ok := e.scanTranscriptFile(p, i > 0)
		if !ok || scan.unreadable {
			return nil, false
		}
		calls = append(calls, scan.calls...)
	}
	return calls, true
}
