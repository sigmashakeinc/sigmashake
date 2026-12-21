package cli

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/devkit"
)

const devkitAuthoredName = "hosts-authored.json"

const devkitHostStale = "stale"

type devkitAuthoredDoc struct {
	Version int                 `json:"version"`
	Entries map[string][]string `json:"entries"`
}

func devkitAuthoredPath() string {
	return filepath.Join(config.Path("devkit"), devkitAuthoredName)
}

func devkitAuthoredLoad() map[string][]string {
	raw, err := os.ReadFile(devkitAuthoredPath())
	if err != nil {
		return nil
	}
	var d devkitAuthoredDoc
	if json.Unmarshal(raw, &d) != nil || d.Version != 1 {
		return nil
	}
	return d.Entries
}

func devkitAuthoredIsNewer() bool {
	raw, err := os.ReadFile(devkitAuthoredPath())
	if err != nil {
		return false
	}
	var d devkitAuthoredDoc
	return json.Unmarshal(raw, &d) == nil && d.Version > 1
}

func devkitAuthoredSave(hostPath string, argv []string) error {
	if devkitAuthoredIsNewer() {
		return nil
	}
	entries := devkitAuthoredLoad()
	if entries == nil {
		entries = map[string][]string{}
	}
	entries[hostPath] = argv
	raw, err := json.MarshalIndent(devkitAuthoredDoc{Version: 1, Entries: entries}, "", "  ")
	if err != nil {
		return err
	}
	p := devkitAuthoredPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return allowrule.WriteFileAtomic(p, append(raw, '\n'), 0o600)
}

func devkitServerArgv(srv devkit.MCPServer) []string {
	return append([]string{srv.Command}, srv.Args...)
}

func devkitRecordAuthored(hostPath string, srv devkit.MCPServer) {
	argv := devkitServerArgv(srv)
	if slices.Equal(devkitAuthoredLoad()[hostPath], argv) {
		return
	}
	_ = devkitAuthoredSave(hostPath, argv)
}

func devkitEntryPlan(path string, cur any, exists bool, srv devkit.MCPServer) (status string, write bool) {
	if !exists {
		return devkitHostAdded, true
	}
	switch st := devkitExistingStatus(path, cur, srv); st {
	case devkitHostStale:
		return devkitHostUpdated, true
	case devkitHostPresent:
		devkitRecordAuthored(path, srv)
		return st, false
	default:
		return st, false
	}
}

func devkitOverlay(cur any, set map[string]any) map[string]any {
	out := map[string]any{}
	if m, ok := cur.(map[string]any); ok {
		maps.Copy(out, m)
	}
	maps.Copy(out, set)
	return out
}
