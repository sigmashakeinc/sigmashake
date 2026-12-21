package server

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentkit"
)

const factoryComponentMaxRead = 4 << 20

const (
	factoryCompInstalled = "installed"
	factoryCompMissing   = "missing"
	factoryCompDrift     = "drift"
	factoryCompStarter   = "starter"
)

type factoryComponentRow struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Path      string `json:"path"`
	Digest    string `json:"digest,omitempty"`
	Bytes     int64  `json:"bytes"`
	Entries   int    `json:"entries"`
	Detail    string `json:"detail,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type factoryComponentsResponse struct {
	GeneratedAt string                `json:"generatedAt"`
	Components  []factoryComponentRow `json:"components"`
}

type factoryComponentFile struct {
	rel    string
	digest string
	size   int64
	mtime  time.Time
	body   []byte
}

func (r *Router) handleFactoryComponents(w http.ResponseWriter, req *http.Request) {
	cat, err := agentkit.Catalog()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "component catalog is not available"})
		return
	}
	root, _ := factoryLayoutRoot()
	resp := factoryComponentsResponse{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Components:  make([]factoryComponentRow, 0, len(cat.Components)),
	}
	for _, comp := range cat.Components {
		resp.Components = append(resp.Components, factoryComponentState(comp, root))
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, resp)
}

func factoryComponentRead(abs, rel string) (factoryComponentFile, bool) {
	fi, err := os.Stat(abs)
	if err != nil || !fi.Mode().IsRegular() {
		return factoryComponentFile{}, false
	}
	f, err := os.Open(abs)
	if err != nil {
		return factoryComponentFile{}, false
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, factoryComponentMaxRead))
	if err != nil {
		return factoryComponentFile{}, false
	}
	return factoryComponentFile{rel: rel, digest: agentkit.Digest(body), size: fi.Size(), mtime: fi.ModTime(), body: body}, true
}

func factoryComponentFound(comp agentkit.Component, root string, row *factoryComponentRow) []factoryComponentFile {
	var found []factoryComponentFile
	if dir := factoryComponentMemoryDir(comp, root); dir != "" {
		row.Path = agentkit.TildePath(dir)
		if f, ok := factoryComponentRead(filepath.Join(dir, filepath.FromSlash(comp.Install.Path)), comp.Install.Path); ok {
			found = append(found, f)
		}
	}
	if root == "" {
		return found
	}
	for _, rel := range comp.Track.Project {
		if f, ok := factoryComponentRead(filepath.Join(root, filepath.FromSlash(rel)), rel); ok {
			found = append(found, f)
		}
	}
	return found
}

func factoryComponentMemoryDir(comp agentkit.Component, root string) string {
	if !comp.Track.ClaudeProjectMemory {
		return ""
	}
	return agentkit.MemoryDir(root)
}

func factoryComponentStatus(comp agentkit.Component, row *factoryComponentRow, found []factoryComponentFile) {
	first := found[0]
	if !comp.Track.ClaudeProjectMemory {
		row.Path = first.rel
	} else {
		row.Entries = factoryMemoryEntries(first.body)
	}
	row.Digest, row.Bytes = first.digest, first.size
	row.UpdatedAt = first.mtime.UTC().Format(time.RFC3339)
	row.Status = factoryCompInstalled
	for _, other := range found[1:] {
		if other.digest != first.digest {
			row.Status = factoryCompDrift
			row.Detail = "mirror " + other.rel + " differs"
			return
		}
	}
	if sd, err := agentkit.StarterDigest(comp.ID); err == nil && sd == first.digest {
		row.Status = factoryCompStarter
		row.Detail = "starter file, not customized"
	}
}

func factoryComponentState(comp agentkit.Component, root string) factoryComponentRow {
	row := factoryComponentRow{ID: comp.ID, Kind: comp.Kind, Title: comp.Title, Status: factoryCompMissing, Path: comp.Install.Path}
	if found := factoryComponentFound(comp, root, &row); len(found) > 0 {
		factoryComponentStatus(comp, &row, found)
	}
	return row
}

func factoryMemoryEntries(body []byte) int {
	n := 0
	for _, line := range bytes.Split(body, []byte("\n")) {
		if bytes.HasPrefix(line, []byte("- [")) {
			n++
		}
	}
	return n
}
