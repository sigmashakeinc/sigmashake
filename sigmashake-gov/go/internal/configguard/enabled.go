package configguard

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

type Mode string

const (
	ModeDetect  Mode = "detect"
	ModePrevent Mode = "prevent"
)

func normalizeMode(m string) Mode {
	if Mode(m) == ModePrevent {
		return ModePrevent
	}
	return ModeDetect
}

type enabledState struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode,omitempty"`
}

func (w *Watcher) statePath() string {
	if w.blobRoot != "" {
		return filepath.Join(filepath.Dir(w.blobRoot), "state.json")
	}
	return config.Path(w.domainDir(), "state.json")
}

func (w *Watcher) IsEnabled() bool {
	if w == nil {
		return false
	}
	return w.enabled.Load()
}

func (w *Watcher) loadEnabledState() {
	w.enabled.Store(true)
	w.modeMu.Lock()
	w.mode = ModeDetect
	w.modeMu.Unlock()

	data, err := os.ReadFile(w.statePath())
	if err != nil {
		return
	}
	var st enabledState
	if json.Unmarshal(data, &st) == nil {
		w.enabled.Store(st.Enabled)
		w.modeMu.Lock()
		w.mode = normalizeMode(st.Mode)
		w.modeMu.Unlock()
	}
}

func (w *Watcher) persistState() {
	p := w.statePath()
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	w.modeMu.Lock()
	mode := w.mode
	if mode == "" {
		mode = ModeDetect
	}
	w.modeMu.Unlock()
	st := enabledState{Enabled: w.enabled.Load(), Mode: string(mode)}
	if data, err := json.Marshal(st); err == nil {
		_ = atomicWrite(p, data, 0o600)
	}
}

func (w *Watcher) SetEnabled(on bool) bool {
	if w == nil {
		return false
	}
	w.enabled.Store(on)
	w.persistState()
	return on
}

func (w *Watcher) GetMode() Mode {
	if w == nil {
		return ModeDetect
	}
	w.modeMu.Lock()
	m := w.mode
	w.modeMu.Unlock()
	if m == "" {
		return ModeDetect
	}
	return m
}

func (w *Watcher) SetMode(mode Mode) Mode {
	if w == nil {
		return ModeDetect
	}
	m := normalizeMode(string(mode))
	w.modeMu.Lock()
	w.mode = m
	hook := w.onModeChange
	w.modeMu.Unlock()

	w.persistState()
	if hook != nil {
		hook(w.domain, m)
	}
	return m
}

func (w *Watcher) SetModeChangeHook(fn func(domain Domain, mode Mode)) {
	if w == nil {
		return
	}
	w.modeMu.Lock()
	w.onModeChange = fn
	w.modeMu.Unlock()
}
