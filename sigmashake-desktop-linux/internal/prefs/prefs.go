package prefs

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
)

const fileName = "desktop-linux-prefs.json"

type Prefs struct {
	GPUAccel string `json:"gpuAccel,omitempty"`

	Backend string `json:"backend,omitempty"`

	WindowOpacity string `json:"windowOpacity,omitempty"`

	KeepSessions string `json:"keepSessions,omitempty"`
}

func Path() string {
	return filepath.Join(daemon.SigmashakeHome(), fileName)
}

func Load() (Prefs, error) {
	raw, err := os.ReadFile(Path())
	if err != nil {
		return Prefs{}, nil
	}
	var p Prefs
	if err := json.Unmarshal(raw, &p); err != nil {
		return Prefs{}, err
	}
	return p, nil
}

func Save(p Prefs) error {
	dir := daemon.SigmashakeHome()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	dst := Path()
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return os.WriteFile(dst, data, 0o600)
	}
	if err := os.Rename(tmp, dst); err != nil {
		return os.WriteFile(dst, data, 0o600)
	}
	return nil
}
