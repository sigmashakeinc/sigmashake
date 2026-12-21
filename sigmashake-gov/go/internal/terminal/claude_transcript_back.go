package terminal

import (
	"bytes"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"os"
	"sync"
	"time"
)

const (
	claudeTranscriptBackMax   = 32 << 20
	claudeTranscriptBackChunk = 1 << 20
)

type claudeTranscriptStampOf struct {
	size    int64
	modNano int64
}

var (
	claudeTranscriptBack  = readClaudeTranscriptBack
	claudeTranscriptStamp = stampClaudeTranscript
)

func readClaudeTranscriptBack(claudeHome, sid, path string, visit func(line []byte) bool) bool {
	if path == "" {
		path = claudeTranscriptPathOf(claudeHome, sid)
		if path == "" {
			return true
		}
	}
	f, err := os.Open(path)
	if err != nil {
		claudeTranscriptPaths.Delete(claudeHome + "|" + sid)
		return false
	}
	defer f.Close()
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return false
	}
	return claudeScanLinesBack(f, end, visit)
}

func claudeScanLinesBack(r io.ReaderAt, end int64, visit func(line []byte) bool) bool {
	return claudeScanLinesBackSized(r, end, claudeTranscriptBackChunk, claudeTranscriptBackMax, visit)
}

func claudeScanLinesBackSized(r io.ReaderAt, end, chunk, limit int64, visit func(line []byte) bool) bool {
	return claudeScanLinesBackStats(r, end, chunk, limit, visit, nil)
}

type claudeScanStats struct {
	allocated int64
}

func claudeScanLinesBackStats(r io.ReaderAt, end, chunk, limit int64, visit func(line []byte) bool, st *claudeScanStats) bool {
	s := &claudeScanLinesBackState{visit: visit, st: st}
	read := int64(0)
	for off := end; off > 0; {
		if read >= limit {
			return false
		}
		n := min(chunk, off)
		off -= n
		claudeScanLinesBackStatsCount(st, n)
		buf := make([]byte, n)
		if _, err := r.ReadAt(buf, off); err != nil && !errors.Is(err, io.EOF) {
			return false
		}
		read += n
		rest, more := claudeScanLinesBackStatsLines(s, buf)
		if !more {
			return true
		}
		claudeScanLinesBackStatsKeep(s, rest)
		if s.pendingLen > limit {
			return false
		}
	}
	claudeScanLinesBackStatsEmit(s, nil)
	return true
}

type claudeScanLinesBackState struct {
	pending    [][]byte
	pendingLen int64
	visit      func(line []byte) bool
	st         *claudeScanStats
}

func claudeScanLinesBackStatsCount(st *claudeScanStats, n int64) {
	if st != nil {
		st.allocated += n
	}
}

func claudeScanLinesBackStatsLines(s *claudeScanLinesBackState, buf []byte) ([]byte, bool) {
	for {
		i := bytes.LastIndexByte(buf, '\n')
		if i < 0 {
			return buf, true
		}
		if !claudeScanLinesBackStatsEmit(s, buf[i+1:]) {
			return buf, false
		}
		buf = buf[:i]
	}
}

func claudeScanLinesBackStatsKeep(s *claudeScanLinesBackState, rest []byte) {
	if len(rest) > 0 {
		s.pending = append([][]byte{rest}, s.pending...)
		s.pendingLen += int64(len(rest))
	}
}

func claudeScanLinesBackStatsEmit(s *claudeScanLinesBackState, head []byte) bool {
	line := claudeScanLinesBackStatsJoin(s, head)
	line = bytes.TrimSuffix(line, []byte{'\r'})
	if len(bytes.TrimSpace(line)) == 0 {
		return true
	}
	return s.visit(line)
}

func claudeScanLinesBackStatsJoin(s *claudeScanLinesBackState, head []byte) []byte {
	if len(s.pending) == 0 {
		return head
	}
	claudeScanLinesBackStatsCount(s.st, int64(len(head))+s.pendingLen)
	line := make([]byte, 0, int64(len(head))+s.pendingLen)
	line = append(line, head...)
	for _, p := range s.pending {
		line = append(line, p...)
	}
	s.pending, s.pendingLen = nil, 0
	return line
}

var claudeTranscriptPaths sync.Map

type claudeTranscriptPath struct {
	path    string
	foundAt time.Time
}

const claudeTranscriptPathTTL = time.Minute

func claudeTranscriptPathOf(claudeHome, sid string) string {
	key := claudeHome + "|" + sid
	if v, ok := claudeTranscriptPaths.Load(key); ok {
		if c, _ := v.(claudeTranscriptPath); time.Since(c.foundAt) < claudeTranscriptPathTTL {
			return c.path
		}
	}
	path := findClaudeTranscript(claudeHome, sid)
	if path == "" {
		claudeTranscriptPaths.Delete(key)
		return ""
	}
	claudeTranscriptPaths.Store(key, claudeTranscriptPath{path: path, foundAt: time.Now()})
	return path
}

