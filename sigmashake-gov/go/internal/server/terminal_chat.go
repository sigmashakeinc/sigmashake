package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	chatReadWindow    = 2 << 20
	chatMaxLine       = 12 << 20
	chatImageMaxBytes = 2 << 20
	chatSummaryMax    = 300
	chatResultMax     = 2000
	chatTailCap       = 2 * chatMaxLine
)

func (r *Router) registerTerminalChat() {
	r.mux.HandleFunc("GET /api/terminal/sessions/{id}/chat", r.handleTerminalChat)
	r.mux.HandleFunc("GET /api/terminal/sessions/{id}/file", r.handleTerminalFile)
	r.registerTerminalChatPreview()
}

type chatBlock struct {
	Kind      string  `json:"kind"`
	Text      string  `json:"text,omitempty"`
	Name      string  `json:"name,omitempty"`
	Summary   string  `json:"summary,omitempty"`
	IsError   *bool   `json:"isError,omitempty"`
	MediaType string  `json:"mediaType,omitempty"`
	Data      string  `json:"data,omitempty"`
	Path      string  `json:"path,omitempty"`
	OldText   *string `json:"oldText,omitempty"`
	NewText   *string `json:"newText,omitempty"`
	Truncated bool    `json:"truncated,omitempty"`
}

type chatMessage struct {
	ID     string          `json:"id"`
	Role   string          `json:"role"`
	TS     string          `json:"ts"`
	Blocks []chatBlock     `json:"blocks"`
	Files  map[string]bool `json:"files,omitempty"`
}

type chatResponse struct {
	//goperf:ignore GP001 the JSON response keys are written in field order
	OK         bool          `json:"ok"`
	Transcript bool          `json:"transcript"`
	Offset     int64         `json:"offset"`
	Tid        string        `json:"tid"`
	Reset      bool          `json:"reset"`
	Cwd        string        `json:"cwd"`
	Messages   []chatMessage `json:"messages"`
	Pending    *chatPending  `json:"pending,omitempty"`
}

