package server

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
)

func pluginSeedWriteIfChanged(path string, data []byte, write func(string, []byte, fs.FileMode) error) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	return true, write(path, data, 0o644)
}

func pluginSeedReadInstall(installPath string) map[string]any {
	raw, err := os.ReadFile(installPath)
	if err != nil {
		return nil
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	return doc
}

func pluginSeedIsMarketplaceInstall(record map[string]any) bool {
	source, _ := record["source"].(string)
	return source != pluginsSourceLocal && record["source_pack_id"] != nil
}
