package agenttoggles

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

func Load(path string) (*File, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return NewEmptyFile(), nil
		}
		return nil, fmt.Errorf("could not read %s: %w", path, err)
	}

	var f File
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf(
			"%s is not valid JSON (%v) — fix the file, or reset to defaults by deleting it: rm %s",
			path, err, path)
	}
	if f.Version != SchemaVersion {
		return nil, fmt.Errorf(
			"%s has unknown schema version %d (expected %d) — fix the file, or reset to defaults by deleting it: rm %s",
			path, f.Version, SchemaVersion, path)
	}
	return &f, nil
}

func Save(path string, f *File) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}

	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode agent-toggles.json: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".agent-toggles-*.json.tmp")
	if err != nil {
		return fmt.Errorf("could not create temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("could not chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("could not write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("could not sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("could not move temp file into place at %s: %w", path, err)
	}
	return nil
}
