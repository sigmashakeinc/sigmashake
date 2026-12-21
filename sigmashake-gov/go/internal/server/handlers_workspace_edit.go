package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

var wseditAllowedFiles = map[string]bool{
	"CLAUDE.md":     true,
	"wrangler.toml": true,
	"package.json":  true,
}

const wseditMaxEditBytes = 1 * 1024 * 1024

func (r *Router) registerWorkspaceEdit() {
	r.mux.HandleFunc("GET /api/json/workspace/edit", r.handleJSONWorkspaceEditGet)
	r.mux.HandleFunc("POST /api/json/workspace/edit", r.handleJSONWorkspaceEditPost)
}

func wseditResolveTarget(root, slug, file string) string {
	_, target := wseditResolveTargetRoot(root, slug, file)
	return target
}

func wseditResolveTargetRoot(root, slug, file string) (string, string) {
	realRoot, target, _ := wseditResolveTargetErr(root, slug, file)
	return realRoot, target
}

var (
	errWseditInvalid  = errors.New("invalid project/file")
	errWseditLeafLink = errors.New("is a symbolic link")
)

func wseditResolveTargetErr(root, slug, file string) (string, string, error) {
	slugDirAbs, ok := wseditLexicalGuards(root, slug, file)
	if !ok {
		return "", "", errWseditInvalid
	}
	realRoot, realSlugDir, ok := wseditResolveDirs(root, slugDirAbs, slug)
	if !ok {
		return "", "", errWseditInvalid
	}
	target, err := wseditResolveLeaf(realRoot, realSlugDir, file)
	if err != nil {
		return "", "", err
	}
	return realRoot, target, nil
}

func wseditLexicalGuards(root, slug, file string) (string, bool) {
	if strings.Contains(slug, "/") || strings.Contains(slug, "\\") || strings.HasPrefix(slug, ".") {
		return "", false
	}
	if !wseditAllowedFiles[file] {
		return "", false
	}
	target, err := filepath.Abs(filepath.Join(root, slug, file))
	if err != nil {
		return "", false
	}
	slugDirAbs, err := filepath.Abs(filepath.Join(root, slug))
	if err != nil {
		return "", false
	}
	if !strings.HasPrefix(target, slugDirAbs+string(os.PathSeparator)) {
		return "", false
	}
	return slugDirAbs, true
}

func wseditRealAbs(p string) (string, bool) {
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", false
	}
	real, err = filepath.Abs(real)
	if err != nil {
		return "", false
	}
	return real, true
}

func wseditResolveDirs(root, slugDirAbs, slug string) (string, string, bool) {
	realRoot, ok := wseditRealAbs(root)
	if !ok {
		return "", "", false
	}
	realSlugDir, ok := wseditRealAbs(slugDirAbs)
	if !ok {
		return "", "", false
	}
	if slug == "" {
		if realSlugDir != realRoot {
			return "", "", false
		}
	} else if !wseditStrictlyInside(realRoot, realSlugDir) {
		return "", "", false
	}
	if fi, statErr := os.Stat(realSlugDir); statErr != nil || !fi.IsDir() {
		return "", "", false
	}
	return realRoot, realSlugDir, true
}

func wseditResolveLeaf(realRoot, realSlugDir, file string) (string, error) {
	realTarget := filepath.Join(realSlugDir, file)
	fi, lstatErr := os.Lstat(realTarget)
	switch {
	case lstatErr == nil && safeIsLink(fi.Mode()):
		return "", errWseditLeafLink
	case lstatErr != nil && !os.IsNotExist(lstatErr):
		return "", errWseditInvalid
	}
	if !wseditStrictlyInside(realSlugDir, realTarget) || !wseditStrictlyInside(realRoot, realTarget) {
		return "", errWseditInvalid
	}
	return realTarget, nil
}

func wseditStrictlyInside(base, p string) bool {
	rel, err := filepath.Rel(base, p)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || filepath.IsAbs(rel) {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func (r *Router) handleJSONWorkspaceEditGet(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()

	root, err := miscResolveWorkspaceRoot(q.Get("root"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	slug := q.Get("project")
	if slug == "" {
		slug = ""
	}
	file := q.Get("file")
	if file == "" {
		file = ""
	}

	realRoot, target, resolveErr := wseditResolveTargetErr(root, slug, file)
	if resolveErr != nil {
		writeError(w, http.StatusBadRequest, resolveErr.Error())
		return
	}

	wseditRunPreAccessHook()
	data, readErr := wseditReadFile(realRoot, target)
	if os.IsNotExist(readErr) {
		writeJSON(w, http.StatusOK, map[string]any{"content": ""})
		return
	}
	if readErr != nil {
		writeError(w, http.StatusBadRequest, readErr.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"content": string(data)})
}

type wseditPostBody struct {
	Project *string         `json:"project"`
	File    *string         `json:"file"`
	Content json.RawMessage `json:"content"`
}

func (r *Router) handleJSONWorkspaceEditPost(w http.ResponseWriter, req *http.Request) {
	if config.IsMAS() {
		writeError(w, http.StatusForbidden, "Workspace file editing is disabled in App Store builds")
		return
	}
	if wseditRejectOversizeHeader(w, req) {
		return
	}

	root, err := miscResolveWorkspaceRoot(req.URL.Query().Get("root"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var body wseditPostBody
	if decErr := readJSONBody(req, &body); decErr != nil {
		writeError(w, http.StatusBadRequest, decErr.Error())
		return
	}

	slug := wseditTrimPtr(body.Project)
	file := wseditTrimPtr(body.File)

	content, ok := wseditParseContent(body.Content)
	if !ok {
		writeError(w, http.StatusBadRequest, "content must be a string")
		return
	}

	if len([]byte(content)) > wseditMaxEditBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
			"error": "content_too_large",
			"max":   wseditMaxEditBytes,
		})
		return
	}

	realRoot, target, resolveErr := wseditResolveTargetErr(root, slug, file)
	if resolveErr != nil {
		writeError(w, http.StatusBadRequest, resolveErr.Error())
		return
	}

	wseditRunPreAccessHook()
	if writeErr := wseditWriteFile(realRoot, target, []byte(content)); writeErr != nil {
		writeError(w, http.StatusBadRequest, writeErr.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func wseditRejectOversizeHeader(w http.ResponseWriter, req *http.Request) bool {
	clHeader := req.Header.Get("Content-Length")
	if clHeader == "" {
		return false
	}
	n, scanErr := parseContentLength(clHeader)
	if scanErr != nil || n <= wseditMaxEditBytes {
		return false
	}
	writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
		"error": "request_too_large",
		"max":   wseditMaxEditBytes,
	})
	return true
}

func wseditTrimPtr(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func wseditParseContent(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false
	}
	var content string
	if jsonErr := json.Unmarshal(raw, &content); jsonErr != nil {
		return "", false
	}
	return content, true
}

func parseContentLength(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, os.ErrInvalid
	}
	var n int64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, os.ErrInvalid
		}
		n = n*10 + int64(c-'0')
	}
	return n, nil
}