func (r *Router) handleTerminalChat(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing session id"})
		return
	}
	sess := r.termHub.Get(id)
	if sess == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return
	}
	resp := chatResponse{OK: true, Cwd: sess.Cwd(), Messages: []chatMessage{}}
	path := sess.ClaudeTranscriptPath()
	if path == "" {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	since, _ := strconv.ParseInt(req.URL.Query().Get("since"), 10, 64)
	f, err := os.Open(path)
	if err != nil {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	msgs, offset, reset, err := readChatTranscript(f, st.Size(), since)
	if err != nil {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	annotateChatFiles(msgs, resp.Cwd)
	resp.Transcript = true
	resp.Offset = offset
	resp.Messages = msgs
	resp.Reset = reset
	resp.Tid = chatTranscriptID(f, sess.AgentSessionIDSnapshot(), path)
	resp.Pending = r.chatPendingOf(sess)
	writeJSON(w, http.StatusOK, resp)
}

const chatTIDProbe = 4096

func chatTranscriptID(ra io.ReaderAt, agentID, path string) string {
	head, _ := chatReadAt(ra, 0, chatTIDProbe)
	if nl := bytes.IndexByte(head, '\n'); nl >= 0 {
		head = head[:nl]
	} else if len(head) < chatTIDProbe {
		head = nil
	}
	h := sha256.New()
	h.Write([]byte(agentID))
	h.Write([]byte{0})
	h.Write([]byte(path))
	h.Write([]byte{0})
	h.Write(head)
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func readChatTranscript(ra io.ReaderAt, size, since int64) ([]chatMessage, int64, bool, error) {
	reset := since > size
	if reset || since < 0 {
		since = 0
	}
	if since == 0 && size > chatReadWindow {
		msgs, offset, err := readChatTail(ra, size)
		return msgs, offset, reset, err
	}
	buf, err := readChatWindow(ra, since, size)
	if err != nil {
		return nil, 0, false, err
	}
	msgs, offset := parseChatLines(buf, since)
	return msgs, offset, reset, nil
}

type chatTailStep int

const (
	chatTailParse chatTailStep = iota
	chatTailGrow
	chatTailEmpty
)

func chatTailTrim(buf []byte, start, win int64) ([]byte, int64, chatTailStep) {
	if start == 0 {
		return buf, start, chatTailParse
	}
	nl := bytes.IndexByte(buf, '\n')
	if (nl < 0 || bytes.IndexByte(buf[nl+1:], '\n') < 0) && win < chatTailCap {
		return nil, 0, chatTailGrow
	}
	if nl < 0 {
		return nil, 0, chatTailEmpty
	}
	return buf[nl+1:], start + int64(nl+1), chatTailParse
}

func readChatTail(ra io.ReaderAt, size int64) ([]chatMessage, int64, error) {
	win := int64(chatReadWindow)
	for {
		start := size - win
		if start < 0 {
			start = 0
		}
		buf, err := chatReadAt(ra, start, size-start)
		if err != nil {
			return nil, 0, err
		}
		rest, base, step := chatTailTrim(buf, start, win)
		switch step {
		case chatTailGrow:
			win *= 2
			continue
		case chatTailEmpty:
			return []chatMessage{}, start + int64(len(buf)), nil
		}
		msgs, offset := parseChatLines(rest, base)
		return msgs, offset, nil
	}
}

func parseChatLines(buf []byte, base int64) ([]chatMessage, int64) {
	msgs := []chatMessage{}
	offset := base
	for {
		nl := bytes.IndexByte(buf, '\n')
		if nl < 0 {
			break
		}
		if nl <= chatMaxLine {
			if m, ok := parseChatLine(buf[:nl]); ok {
				msgs = append(msgs, m)
			}
		}
		buf = buf[nl+1:]
		offset += int64(nl + 1)
	}
	if offset == base && len(buf) >= chatMaxLine {
		offset += int64(len(buf))
	}
	return msgs, offset
}

func chatReadAt(ra io.ReaderAt, start, want int64) ([]byte, error) {
	if want <= 0 {
		return []byte{}, nil
	}
	buf := make([]byte, want)
	got := 0
	for got < len(buf) {
		n, err := ra.ReadAt(buf[got:], start+int64(got))
		got += n
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		if n == 0 {
			break
		}
	}
	return buf[:got], nil
}

func readChatWindow(ra io.ReaderAt, start, size int64) ([]byte, error) {
	want := size - start
	if want > chatReadWindow {
		want = chatReadWindow
	}
	for {
		buf, err := chatReadAt(ra, start, want)
		if err != nil {
			return nil, err
		}
		n := int64(len(buf))
		if n < want || bytes.IndexByte(buf, '\n') >= 0 || n >= chatMaxLine || start+n >= size {
			return buf, nil
		}
		want *= 2
		if want > chatMaxLine {
			want = chatMaxLine
		}
		if want > size-start {
			want = size - start
		}
	}
}

type chatLine struct {
	Type      string `json:"type"`
	UUID      string `json:"uuid"`
	Timestamp string `json:"timestamp"`
	Message   struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type chatRawBlock struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	Name    string          `json:"name"`
	Input   json.RawMessage `json:"input"`
	Content json.RawMessage `json:"content"`
	IsError bool            `json:"is_error"`
	Source  struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
	} `json:"source"`
}

func parseChatLine(line []byte) (chatMessage, bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return chatMessage{}, false
	}
	var cl chatLine
	if err := json.Unmarshal(line, &cl); err != nil {
		return chatMessage{}, false
	}
	if cl.Type != "user" && cl.Type != "assistant" {
		return chatMessage{}, false
	}
	role := cl.Message.Role
	if role != "user" && role != "assistant" {
		role = cl.Type
	}
	blocks := chatBlocksOf(cl.Message.Content)
	if len(blocks) == 0 {
		return chatMessage{}, false
	}
	return chatMessage{ID: cl.UUID, Role: role, TS: cl.Timestamp, Blocks: blocks}, true
}

func chatBlocksOf(content json.RawMessage) []chatBlock {
	content = bytes.TrimSpace(content)
	if len(content) == 0 {
		return nil
	}
	if content[0] == '"' {
		var s string
		if json.Unmarshal(content, &s) != nil || s == "" {
			return nil
		}
		return []chatBlock{{Kind: "text", Text: s}}
	}
	var raws []chatRawBlock
	if json.Unmarshal(content, &raws) != nil {
		return nil
	}
	var out []chatBlock
	for i := range raws {
		if b, ok := chatBlockOf(&raws[i]); ok {
			out = append(out, b)
			if raws[i].Type == "tool_use" {
				out = append(out, chatDiffBlocks(raws[i].Name, raws[i].Input)...)
			}
		}
	}
	return out
}

func chatBlockOf(rb *chatRawBlock) (chatBlock, bool) {
	switch rb.Type {
	case "text":
		if rb.Text == "" {
			return chatBlock{}, false
		}
		return chatBlock{Kind: "text", Text: rb.Text}, true
	case "tool_use":
		return chatBlock{Kind: "tool", Name: rb.Name, Summary: chatToolSummary(rb.Name, rb.Input)}, true
	case "tool_result":
		isErr := rb.IsError
		return chatBlock{Kind: "tool_result", Text: chatTruncate(chatResultText(rb.Content), chatResultMax), IsError: &isErr}, true
	case "image":
		return chatImageBlock(rb), true
	}
	return chatBlock{}, false
}

var chatImageTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
}

