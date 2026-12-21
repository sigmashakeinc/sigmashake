package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const stateFile = "state.json"

type VolumeState struct {
	ID         string `json:"id"`
	TotalBytes uint64 `json:"totalBytes"`
	FloorBytes uint64 `json:"floorBytes"`
	FreeBefore uint64 `json:"freeBefore"`
	FreeAfter  uint64 `json:"freeAfter"`
}

type AlertStamp struct {
	PostedAt time.Time `json:"postedAt"`
	TriedAt  time.Time `json:"triedAt"`
}

type State struct {
	LastRun        time.Time             `json:"lastRun"`
	LastBelowRun   time.Time             `json:"lastBelowRun"`
	LastSweep      time.Time             `json:"lastSweep"`
	LastRoutineRun time.Time             `json:"lastRoutineRun"`
	Mode           string                `json:"mode"`
	Volumes        []VolumeState         `json:"volumes"`
	FreedByClass   map[string]int64      `json:"freedByClass"`
	Alerts         map[string]AlertStamp `json:"alerts,omitempty"`
	Errors         []string              `json:"errors"`
	ExitCode       int                   `json:"exitCode"`
}

func DefaultStateDir(home string) string {
	return filepath.Join(home, ".sigmashake", "diskd")
}

func LoadState(dir string) (st State, found bool, err error) {
	data, err := os.ReadFile(filepath.Join(dir, stateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return State{}, false, nil
	}
	if err != nil {
		return State{}, false, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return State{}, false, fmt.Errorf("state file %s: %w", filepath.Join(dir, stateFile), err)
	}
	return st, true, nil
}

func writeState(dir string, st State) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(dir, stateFile, append(data, '\n'))
}

func writeAtomic(dir, name string, data []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, name+".*.tmp")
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
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

const monoFile = "mono"

func SaveMono(dir, mono string) error {
	return writeAtomic(dir, monoFile, []byte(mono+"\n"))
}

func LoadMono(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, monoFile))
	if err != nil {
		return ""
	}
	mono := strings.TrimSpace(string(data))
	if !filepath.IsAbs(mono) {
		return ""
	}
	return mono
}