func stampClaudeTranscript(claudeHome, sid string) (claudeTranscriptStampOf, string, bool) {
	path := claudeTranscriptPathOf(claudeHome, sid)
	if path == "" {
		return claudeTranscriptStampOf{}, "", false
	}
	fi, err := os.Stat(path)
	if err != nil {
		claudeTranscriptPaths.Delete(claudeHome + "|" + sid)
		return claudeTranscriptStampOf{}, "", false
	}
	return claudeTranscriptStampOf{size: fi.Size(), modNano: fi.ModTime().UnixNano()}, path, true
}

func claudeTranscriptStampOfBytes(b []byte) claudeTranscriptStampOf {
	h := fnv.New64a()
	_, _ = h.Write(b)
	return claudeTranscriptStampOf{size: int64(len(b)), modNano: int64(h.Sum64())}
}

type claudeTranscriptFacts struct {
	typ       string
	at        time.Time
	sidechain bool
	apiError  bool
	synthetic bool
	prompt    bool
}

func claudeReadTranscriptFacts(line []byte) (claudeTranscriptFacts, bool) {
	var f claudeTranscriptFacts
	var message []byte
	meta := false
	ok := claudeJSONTopFields(line, func(key string, val []byte) {
		claudeReadTranscriptFactsTop(&f, &meta, &message, key, val)
	})
	if !ok {
		return f, false
	}
	if len(message) > 0 {
		claudeJSONTopFields(message, func(key string, val []byte) {
			claudeReadTranscriptFactsMessage(&f, meta, key, val)
		})
	}
	return f, true
}

func claudeReadTranscriptFactsTop(f *claudeTranscriptFacts, meta *bool, message *[]byte, key string, val []byte) {
	switch key {
	case "type":
		_ = json.Unmarshal(val, &f.typ)
	case "timestamp":
		claudeReadTranscriptFactsTime(f, val)
	case "isSidechain":
		_ = json.Unmarshal(val, &f.sidechain)
	case "isApiErrorMessage":
		_ = json.Unmarshal(val, &f.apiError)
	case "isMeta", "isCompactSummary", "isVisibleInTranscriptOnly":
		if claudeReadTranscriptFactsFlag(val) {
			*meta = true
		}
	case "message":
		*message = val
	}
}

func claudeReadTranscriptFactsTime(f *claudeTranscriptFacts, val []byte) {
	var ts string
	if json.Unmarshal(val, &ts) != nil {
		return
	}
	if at, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		f.at = at
	}
}

func claudeReadTranscriptFactsFlag(val []byte) bool {
	var b bool
	return json.Unmarshal(val, &b) == nil && b
}

func claudeReadTranscriptFactsMessage(f *claudeTranscriptFacts, meta bool, key string, val []byte) {
	switch key {
	case "model":
		var m string
		if json.Unmarshal(val, &m) == nil && m == "<synthetic>" {
			f.synthetic = true
		}
	case "content":
		if f.typ == "user" && !meta {
			f.prompt = claudeContentIsPrompt(val)
		}
	}
}

func claudeContentIsPrompt(val []byte) bool {
	val = bytes.TrimSpace(val)
	if prompt, done := claudeContentIsPromptScalar(val); done {
		return prompt
	}
	text, result := false, false
	for i := 1; i < len(val); {
		i = jsonSkipSpace(val, i)
		if i >= len(val) || val[i] == ']' {
			break
		}
		end, ok := jsonSkipValue(val, i)
		if !ok {
			return false
		}
		t, r := claudeContentIsPromptBlock(val[i:end])
		text, result = text || t, result || r
		i = claudeContentIsPromptNext(val, end)
	}
	return text && !result
}

func claudeContentIsPromptScalar(val []byte) (prompt, done bool) {
	if len(val) == 0 {
		return false, true
	}
	if val[0] == '"' {
		return true, true
	}
	return false, val[0] != '['
}

func claudeContentIsPromptBlock(block []byte) (text, result bool) {
	claudeJSONTopFields(block, func(key string, v []byte) {
		if key != "type" {
			return
		}
		var t string
		_ = json.Unmarshal(v, &t)
		switch t {
		case "text", "image":
			text = true
		case "tool_result":
			result = true
		}
	})
	return text, result
}

func claudeContentIsPromptNext(val []byte, end int) int {
	i := jsonSkipSpace(val, end)
	if i < len(val) && val[i] == ',' {
		i++
	}
	return i
}

func claudeTranscriptTurnAfter(claudeHome, sid string, after time.Time) bool {
	found, complete := claudeTranscriptTurnAfterPath(claudeHome, sid, "", after)
	return found && complete
}