func chatImageBlock(rb *chatRawBlock) chatBlock {
	src := rb.Source
	if src.Type != "base64" || src.Data == "" {
		return chatBlock{Kind: "text", Text: "[image omitted: unsupported source]"}
	}
	if !chatImageTypes[src.MediaType] {
		return chatBlock{Kind: "text", Text: "[image omitted]"}
	}
	decoded := len(src.Data) / 4 * 3
	if strings.HasSuffix(src.Data, "==") {
		decoded -= 2
	} else if strings.HasSuffix(src.Data, "=") {
		decoded--
	}
	if decoded > chatImageMaxBytes {
		return chatBlock{Kind: "text", Text: "[image omitted: too large]"}
	}
	return chatBlock{Kind: "image", MediaType: src.MediaType, Data: src.Data}
}

func chatResultText(content json.RawMessage) string {
	content = bytes.TrimSpace(content)
	if len(content) == 0 {
		return ""
	}
	if content[0] == '"' {
		var s string
		_ = json.Unmarshal(content, &s)
		return s
	}
	var parts []chatRawBlock
	if json.Unmarshal(content, &parts) != nil {
		return ""
	}
	var sb strings.Builder
	for i := range parts {
		piece := ""
		switch parts[i].Type {
		case "text":
			piece = parts[i].Text
		case "image":
			piece = "[image]"
		default:
			continue
		}
		if sb.Len() > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(piece)
	}
	return sb.String()
}

func chatToolSummary(name string, input json.RawMessage) string {
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(input, &fields)
	key := ""
	switch name {
	case "Bash":
		key = "command"
	case "Read", "Write", "Edit", "MultiEdit":
		key = "file_path"
	case "NotebookEdit":
		key = "notebook_path"
	}
	if key != "" {
		var s string
		if json.Unmarshal(fields[key], &s) == nil && s != "" {
			return chatTruncate(s, chatSummaryMax)
		}
	}
	var compact bytes.Buffer
	if len(input) == 0 || json.Compact(&compact, input) != nil {
		return ""
	}
	return chatTruncate(compact.String(), chatSummaryMax)
}

const (
	chatDiffSideMax = 16 << 10
	chatDiffMaxEdit = 20
)

type chatEditPair struct {
	Old *string `json:"old_string"`
	New *string `json:"new_string"`
}

type chatEditInput struct {
	chatEditPair
	FilePath string         `json:"file_path"`
	Content  *string        `json:"content"`
	Edits    []chatEditPair `json:"edits"`
}

func chatDiffPairs(name string, in *chatEditInput) []chatEditPair {
	switch name {
	case "Edit":
		return []chatEditPair{in.chatEditPair}
	case "Write":
		empty := ""
		return []chatEditPair{{Old: &empty, New: in.Content}}
	case "MultiEdit":
		return in.Edits
	}
	return nil
}

func chatDiffTool(name string) bool {
	switch name {
	case "Edit", "Write", "MultiEdit":
		return true
	}
	return false
}

