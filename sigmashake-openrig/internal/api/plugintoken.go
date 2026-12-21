package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"sigmashake-openrig/internal/seat"
)

const (
	pluginID          = "openrig"
	pluginTokenPrefix = "ssg-plugin-v3."
	pluginKeyLabel    = "ssg-plugin-auth-v3/hmac-key"
	pluginTokenHeader = "X-SigmaShake-Token"
)

func hmacSHA256(key, msg []byte) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(msg)
	return mac.Sum(nil)
}

func pluginRoleAllowed(role string) bool {
	return role == "admin" || role == "owner"
}

func splitPluginToken(given, id string) (role string, mac []byte, ok bool) {
	rest, found := strings.CutPrefix(given, pluginTokenPrefix)
	if !found {
		return "", nil, false
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 4 {
		return "", nil, false
	}
	if parts[0] != "ordinary" || parts[2] != id || !pluginRoleAllowed(parts[1]) {
		return "", nil, false
	}
	provided, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return "", nil, false
	}
	return parts[1], provided, true
}

func verifyPluginToken(given, dashboardToken, id string) bool {
	if dashboardToken == "" {
		return false
	}
	return verifyPluginTokenKeys(given, [][]byte{hmacSHA256([]byte(dashboardToken), []byte(pluginKeyLabel))}, id)
}

func verifyPluginTokenKeys(given string, keys [][]byte, id string) bool {
	role, provided, ok := splitPluginToken(given, id)
	if !ok || role != "owner" {
		return false
	}
	msg := []byte("browser-plugin\x00ordinary\x00" + role + "\x00" + id)
	pass := false
	for _, key := range keys {
		if len(key) == 0 {
			continue
		}
		if hmac.Equal(provided, hmacSHA256(key, msg)) {
			pass = true
		}
	}
	return pass
}

const (
	pluginAuthKeyFile     = "plugin-auth.key"
	maxPluginAuthKeyBytes = 4 << 10
)

type pluginAuthKeyDoc struct {
	V         int    `json:"v"`
	Cur       string `json:"cur"`
	Prev      string `json:"prev"`
	PrevUntil string `json:"prev_until"`
}

func readPluginAuthKeys(dir string, now time.Time) (keys [][]byte, present bool, err error) {
	f, err := os.Open(filepath.Join(dir, pluginAuthKeyFile))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return nil, true, errors.New("plugin auth key file is not readable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, true, errors.New("plugin auth key file is not a regular file")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, true, errors.New("plugin auth key file is readable by group or other users")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxPluginAuthKeyBytes+1))
	if err != nil || len(raw) > maxPluginAuthKeyBytes {
		return nil, true, errors.New("plugin auth key file is not readable")
	}
	var doc pluginAuthKeyDoc
	if json.Unmarshal(raw, &doc) != nil || doc.V != 1 {
		return nil, true, errors.New("plugin auth key file has a bad format")
	}
	cur, ok := decodePluginKey(doc.Cur)
	if !ok {
		return nil, true, errors.New("plugin auth key file has a bad key")
	}
	keys = [][]byte{cur}
	if doc.Prev != "" {
		until, perr := time.Parse(time.RFC3339, doc.PrevUntil)
		prev, kok := decodePluginKey(doc.Prev)
		if perr == nil && kok && now.Before(until) {
			keys = append(keys, prev)
		}
	}
	return keys, true, nil
}

func decodePluginKey(s string) ([]byte, bool) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != sha256.Size {
		return nil, false
	}
	return b, true
}

func (s *Server) pluginAuthorized(r *http.Request) bool {
	given := r.Header.Get(pluginTokenHeader)
	if given == "" || s.d.DashboardTokenFile == "" {
		return false
	}
	role, _, ok := splitPluginToken(given, pluginID)
	if !ok {
		return false
	}
	if role == "owner" {
		if keys, present, _ := readPluginAuthKeys(filepath.Dir(s.d.DashboardTokenFile), time.Now()); present {
			return verifyPluginTokenKeys(given, keys, pluginID)
		}
	}
	dashboard, err := seat.ReadToken(s.d.DashboardTokenFile)
	if err != nil {
		return false
	}
	if verifyPluginToken(given, dashboard, pluginID) {
		return true
	}
	return role == "admin" && s.introspectAdmin(r.Context(), given, dashboard)
}

func nullReadPath(path string) bool {
	return path == "/healthz" || strings.HasPrefix(path, "/api/")
}

func isRead(method string) bool { return method == http.MethodGet || method == http.MethodHead }

func preflightAllowed(origin, path, requestMethod string) bool {
	if !isRead(strings.ToUpper(requestMethod)) {
		return false
	}
	if origin == "null" {
		return nullReadPath(path)
	}
	return pageOrigins[origin]
}

func (s *Server) nullOrigin(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case r.Method == http.MethodOptions:
		return true
	case isRead(r.Method) && nullReadPath(r.URL.Path):
		w.Header().Set("Access-Control-Allow-Origin", "null")
		w.Header().Set("Vary", "Origin")
		if strings.HasPrefix(r.URL.Path, "/api/") && !s.pluginAuthorized(r) {
			writeErr(w, http.StatusForbidden, "plugin token required")
			return false
		}
		return true
	}
	writeErr(w, http.StatusForbidden, "origin null can only read")
	return false
}
