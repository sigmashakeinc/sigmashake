package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	chatPreviewPrefix   = "/api/terminal/preview-cap/"
	chatPreviewTTL      = 15 * time.Minute
	chatPreviewMax      = 64
	chatPreviewBodyMax  = 8 << 10
	chatPreviewNotFound = "404 — Preview not found"
	chatPreviewCSP      = "sandbox allow-scripts; default-src 'self' data: blob: 'unsafe-inline'; connect-src 'self'; form-action 'none'; base-uri 'none'"
)

var chatPreviewTypes = map[string]string{
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".ttf":   "font/ttf",
	".otf":   "font/otf",
}

var chatPreviewNow = time.Now

type chatPreviewCap struct {
	hub     *terminal.Hub
	session string
	root    string
	expires time.Time
	seq     uint64
}

type chatPreviewStore struct {
	mu   sync.Mutex
	caps map[string]chatPreviewCap
	seq  uint64
}

var chatPreviews = &chatPreviewStore{caps: map[string]chatPreviewCap{}}

func chatPreviewKey(capability string) string {
	sum := sha256.Sum256([]byte(capability))
	return hex.EncodeToString(sum[:])
}

func chatPreviewLogID(key string) string { return key[:12] }

func (s *chatPreviewStore) pruneLocked(now time.Time) {
	for key, c := range s.caps {
		if !now.Before(c.expires) || c.hub.Get(c.session) == nil {
			delete(s.caps, key)
		}
	}
}

func (s *chatPreviewStore) evictOldestLocked() {
	oldest, found := "", false
	var low uint64
	for key, c := range s.caps {
		if !found || c.seq < low {
			oldest, low, found = key, c.seq, true
		}
	}
	if found {
		delete(s.caps, oldest)
	}
}

func (s *chatPreviewStore) mint(hub *terminal.Hub, session, root string) (capability, key string, err error) {
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return "", "", err
	}
	capability = base64.RawURLEncoding.EncodeToString(raw)
	key = chatPreviewKey(capability)
	now := chatPreviewNow()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	for len(s.caps) >= chatPreviewMax {
		s.evictOldestLocked()
	}
	s.seq++
	s.caps[key] = chatPreviewCap{hub: hub, session: session, root: root, expires: now.Add(chatPreviewTTL), seq: s.seq}
	return capability, key, nil
}

func (s *chatPreviewStore) lookup(capability string) (chatPreviewCap, string, bool) {
	key := chatPreviewKey(capability)
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.caps[key]
	if !ok {
		return chatPreviewCap{}, key, false
	}
	if !chatPreviewNow().Before(c.expires) || c.hub.Get(c.session) == nil {
		delete(s.caps, key)
		return chatPreviewCap{}, key, false
	}
	return c, key, true
}

func isTerminalPreviewCapPath(path string) bool {
	rest, ok := strings.CutPrefix(path, chatPreviewPrefix)
	if !ok {
		return false
	}
	capability, file, found := strings.Cut(rest, "/")
	return found && capability != "" && file != ""
}

func chatPreviewFileType(path string) (ctype, ext string, ok bool) {
	ext = strings.ToLower(filepath.Ext(path))
	if ctype, ok = chatPreviewTypes[ext]; ok {
		return ctype, ext, true
	}
	return chatFileType(path)
}

func (r *Router) registerTerminalChatPreview() {
	r.mux.HandleFunc("POST /api/terminal/sessions/{id}/preview", r.handleTerminalPreviewMint)
	r.mux.HandleFunc("GET "+chatPreviewPrefix+"{cap}/{rest...}", r.handleTerminalPreviewCap)
}

type chatPreviewMintBody struct {
	Path string `json:"path"`
}

type chatPreviewMintResponse struct {
	URL string `json:"url"`
}

func chatPreviewIsHTML(ext string) bool { return ext == ".html" || ext == ".htm" }

func chatPreviewMintPath(w http.ResponseWriter, req *http.Request) (string, bool) {
	var body chatPreviewMintBody
	req.Body = http.MaxBytesReader(w, req.Body, chatPreviewBodyMax)
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Path == "" {
		writeTerminalError(w, http.StatusBadRequest, "bad_path", "missing path")
		return "", false
	}
	if _, ext, ok := chatFileType(body.Path); !ok || !chatPreviewIsHTML(ext) {
		writeTerminalError(w, http.StatusUnsupportedMediaType, "unsupported_type", "file type is not served")
		return "", false
	}
	return body.Path, true
}