func chatDiffBlocks(name string, input json.RawMessage) []chatBlock {
	if !chatDiffTool(name) {
		return nil
	}
	var in chatEditInput
	if json.Unmarshal(input, &in) != nil {
		return nil
	}
	var out []chatBlock
	for _, p := range chatDiffPairs(name, &in) {
		if len(out) == chatDiffMaxEdit {
			out[len(out)-1].Truncated = true
			break
		}
		if p.Old == nil || p.New == nil {
			continue
		}
		oldText, oldCut := chatDiffSide(*p.Old)
		newText, newCut := chatDiffSide(*p.New)
		out = append(out, chatBlock{Kind: "diff", Path: in.FilePath, OldText: &oldText, NewText: &newText, Truncated: oldCut || newCut})
	}
	return out
}

func chatDiffSide(s string) (string, bool) {
	if len(s) <= chatDiffSideMax {
		return s, false
	}
	kept := chatCutBytes(s, chatDiffSideMax)
	if i := strings.LastIndexByte(kept, '\n'); i >= 0 {
		kept = kept[:i+1]
	}
	return kept, true
}

func chatTruncate(s string, limit int) string {
	count := 0
	for i := range s {
		if count == limit {
			return s[:i]
		}
		count++
	}
	return s
}

var chatFileTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".svg": "image/svg+xml",
	".bmp": "image/bmp", ".avif": "image/avif", ".ico": "image/x-icon",
	".mp4": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime",
	".m4v": "video/x-m4v", ".ogv": "video/ogg",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg",
	".oga": "audio/ogg", ".m4a": "audio/mp4", ".flac": "audio/flac",
	".aac": "audio/aac", ".opus": "audio/ogg",
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8",
	".pdf": "application/pdf", ".txt": "text/plain; charset=utf-8",
	".md": "text/markdown; charset=utf-8", ".json": "application/json",
	".csv": "text/csv; charset=utf-8", ".log": "text/plain; charset=utf-8",
}

const (
	chatCSPScripted = "sandbox allow-scripts; default-src 'self' data: blob: 'unsafe-inline'; frame-ancestors 'self'"
	chatCSPPlain    = "sandbox; frame-ancestors 'self'"
)

var terminalFileLog = func(line string) { log.Print(line) }

func isTerminalChatFilePath(path string) bool {
	rest, ok := strings.CutPrefix(path, "/api/terminal/sessions/")
	if !ok {
		return false
	}
	id, ok := strings.CutSuffix(rest, "/file")
	return ok && id != "" && !strings.Contains(id, "/")
}

func chatFileType(path string) (ctype, ext string, ok bool) {
	ext = strings.ToLower(filepath.Ext(path))
	ctype, ok = chatFileTypes[ext]
	return ctype, ext, ok
}

func (r *Router) handleTerminalFile(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	sess := r.termHub.Get(id)
	if id == "" || sess == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return
	}
	raw := req.URL.Query().Get("path")
	if raw == "" {
		writeTerminalError(w, http.StatusBadRequest, "bad_path", "missing path")
		return
	}
	if _, _, ok := chatFileType(raw); !ok {
		writeTerminalError(w, http.StatusUnsupportedMediaType, "unsupported_type", "file type is not served")
		return
	}
	opened, status, code := resolveChatFile(sess.Cwd(), raw)
	if status != 0 {
		writeTerminalError(w, status, code, "file is not available")
		return
	}
	defer opened.f.Close()
	setChatFileHeaders(w.Header(), opened)
	sw := &chatStatusWriter{ResponseWriter: w}
	http.ServeContent(sw, req, filepath.Base(opened.full), opened.st.ModTime(), opened.f)
	if req.Method == http.MethodGet && sw.startsAtZero() {
		terminalFileLog(fmt.Sprintf("[terminal/file] served session=%s path=%q", safeTerminalSessionID(id), opened.full))
	}
}

func setChatFileHeaders(h http.Header, opened *chatOpenedFile) {
	h.Set("Content-Type", opened.ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	if opened.ext == ".html" || opened.ext == ".htm" || opened.ext == ".svg" {
		h.Set("Content-Security-Policy", chatCSPScripted)
	} else {
		h.Set("Content-Security-Policy", chatCSPPlain)
	}
}

type chatStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *chatStatusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *chatStatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *chatStatusWriter) ReadFrom(src io.Reader) (int64, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(src)
	}
	return io.Copy(struct{ io.Writer }{w.ResponseWriter}, src)
}

