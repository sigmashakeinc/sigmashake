package fleetmanage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	StateFileName       = "fleet-manage-state.json"
	FleetConfigFileName = "fleet.json"
	KeyringFileName     = "fleet-keyring.json"
	stateVersion        = 1
	maxStateBytes       = 1 << 20
)

func DefaultStateDir() string {
	return filepath.Dir(config.Path(StateFileName))
}

type State struct {
	Version int                        `json:"version"`
	SavedAt int64                      `json:"saved_at"`
	Reports map[string]json.RawMessage `json:"reports"`
	ETags   map[string]string          `json:"etags,omitempty"`
}

func (s State) Report(kind string) json.RawMessage {
	if s.Reports == nil {
		return nil
	}
	return s.Reports[kind]
}

func LoadState(dir string) (State, error) {
	empty := State{Version: stateVersion, Reports: map[string]json.RawMessage{}}
	raw, err := readBounded(filepath.Join(dir, StateFileName))
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return empty, errors.New("fleetmanage: the state file is not valid JSON")
	}
	if st.Version != stateVersion {
		return empty, fmt.Errorf("fleetmanage: state file version %d is not supported", st.Version)
	}
	if st.Reports == nil {
		st.Reports = map[string]json.RawMessage{}
	}
	for k, v := range st.Reports {
		var buf bytes.Buffer
		if json.Compact(&buf, v) == nil {
			st.Reports[k] = json.RawMessage(buf.Bytes())
		}
	}
	return st, nil
}

func SaveState(dir string, st State) error {
	st.Version = stateVersion
	if st.SavedAt == 0 {
		st.SavedAt = time.Now().UnixMilli()
	}
	if st.Reports == nil {
		st.Reports = map[string]json.RawMessage{}
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, StateFileName), append(raw, '\n'), 0o700)
}

type PublisherConfig struct {
	RulesetID string   `json:"ruleset_id"`
	Sources   []string `json:"sources"`
	Enabled   bool     `json:"enabled"`
}

type FleetConfig struct {
	AllowWeaken   bool             `json:"allow_weaken"`
	LocalRulesDir string           `json:"local_rules_dir"`
	Publisher     *PublisherConfig `json:"publisher,omitempty"`
}

func ReadFleetConfig(dir string) (FleetConfig, error) {
	raw, err := readBounded(filepath.Join(dir, FleetConfigFileName))
	if errors.Is(err, os.ErrNotExist) {
		return FleetConfig{}, nil
	}
	if err != nil {
		return FleetConfig{}, err
	}
	var fc FleetConfig
	if err := json.Unmarshal(raw, &fc); err != nil {
		return FleetConfig{}, errors.New("fleetmanage: fleet.json is not valid JSON")
	}
	return fc, nil
}

func readBounded(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("fleetmanage: not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxStateBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxStateBytes {
		return nil, errors.New("fleetmanage: file is over the size limit")
	}
	return raw, nil
}

func writeFileAtomic(path string, data []byte, dirMode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".fleet-manage-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if runtime.GOOS != "windows" {
		if err := tmp.Chmod(0o600); err != nil {
			return fail(err)
		}
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