func claudeTranscriptTurnAfterPath(claudeHome, sid, path string, after time.Time) (found, complete bool) {
	replied, limited := false, false
	complete = claudeTranscriptBack(claudeHome, sid, path, func(line []byte) bool {
		f, ok := claudeReadTranscriptFacts(line)
		if !ok || f.at.IsZero() {
			return true
		}
		if !f.at.After(after) {
			return false
		}
		if f.sidechain {
			return true
		}
		if claudeTranscriptTurnAfterPathTurn(f, &replied, &limited) {
			found = true
			return false
		}
		return true
	})
	return found, complete
}

func claudeTranscriptTurnAfterPathTurn(f claudeTranscriptFacts, replied, limited *bool) bool {
	switch {
	case f.typ == "assistant" && f.apiError:
		*limited = true
	case f.typ == "assistant" && !f.synthetic:
		*replied = true
	case f.typ == "user" && f.prompt:
		if *replied && !*limited {
			return true
		}
		*replied, *limited = false, false
	}
	return false
}

func claudeTranscriptReplyAfter(claudeHome, sid, path string, after time.Time) (found, complete bool) {
	complete = claudeTranscriptBack(claudeHome, sid, path, func(line []byte) bool {
		f, ok := claudeReadTranscriptFacts(line)
		if !ok || f.at.IsZero() {
			return true
		}
		if !f.at.After(after) {
			return false
		}
		if f.typ == "assistant" && !f.sidechain && !f.apiError && !f.synthetic {
			found = true
			return false
		}
		return true
	})
	return found, complete
}

func claudeJSONTopFields(b []byte, visit func(key string, val []byte)) bool {
	i := jsonSkipSpace(b, 0)
	if i >= len(b) || b[i] != '{' {
		return false
	}
	i++
	for {
		i = jsonSkipSpace(b, i)
		if i >= len(b) {
			return false
		}
		if b[i] == '}' {
			return true
		}
		key, kend, ok := claudeJSONTopFieldsKey(b, i)
		if !ok {
			return false
		}
		var vstart, vend int
		vstart, vend, ok = claudeJSONTopFieldsValue(b, kend)
		if !ok {
			return false
		}
		visit(key, b[vstart:vend])
		next, more, closed := claudeJSONTopFieldsAfter(b, vend)
		if more {
			i = next
			continue
		}
		return closed
	}
}

func claudeJSONTopFieldsAfter(b []byte, vend int) (next int, more, closed bool) {
	i := jsonSkipSpace(b, vend)
	if i < len(b) && b[i] == ',' {
		return i + 1, true, false
	}
	return i, false, i < len(b) && b[i] == '}'
}

func claudeJSONTopFieldsKey(b []byte, i int) (key string, kend int, ok bool) {
	if b[i] != '"' {
		return "", 0, false
	}
	kend, ok = jsonSkipString(b, i)
	if !ok {
		return "", 0, false
	}
	if bytes.IndexByte(b[i+1:kend-1], '\\') < 0 {
		return string(b[i+1 : kend-1]), kend, true
	}
	if json.Unmarshal(b[i:kend], &key) != nil {
		return "", 0, false
	}
	return key, kend, true
}

func claudeJSONTopFieldsValue(b []byte, kend int) (start, end int, ok bool) {
	i := jsonSkipSpace(b, kend)
	if i >= len(b) || b[i] != ':' {
		return 0, 0, false
	}
	i = jsonSkipSpace(b, i+1)
	end, ok = jsonSkipValue(b, i)
	return i, end, ok
}

func jsonSkipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

func jsonSkipString(b []byte, i int) (int, bool) {
	for j := i + 1; j < len(b); j++ {
		switch b[j] {
		case '\\':
			j++
		case '"':
			return j + 1, true
		}
	}
	return 0, false
}

func jsonSkipValue(b []byte, i int) (int, bool) {
	if i >= len(b) {
		return 0, false
	}
	switch b[i] {
	case '"':
		return jsonSkipString(b, i)
	case '{', '[':
		return jsonSkipValueNested(b, i)
	default:
		return jsonSkipValueBare(b, i)
	}
}

func jsonSkipValueNested(b []byte, i int) (int, bool) {
	depth := 0
	for j := i; j < len(b); j++ {
		switch b[j] {
		case '"':
			end, ok := jsonSkipString(b, j)
			if !ok {
				return 0, false
			}
			j = end - 1
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return j + 1, true
			}
		}
	}
	return 0, false
}

func jsonSkipValueBare(b []byte, i int) (int, bool) {
	j := i
	for j < len(b) && !jsonSkipValueBareEnd(b[j]) {
		j++
	}
	if j == i {
		return 0, false
	}
	return j, true
}

func jsonSkipValueBareEnd(c byte) bool {
	return c == ',' || c == '}' || c == ']' || c == ' ' || c == '\t' || c == '\n' || c == '\r'
}
