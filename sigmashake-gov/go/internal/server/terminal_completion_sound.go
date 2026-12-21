package server

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	completionSoundPrefKey   = "completion_sound"
	completionSoundMaxBytes  = 10 << 20
	completionSoundNotFound  = "completion sound not configured"
	completionSoundBadFormat = "unsupported audio format"
)

var completionSoundTypes = map[string]string{
	".mp3":  "audio/mpeg",
	".wav":  "audio/wav",
	".ogg":  "audio/ogg",
	".oga":  "audio/ogg",
	".opus": "audio/ogg",
	".m4a":  "audio/mp4",
	".aac":  "audio/aac",
	".flac": "audio/flac",
	".webm": "audio/webm",
}

type completionSoundPref struct {
	Path    string `json:"path"`
	Enabled bool   `json:"enabled"`
}

func completionSoundFromPrefs(doc terminalPrefsDocument) (completionSoundPref, bool) {
	raw, ok := doc.Prefs[completionSoundPrefKey]
	if !ok {
		return completionSoundPref{}, false
	}
	var pref completionSoundPref
	if err := json.Unmarshal(raw, &pref); err != nil {
		return completionSoundPref{}, false
	}
	return pref, pref.Enabled && pref.Path != ""
}

func completionSoundFail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func (r *Router) handleTerminalCompletionSound(w http.ResponseWriter, req *http.Request) {
	prefsPath, err := terminalPrefsFilePath()
	if err != nil {
		completionSoundFail(w, http.StatusInternalServerError, "terminal preferences unavailable")
		return
	}
	doc, err := readTerminalPrefs(prefsPath)
	if err != nil {
		logTerminalPrefsFailure("read completion sound", err)
		completionSoundFail(w, http.StatusInternalServerError, "terminal preferences unavailable")
		return
	}
	pref, ok := completionSoundFromPrefs(doc)
	if !ok {
		completionSoundFail(w, http.StatusNotFound, completionSoundNotFound)
		return
	}
	_, ok = completionSoundTypes[strings.ToLower(filepath.Ext(pref.Path))]
	if !ok {
		completionSoundFail(w, http.StatusUnsupportedMediaType, completionSoundBadFormat)
		return
	}
	if !filepath.IsAbs(pref.Path) {
		completionSoundFail(w, http.StatusBadRequest, "completion sound path must be absolute")
		return
	}
	resolved, err := filepath.EvalSymlinks(pref.Path)
	if err != nil {
		completionSoundFail(w, http.StatusNotFound, completionSoundNotFound)
		return
	}
	resolvedType, ok := completionSoundTypes[strings.ToLower(filepath.Ext(resolved))]
	if !ok {
		completionSoundFail(w, http.StatusUnsupportedMediaType, completionSoundBadFormat)
		return
	}
	completionSoundServe(w, req, resolved, resolvedType)
}

func completionSoundServe(w http.ResponseWriter, req *http.Request, path, contentType string) {
	info, err := os.Stat(path)
	if err != nil {
		completionSoundFail(w, http.StatusNotFound, completionSoundNotFound)
		return
	}
	if !info.Mode().IsRegular() {
		completionSoundFail(w, http.StatusBadRequest, "completion sound is not a regular file")
		return
	}
	if info.Size() > completionSoundMaxBytes {
		completionSoundFail(w, http.StatusRequestEntityTooLarge, "completion sound is larger than 10 MiB")
		return
	}
	file, err := os.Open(path)
	if err != nil {
		completionSoundFail(w, http.StatusNotFound, completionSoundNotFound)
		return
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || opened.Size() > completionSoundMaxBytes {
		completionSoundFail(w, http.StatusNotFound, completionSoundNotFound)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, req, "", opened.ModTime(), io.NewSectionReader(file, 0, opened.Size()))
}