func (w *chatStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *chatStatusWriter) startsAtZero() bool {
	switch w.status {
	case http.StatusOK:
		return true
	case http.StatusPartialContent:
		h := w.Header()
		return strings.HasPrefix(h.Get("Content-Range"), "bytes 0-") || strings.HasPrefix(h.Get("Content-Type"), "multipart/byteranges")
	}
	return false
}

type chatOpenedFile struct {
	f     *os.File
	st    os.FileInfo
	full  string
	ctype string
	ext   string
	root  string
	rel   string
}

type chatTypeLookup func(path string) (ctype, ext string, ok bool)

func chatFold(p string) string {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(p)
	}
	return p
}

func chatRelWithin(base, p string) (within bool, comparable bool, rel string) {
	if !strings.EqualFold(filepath.VolumeName(base), filepath.VolumeName(p)) {
		return false, false, ""
	}
	r, err := filepath.Rel(chatFold(base), chatFold(p))
	if err != nil {
		return false, true, ""
	}
	return r == "." || (r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))), true, r
}

func chatInsideStrict(base, p string) (string, bool) {
	rel, err := filepath.Rel(base, p)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return rel, true
}

func chatUnsafeRoot(root string) bool {
	if !filepath.IsAbs(root) {
		return true
	}
	root = filepath.Clean(root)
	if filepath.Dir(root) == root || chatHasDotComponent(root) {
		return true
	}
	homes, ok := chatHomeDirs()
	if !ok {
		return true
	}
	for _, hm := range homes {
		if chatDotComponentOrPlatformDir(root, hm) {
			return true
		}
	}
	return chatSameFileAsHomeOrAncestor(root, homes[0]) || chatRootUnderHomeAlias(root, homes[0])
}

func chatHomeDirs() ([]string, bool) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || !filepath.IsAbs(home) {
		return nil, false
	}
	homes := []string{filepath.Clean(home)}
	if real, err := filepath.EvalSymlinks(home); err == nil && filepath.IsAbs(real) {
		homes = append(homes, filepath.Clean(real))
	}
	return homes, true
}

func chatRootUnderHomeAlias(root, home string) bool {
	hst, err := os.Stat(home)
	if err != nil {
		return true
	}
	for p := root; ; {
		if st, err := os.Stat(p); err == nil && os.SameFile(hst, st) {
			rel, err := filepath.Rel(p, root)
			if err != nil || chatHiddenRel(rel) {
				return true
			}
			first := strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
			if strings.EqualFold(first, "AppData") || strings.EqualFold(first, "Library") {
				return true
			}
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
	}
}

func chatDotComponentOrPlatformDir(root, hm string) bool {
	if within, cmp, rel := chatRelWithin(root, hm); cmp {
		if within || rel == "" {
			return true
		}
	}
	within, cmp, rel := chatRelWithin(hm, root)
	if !cmp {
		return false
	}
	if rel == "" || !within {
		return rel == ""
	}
	if chatHiddenRel(rel) {
		return true
	}
	first := strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
	return strings.EqualFold(first, "AppData") || strings.EqualFold(first, "Library")
}

func chatSameFileAsHomeOrAncestor(root, home string) bool {
	rst, err := os.Stat(root)
	if err != nil {
		return true
	}
	for p := home; ; {
		if st, err := os.Stat(p); err == nil && os.SameFile(rst, st) {
			return true
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
	}
}

func chatHasDotComponent(p string) bool {
	return chatHiddenRel(strings.TrimPrefix(p, filepath.VolumeName(p)))
}

func chatHiddenRel(rel string) bool {
	for _, el := range strings.Split(filepath.ToSlash(rel), "/") {
		if strings.HasPrefix(el, ".") && el != "." {
			return true
		}
	}
	return false
}

func chatLexicalRefusal(raw string) (int, string) {
	if strings.IndexByte(raw, 0) >= 0 {
		return http.StatusBadRequest, "bad_path"
	}
	if strings.HasPrefix(raw, `\\`) || strings.HasPrefix(raw, "//") {
		return http.StatusForbidden, "outside_root"
	}
	return 0, ""
}

func chatResolveRoot(cwd, raw string) (root, given string, status int, code string) {
	if cwd == "" || strings.IndexByte(cwd, 0) >= 0 {
		return "", "", http.StatusForbidden, "outside_root"
	}
	if v := filepath.VolumeName(raw); v != "" && !strings.EqualFold(v, filepath.VolumeName(cwd)) {
		return "", "", http.StatusForbidden, "outside_root"
	}
	given = filepath.Clean(cwd)
	root, err := terminal.ResolveUnderRoots([]string{cwd}, cwd)
	if err != nil {
		return "", "", http.StatusForbidden, "outside_root"
	}
	if chatUnsafeRoot(root) || chatUnsafeRoot(given) {
		return "", "", http.StatusForbidden, "unsafe_root"
	}
	return root, given, 0, ""
}

func chatRelUnderRoot(root, given, raw string) (string, bool) {
	abs := raw
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, abs)
	}
	abs = filepath.Clean(abs)
	rel, ok := chatInsideStrict(root, abs)
	if !ok {
		rel, ok = chatInsideStrict(given, abs)
	}
	if !ok && filepath.IsAbs(raw) {
		if dir, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
			rel, ok = chatInsideStrict(root, filepath.Join(dir, filepath.Base(abs)))
		}
	}
	return rel, ok
}

