package server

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

	"github.com/sigmashakeinc/sigmashake-vitals/internal/sigmahome"
)

const (
	pluginID               = "vitals"
	pluginTokenPrefix      = "ssg-plugin-v3."
	pluginKeyLabel         = "ssg-plugin-auth-v3/hmac-key"
	pluginTokenHeader      = "X-SigmaShake-Token"
	pluginTokenQuery       = "token"
	streamPath             = "/api/stream"
	dashboardTokenFile     = "dashboard.token"
	maxDashboardTokenBytes = 64 << 10
	pluginAuthKeyFile      = "plugin-auth.key"
	maxPluginAuthKeyBytes  = 4 << 10
)

func hmacSHA256(key, msg []byte) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(msg)
	return mac.Sum(nil)
}

func pluginRoleAllowed(role string) bool {
	return role == "admin" || role == "owner"
}

func splitPluginToken(given string) (role string, mac []byte, ok bool) {
	rest, found := strings.CutPrefix(given, pluginTokenPrefix)
	if !found {
		return "", nil, false
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 4 {
		return "", nil, false
	}
	if parts[0] != "ordinary" || parts[2] != pluginID || !pluginRoleAllowed(parts[1]) {
		return "", nil, false
	}
	provided, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return "", nil, false
	}
	return parts[1], provided, true
}

func verifyPluginToken(given, dashboardToken string) bool {
	if dashboardToken == "" {
		return false
	}
	return verifyPluginTokenKeys(given, [][]byte{hmacSHA256([]byte(dashboardToken), []byte(pluginKeyLabel))})
}

func verifyPluginTokenKeys(given string, keys [][]byte) bool {
	role, provided, ok := splitPluginToken(given)
	if !ok || role != "owner" {
		return false
	}
	msg := []byte("browser-plugin\x00ordinary\x00" + role + "\x00" + pluginID)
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

type pluginAuthKeyDoc struct {
	V         int    `json:"v"`
	Cur       string `json:"cur"`
	Prev      string `json:"prev"`
	PrevUntil string `json:"prev_until"`
}

func readPluginAuthKeys(now time.Time) (keys [][]byte, present bool, err error) {
	f, err := os.Open(filepath.Join(sigmahome.Dir(), pluginAuthKeyFile))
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

func readDashboardToken() (string, error) {
	f, err := os.Open(filepath.Join(sigmahome.Dir(), dashboardTokenFile))
	if err != nil {
		return "", errors.New("dashboard token file is not readable")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxDashboardTokenBytes+1))
	if err != nil || len(raw) > maxDashboardTokenBytes {
		return "", errors.New("dashboard token file is not readable")
	}
	var file struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(raw, &file) != nil || strings.TrimSpace(file.Token) == "" {
		return "", errors.New("dashboard token file has no token")
	}
	return file.Token, nil
}

func requestToken(r *http.Request) string {
	if v := r.Header.Get(pluginTokenHeader); v != "" {
		return v
	}
	if r.URL.Path == streamPath {
		return r.URL.Query().Get(pluginTokenQuery)
	}
	return ""
}

func (s *Server) pluginAuthorized(r *http.Request) bool {
	given := requestToken(r)
	if given == "" {
		return false
	}
	role, _, ok := splitPluginToken(given)
	if !ok {
		return false
	}
	if role == "owner" {
		if keys, present, _ := readPluginAuthKeys(time.Now()); present {
			return verifyPluginTokenKeys(given, keys)
		}
	}
	dashboard, err := readDashboardToken()
	if err != nil {
		return false
	}
	if verifyPluginToken(given, dashboard) {
		return true
	}
	return role == "admin" && s.intro.check(r.Context(), given, dashboard)
}
