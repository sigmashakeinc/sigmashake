package window

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Frame struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type persistedStore struct {
	Version int              `json:"version"`
	Windows map[string]Frame `json:"windows"`
}

var statePathOverride string

func statePath() (string, error) {
	if statePathOverride != "" {
		return statePathOverride, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".sigmashake", "desktop-window-state.json"), nil
}

func emptyStore() persistedStore {
	return persistedStore{Version: 1, Windows: map[string]Frame{}}
}

func loadStore() persistedStore {
	p, err := statePath()
	if err != nil {
		return emptyStore()
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return emptyStore()
	}
	var s persistedStore
	if err := json.Unmarshal(data, &s); err != nil || s.Version != 1 || s.Windows == nil {
		return emptyStore()
	}
	return s
}

func saveStore(s persistedStore) error {
	p, err := statePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func isValid(f Frame) bool {
	return f.Width >= 200 && f.Height >= 150
}

func LoadFrame(id string) (Frame, bool) {
	f, ok := loadStore().Windows[id]
	if !ok || !isValid(f) {
		return Frame{}, false
	}
	return f, true
}

var (
	mu     sync.Mutex
	timers = map[string]*time.Timer{}
)

var debounceDelay = 600 * time.Millisecond

func SaveFrame(id string, f Frame) {
	if !isValid(f) {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	if t, ok := timers[id]; ok {
		t.Stop()
	}
	timers[id] = time.AfterFunc(debounceDelay, func() { FlushFrame(id, f) })
}

func FlushFrame(id string, f Frame) {
	if !isValid(f) {
		return
	}
	mu.Lock()
	if t, ok := timers[id]; ok {
		t.Stop()
		delete(timers, id)
	}
	mu.Unlock()
	s := loadStore()
	s.Windows[id] = f
	_ = saveStore(s)
}
