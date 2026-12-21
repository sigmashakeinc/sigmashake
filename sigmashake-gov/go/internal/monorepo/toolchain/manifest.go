package toolchain

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

const ManifestRel = ".sigmashake/mono.json"

type Project struct {
	Slug string `json:"slug"`
	Kind string `json:"kind"`
}

type Manifest struct {
	Schema       int       `json:"schema"`
	Name         string    `json:"name"`
	Slug         string    `json:"slug"`
	ModulePrefix string    `json:"modulePrefix"`
	Projects     []Project `json:"projects"`
}

func (m Manifest) HasKind(kind string) bool {
	for _, p := range m.Projects {
		if p.Kind == kind {
			return true
		}
	}
	return false
}

func ReadManifest(root string) (Manifest, error) {
	var m Manifest
	path := filepath.Join(root, filepath.FromSlash(ManifestRel))
	data, err := os.ReadFile(path)
	if err != nil {
		return m, fmt.Errorf("read mono manifest: %w", err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return m, nil
}

func FindRoot(start string) (string, bool) {
	dir := start
	for {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(ManifestRel)))
		if err == nil && !info.IsDir() {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}
