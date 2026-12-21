package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/config"
)

var allowedDomainsHostRE = lazyRe(
	`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`,
)

func (r *Router) registerAllowedDomains() {
	r.mux.HandleFunc("POST /api/allowed-domains/webfetch", r.handleAllowedDomainsWebFetch)
}

func webFetchEntriesFor(base string, wildcard bool) []string {
	entries := []string{"WebFetch(domain:" + base + ")"}
	if wildcard {
		entries = append(entries, "WebFetch(domain:*."+base+")")
	}
	return entries
}

func (r *Router) handleAllowedDomainsWebFetch(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Base     string `json:"base"`
		Wildcard bool   `json:"wildcard"`
		Op       string `json:"op"`
	}
	if err := readJSONBody(req, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Invalid JSON body."})
		return
	}
	base := strings.ToLower(strings.TrimSpace(body.Base))
	op := body.Op
	if op == "" {
		op = "add"
	}
	if op != "add" && op != "remove" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "op must be 'add' or 'remove'."})
		return
	}
	if !allowedDomainsHostRE().MatchString(base) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Invalid base host."})
		return
	}

	entries := webFetchEntriesFor(base, body.Wildcard)
	path := filepath.Join(config.Home(), ".claude", "settings.json")
	changed, err := syncWebFetchPermissions(path, entries, op == "add")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error(), "entries": entries})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "changed": changed, "entries": entries, "file": path,
	})
}

func createWebFetchSettings(path string, entries []string) (bool, error) {
	toAny := make([]any, len(entries))
	for i, e := range entries {
		toAny[i] = e
	}
	doc := map[string]any{"permissions": map[string]any{"allow": toAny}}
	if mkErr := os.MkdirAll(filepath.Dir(path), 0o755); mkErr != nil {
		return false, mkErr
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	if wErr := allowrule.WriteFileAtomic(path, append(b, '\n'), 0o644); wErr != nil {
		return false, wErr
	}
	return true, nil
}

func indexOfStringEntry(allow []any, entry string) int {
	for i, v := range allow {
		if s, ok := v.(string); ok && s == entry {
			return i
		}
	}
	return -1
}

func syncWebFetchPermissions(path string, entries []string, add bool) (bool, error) {
	unlock, lockErr := allowrule.LockFiles()
	if lockErr != nil {
		return false, lockErr
	}
	defer unlock()
	data, err := os.ReadFile(path)
	if err != nil {
		if !add {
			return false, nil
		}
		return createWebFetchSettings(path, entries)
	}

	var settings map[string]any
	if jErr := json.Unmarshal(data, &settings); jErr != nil || settings == nil {
		return false, errors.New("could not parse settings.json")
	}

	perms, ok := webFetchPermsMap(settings, add)
	if !ok {
		return false, nil
	}
	allow, _ := perms["allow"].([]any)

	allow, changed := webFetchApplyEntries(allow, entries, add)
	if !changed {
		return false, nil
	}
	perms["allow"] = allow

	b, mErr := json.MarshalIndent(settings, "", "  ")
	if mErr != nil {
		return false, mErr
	}
	if wErr := allowrule.WriteFileAtomic(path, append(b, '\n'), 0o644); wErr != nil {
		return false, wErr
	}
	return true, nil
}

func webFetchPermsMap(settings map[string]any, add bool) (map[string]any, bool) {
	perms, ok := settings["permissions"].(map[string]any)
	if !ok || perms == nil {
		if !add {
			return nil, false
		}
		perms = map[string]any{}
		settings["permissions"] = perms
	}
	return perms, true
}

func webFetchApplyEntries(allow []any, entries []string, add bool) ([]any, bool) {
	changed := false
	for _, entry := range entries {
		idx := indexOfStringEntry(allow, entry)
		switch {
		case add && idx < 0:
			allow = append(allow, entry)
			changed = true
		case !add && idx >= 0:
			allow = append(allow[:idx], allow[idx+1:]...)
			changed = true
		}
	}
	return allow, changed
}