func (r *Router) handleTerminalPreviewMint(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	sess := r.termHub.Get(id)
	if id == "" || sess == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return
	}
	path, ok := chatPreviewMintPath(w, req)
	if !ok {
		return
	}
	opened, status, code := resolveChatFile(sess.Cwd(), path)
	if status != 0 {
		writeTerminalError(w, status, code, "file is not available")
		return
	}
	root, rel, ext := opened.root, opened.rel, opened.ext
	opened.f.Close()
	if !chatPreviewIsHTML(ext) {
		writeTerminalError(w, http.StatusUnsupportedMediaType, "unsupported_type", "file type is not served")
		return
	}
	capability, key, err := chatPreviews.mint(r.termHub, id, root)
	if err != nil {
		writeTerminalError(w, http.StatusInternalServerError, "mint_failed", "preview is not available")
		return
	}
	terminalFileLog(fmt.Sprintf("[terminal/preview] minted session=%s cap=%s path=%q", safeTerminalSessionID(id), chatPreviewLogID(key), rel))
	writeJSON(w, http.StatusOK, chatPreviewMintResponse{URL: chatPreviewPrefix + capability + "/" + chatPreviewEscapeRel(rel)})
}

func chatPreviewEscapeRel(rel string) string {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

func chatPreviewNotFoundResponse(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.Error(w, chatPreviewNotFound, http.StatusNotFound)
}

func chatPreviewRestRefused(rest string) bool {
	return rest == "" || strings.HasPrefix(rest, "/") || strings.HasPrefix(rest, `\`) || filepath.IsAbs(rest) || filepath.VolumeName(rest) != ""
}

func (r *Router) openChatPreviewFile(w http.ResponseWriter, req *http.Request) (c chatPreviewCap, key string, opened *chatOpenedFile, ok bool) {
	c, key, found := chatPreviews.lookup(req.PathValue("cap"))
	if !found || r.termHub != c.hub {
		chatPreviewNotFoundResponse(w)
		return c, key, nil, false
	}
	sess := c.hub.Get(c.session)
	rest := req.PathValue("rest")
	if sess == nil || chatPreviewRestRefused(rest) {
		chatPreviewNotFoundResponse(w)
		return c, key, nil, false
	}
	cwd := sess.Cwd()
	if root, _, status, _ := chatResolveRoot(cwd, rest); status != 0 || root != c.root {
		chatPreviewNotFoundResponse(w)
		return c, key, nil, false
	}
	opened, status, _ := resolveChatFileWith(cwd, rest, chatPreviewFileType)
	if status != 0 || opened.root != c.root {
		if status == 0 {
			opened.f.Close()
		}
		chatPreviewNotFoundResponse(w)
		return c, key, nil, false
	}
	return c, key, opened, true
}

func (r *Router) handleTerminalPreviewCap(w http.ResponseWriter, req *http.Request) {
	c, key, opened, ok := r.openChatPreviewFile(w, req)
	if !ok {
		return
	}
	defer opened.f.Close()
	setChatPreviewHeaders(w.Header(), opened)
	sw := &chatStatusWriter{ResponseWriter: w}
	http.ServeContent(sw, req, filepath.Base(opened.full), opened.st.ModTime(), opened.f)
	if req.Method == http.MethodGet && sw.startsAtZero() {
		terminalFileLog(fmt.Sprintf("[terminal/preview] served session=%s cap=%s path=%q", safeTerminalSessionID(c.session), chatPreviewLogID(key), opened.rel))
	}
}

func setChatPreviewHeaders(h http.Header, opened *chatOpenedFile) {
	h.Set("Content-Type", opened.ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", chatPreviewCSP)
}

func isTerminalPreviewCapRequest(req *http.Request, path string) bool {
	return (req.Method == http.MethodGet || req.Method == http.MethodHead) && isTerminalPreviewCapPath(path)
}

const chatPreviewPathMarker = "preview-cap/"

func redactCapPath(path string) string {
	i := strings.Index(path, chatPreviewPathMarker)
	if i < 0 {
		return path
	}
	head := path[:i+len(chatPreviewPathMarker)]
	capability, rest, found := strings.Cut(path[i+len(chatPreviewPathMarker):], "/")
	out := head
	if capability != "" {
		out += "cap=" + chatPreviewLogID(chatPreviewKey(capability))
	}
	if found {
		out += "/" + redactCapPath(rest)
	}
	return out
}