func resolveChatFile(cwd, raw string) (*chatOpenedFile, int, string) {
	return resolveChatFileWith(cwd, raw, chatFileType)
}

type chatResolved struct {
	root  string
	full  string
	rel   string
	ctype string
	ext   string
}

func chatResolvePolicy(cwd, raw string, lookup chatTypeLookup, extras chatRootsFn) (chatResolved, int, string) {
	if status, code := chatLexicalRefusal(raw); status != 0 {
		return chatResolved{}, status, code
	}
	root, given, status, code := chatResolveRoot(cwd, raw)
	if status != 0 {
		return chatResolved{}, status, code
	}
	base, rel, ok := chatPickRoot(root, given, raw, extras)
	if !ok {
		return chatResolved{}, http.StatusForbidden, "outside_root"
	}
	if chatHiddenRel(rel) {
		return chatResolved{}, http.StatusForbidden, "hidden_path"
	}
	full, err := filepath.EvalSymlinks(filepath.Join(base, rel))
	if err != nil {
		return chatResolved{}, http.StatusNotFound, "not_found"
	}
	realRel, ok := chatInsideStrict(base, full)
	if !ok {
		return chatResolved{}, http.StatusForbidden, "outside_root"
	}
	ctype, ext, ok := lookup(full)
	if !ok {
		return chatResolved{}, http.StatusUnsupportedMediaType, "unsupported_type"
	}
	if chatHiddenRel(realRel) {
		return chatResolved{}, http.StatusForbidden, "hidden_path"
	}
	return chatResolved{root: base, full: full, rel: realRel, ctype: ctype, ext: ext}, 0, ""
}

func resolveChatFileWith(cwd, raw string, lookup chatTypeLookup) (*chatOpenedFile, int, string) {
	res, status, code := chatResolvePolicy(cwd, raw, lookup, chatMemoRoots())
	if status != 0 {
		return nil, status, code
	}
	return openChatFile(res.root, res.full, res.rel, res.ctype, res.ext)
}

func openChatFile(root, full, realRel, ctype, ext string) (*chatOpenedFile, int, string) {
	rt, err := os.OpenRoot(root)
	if err != nil {
		return nil, http.StatusNotFound, "not_found"
	}
	defer rt.Close()
	pre, err := rt.Lstat(realRel)
	if err != nil || !pre.Mode().IsRegular() {
		return nil, http.StatusNotFound, "not_found"
	}
	f, err := rt.OpenFile(realRel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, http.StatusNotFound, "not_found"
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(pre, st) {
		f.Close()
		return nil, http.StatusNotFound, "not_found"
	}
	again, err := filepath.EvalSymlinks(filepath.Join(root, realRel))
	if err != nil || again != full {
		f.Close()
		return nil, http.StatusNotFound, "not_found"
	}
	return &chatOpenedFile{f: f, st: st, full: full, ctype: ctype, ext: ext, root: root, rel: realRel}, 0, ""
}
