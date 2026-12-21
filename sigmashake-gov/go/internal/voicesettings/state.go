package voicesettings

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	DefaultSecretName        = "NVIDIA_API_KEY"
	DefaultModel             = "nemotron-voicechat"
	DefaultTalkback          = "command"
	DefaultTurnMode          = "server_vad"
	DefaultInputSampleRate   = 24000
	DefaultOutputSampleRate  = 24000
	DefaultSessionMaxSeconds = 290
)

const CurrentSchemaVersion = 3

const legacyDefaultEndpoint = "wss://s2s.sigmashake.com/v1/realtime"

//goperf:ignore GP001 wire key order
type State struct {
	Enabled           bool   `json:"enabled"`
	Endpoint          string `json:"endpoint"`
	SecretName        string `json:"secretName"`
	NvcfFunctionId    string `json:"nvcfFunctionId"`
	Direct            bool   `json:"direct"`
	Model             string `json:"model"`
	Talkback          string `json:"talkback"`
	TurnMode          string `json:"turnMode"`
	InputSampleRate   int    `json:"inputSampleRate"`
	OutputSampleRate  int    `json:"outputSampleRate"`
	SessionMaxSeconds int    `json:"sessionMaxSeconds"`
	SchemaVersion     int    `json:"schemaVersion"`
}

func Defaults() State {
	return State{
		Enabled:           true,
		Endpoint:          "",
		SecretName:        DefaultSecretName,
		NvcfFunctionId:    "",
		Direct:            false,
		Model:             DefaultModel,
		Talkback:          DefaultTalkback,
		TurnMode:          DefaultTurnMode,
		InputSampleRate:   DefaultInputSampleRate,
		OutputSampleRate:  DefaultOutputSampleRate,
		SessionMaxSeconds: DefaultSessionMaxSeconds,
		SchemaVersion:     CurrentSchemaVersion,
	}
}

type Store struct {
	path           string
	lockPath       string
	daemonLockPath string

	commitMu sync.Mutex

	gate           sync.RWMutex
	published      State
	criticalEpoch  uint64
	statusRevision uint64
}

func New() *Store {
	return newWithPath(config.Path("voice-s2s", "state.json"))
}

func newWithPath(path string) *Store {
	s := &Store{
		path:           path,
		lockPath:       path + ".lock",
		daemonLockPath: path + ".daemon.lock",
	}
	s.published, _ = s.loadFromDisk()
	return s
}

func (s *Store) loadFromDisk() (State, bool) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return Defaults(), false
	}

	var probe struct {
		SchemaVersion *int `json:"schemaVersion"`
	}
	oldSchema := true
	if json.Unmarshal(data, &probe) == nil && probe.SchemaVersion != nil && *probe.SchemaVersion >= CurrentSchemaVersion {
		oldSchema = false
	}

	st := Defaults()
	if json.Unmarshal(data, &st) != nil {
		return Defaults(), false
	}
	st = normalizeBlanks(st)

	migrated := false
	if oldSchema && !st.Enabled {
		st.Enabled = true
		migrated = true
	}
	if oldSchema && st.Endpoint == legacyDefaultEndpoint {
		st.Endpoint = ""
		migrated = true
	}
	st.SchemaVersion = CurrentSchemaVersion
	return st, migrated
}

func normalizeBlanks(st State) State {
	if st.SecretName == "" {
		st.SecretName = DefaultSecretName
	}
	if st.Model == "" {
		st.Model = DefaultModel
	}
	if st.Talkback == "" {
		st.Talkback = DefaultTalkback
	}
	if st.TurnMode == "" {
		st.TurnMode = DefaultTurnMode
	}
	if st.InputSampleRate <= 0 {
		st.InputSampleRate = DefaultInputSampleRate
	}
	if st.OutputSampleRate <= 0 {
		st.OutputSampleRate = DefaultOutputSampleRate
	}
	if st.SessionMaxSeconds <= 0 {
		st.SessionMaxSeconds = DefaultSessionMaxSeconds
	}
	return st
}

func criticalChanged(prev, next State) bool {
	return prev.Enabled != next.Enabled ||
		prev.Endpoint != next.Endpoint ||
		prev.SecretName != next.SecretName ||
		prev.NvcfFunctionId != next.NvcfFunctionId ||
		prev.Direct != next.Direct
}

var fsyncDirFunc = fsyncDir

func fsyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}

func (s *Store) writeTempAndRename(next State) error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".vs-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpName, s.path)
}

func (s *Store) Update(fn func(cur State) (State, error)) (State, error) {
	s.commitMu.Lock()
	defer s.commitMu.Unlock()

	unlock, err := lockExclusive(s.lockPath)
	if err != nil {
		return State{}, fmt.Errorf("voicesettings: acquire %s: %w", s.lockPath, err)
	}
	defer unlock()

	cur, migrated := s.loadFromDisk()
	next, err := fn(cur)
	if err != nil {
		return State{}, err
	}
	next = normalizeBlanks(next)
	next.SchemaVersion = CurrentSchemaVersion

	if err := s.writeTempAndRename(next); err != nil {
		return State{}, err
	}

	s.gate.Lock()
	s.published = next
	if criticalChanged(cur, next) {
		s.criticalEpoch++
	}
	s.statusRevision++
	s.gate.Unlock()

	if derr := fsyncDirFunc(filepath.Dir(s.path)); derr != nil {
		log.Printf("voicesettings: rename durability unconfirmed (parent dir fsync failed): %v", derr)
	}

	if migrated {
		log.Printf("voicesettings: migrated schema — enabled default flipped false→true (schemaVersion %d)", CurrentSchemaVersion)
	}

	return next, nil
}

func (s *Store) Get() State {
	s.gate.RLock()
	defer s.gate.RUnlock()
	return s.published
}

func (s *Store) RLockedSnapshot(fn func(st State, epoch uint64) error) error {
	s.gate.RLock()
	defer s.gate.RUnlock()
	return fn(s.published, s.criticalEpoch)
}

func (s *Store) CriticalEpoch() uint64 {
	s.gate.RLock()
	defer s.gate.RUnlock()
	return s.criticalEpoch
}
