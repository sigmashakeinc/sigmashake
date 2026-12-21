package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

type Switch struct {
	Enabled   bool      `json:"enabled"`
	UpdatedAt time.Time `json:"updatedAt"`
	OptIn     []string  `json:"optIn,omitempty"`
}

func SwitchPath(home string) string {
	return filepath.Join(home, ".sigmashake", "terminal", "disk-cleanup.json")
}

func ReadSwitch(home string) (Switch, error) {
	data, err := os.ReadFile(SwitchPath(home))
	if errors.Is(err, fs.ErrNotExist) {
		return Switch{}, nil
	}
	if err != nil {
		return Switch{}, fmt.Errorf("read the switch file: %w", err)
	}
	var s Switch
	if err := json.Unmarshal(data, &s); err != nil {
		return Switch{}, fmt.Errorf("parse the switch file %s: %w", SwitchPath(home), err)
	}
	return s, nil
}

func WriteSwitch(home string, s Switch) error {
	if s.UpdatedAt.IsZero() {
		s.UpdatedAt = time.Now().UTC()
	}
	if s.OptIn == nil {
		if old, err := ReadSwitch(home); err == nil {
			s.OptIn = old.OptIn
		}
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return writeFileAtomic(SwitchPath(home), append(data, '\n'))
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}
