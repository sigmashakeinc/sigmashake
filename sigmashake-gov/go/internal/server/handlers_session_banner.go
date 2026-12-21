package server

import (
	"bufio"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (r *Router) registerSessionBanner() {
	r.mux.HandleFunc("GET /api/json/session-banner", r.handleGetSessionBanner)
	r.mux.HandleFunc("POST /api/json/session-banner", r.handlePostSessionBanner)
}

func sessionBannerReadEnabled(configPath string) bool {
	switch os.Getenv("SSG_SESSION_BANNER") {
	case "0":
		return false
	case "1":
		return true
	}

	f, err := os.Open(configPath)
	if err != nil {
		return true
	}
	defer func() { _ = f.Close() }()

	return sessionBannerScanEnabled(f)
}

func sessionBannerScanEnabled(f *os.File) bool {
	enabled := true
	inHook := false
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inHook = strings.TrimSpace(line[1:len(line)-1]) == "hook"
			continue
		}
		if !inHook {
			continue
		}
		if v, ok := sessionBannerLineValue(line); ok {
			enabled = v
		}
	}
	return enabled
}

func sessionBannerLineValue(line string) (value, ok bool) {
	if !strings.HasPrefix(line, "session_banner") {
		return false, false
	}
	idx := strings.IndexByte(line, '=')
	if idx < 0 {
		return false, false
	}
	val := strings.TrimSpace(line[idx+1:])
	if ci := strings.IndexByte(val, '#'); ci >= 0 {
		val = val[:ci]
	}
	val = strings.Trim(strings.TrimSpace(val), `"'`)
	return strings.ToLower(val) != "false", true
}

func sessionBannerWrite(configPath string, enabled bool) error {
	val := "true"
	if !enabled {
		val = "false"
	}
	newLine := "session_banner = " + val

	data, err := os.ReadFile(configPath)
	if err != nil {
		if mkErr := os.MkdirAll(filepath.Dir(configPath), 0o755); mkErr != nil {
			return mkErr
		}
		return sessionBannerAtomicWrite(configPath, "[hook]\n"+newLine+"\n")
	}
	existing := string(data)

	lines := strings.Split(existing, "\n")
	hookStart, hookEnd := sessionBannerHookRange(lines)

	if hookStart == -1 {
		return sessionBannerAtomicWrite(configPath, sessionBannerAppendHook(existing, newLine))
	}

	lines = sessionBannerUpsertLine(lines, hookStart, hookEnd, newLine)
	return sessionBannerAtomicWrite(configPath, strings.Join(lines, "\n"))
}

func sessionBannerHookRange(lines []string) (hookStart, hookEnd int) {
	hookStart = -1
	hookEnd = len(lines)
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "[hook]" {
			hookStart = i
		} else if hookStart != -1 && i > hookStart && strings.HasPrefix(trimmed, "[") {
			hookEnd = i
			break
		}
	}
	return hookStart, hookEnd
}

func sessionBannerAppendHook(existing, newLine string) string {
	base := strings.TrimRight(existing, " \t\r\n")
	block := "[hook]\n" + newLine + "\n"
	if base != "" {
		return base + "\n\n" + block
	}
	return block
}

func sessionBannerUpsertLine(lines []string, hookStart, hookEnd int, newLine string) []string {
	for i := hookStart + 1; i < hookEnd; i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "session_banner") {
			lines[i] = newLine
			return lines
		}
	}
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[:hookStart+1]...)
	out = append(out, newLine)
	out = append(out, lines[hookStart+1:]...)
	return out
}

func sessionBannerAtomicWrite(path, content string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (r *Router) handleGetSessionBanner(w http.ResponseWriter, _ *http.Request) {
	enabled := sessionBannerReadEnabled(evalModeDashboardConfigPath())
	writeJSON(w, http.StatusOK, map[string]any{"enabled": enabled})
}

type sessionBannerPostBody struct {
	Enabled *bool `json:"enabled"`
}

func (r *Router) handlePostSessionBanner(w http.ResponseWriter, req *http.Request) {
	var body sessionBannerPostBody
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	if body.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled must be a boolean")
		return
	}
	enabled := *body.Enabled
	if err := sessionBannerWrite(evalModeDashboardConfigPath(), enabled); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to persist session_banner: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": enabled})
}
