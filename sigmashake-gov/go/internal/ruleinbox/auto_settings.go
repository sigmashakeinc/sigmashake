package ruleinbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
)

const (
	autoSettingsFile = "auto.json"
	AutoPauseFile    = "AUTO_PAUSE"
	AutoEnv          = "SSG_RULES_INBOX_AUTO"
	maxAutoFileBytes = 1 << 20
)

type AutoSettings struct {
	Enabled   bool   `json:"enabled"`
	UpdatedAt string `json:"updatedAt"`
	UpdatedBy string `json:"updatedBy"`
}

func readSmallFile(path string) ([]byte, bool) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxAutoFileBytes {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > maxAutoFileBytes {
		return nil, false
	}
	return data, true
}

func LoadAutoSettings(dir string) AutoSettings {
	data, ok := readSmallFile(filepath.Join(dir, autoSettingsFile))
	if !ok {
		return AutoSettings{}
	}
	var s AutoSettings
	if err := json.Unmarshal(data, &s); err != nil {
		return AutoSettings{}
	}
	return s
}

func SaveAutoSettings(dir string, enabled bool, by string, now time.Time) (AutoSettings, error) {
	s := AutoSettings{Enabled: enabled, UpdatedAt: now.UTC().Format(time.RFC3339), UpdatedBy: by}
	data, err := json.Marshal(s)
	if err != nil {
		return AutoSettings{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return AutoSettings{}, err
	}
	if err := allowrule.WriteFileAtomic(filepath.Join(dir, autoSettingsFile), data, 0o600); err != nil {
		return AutoSettings{}, err
	}
	return s, nil
}

func AutoPaused(dir string) bool {
	if os.Getenv(AutoEnv) == "0" {
		return true
	}
	_, err := os.Lstat(filepath.Join(dir, AutoPauseFile))
	return err == nil || !os.IsNotExist(err)
}

func AutoActive(dir string) bool {
	return LoadAutoSettings(dir).Enabled && !AutoPaused(dir)
}
