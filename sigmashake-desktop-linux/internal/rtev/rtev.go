package rtev

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	EnvDir        = "SSG_DESKTOP_RTEV_DIR"
	EnvAppVersion = "SSG_DESKTOP_RTEV_APP_VERSION"

	LevelRunningApp      = "running-app"
	LevelInProcessWebKit = "in-process-webkit"

	StatusPass    = "pass"
	StatusPartial = "partial"
	StatusFail    = "fail"

	osLinux = "linux"
)

type Sentinel struct {
	FeatureID  string `json:"featureId"`
	OS         string `json:"os"`
	Level      string `json:"level"`
	Status     string `json:"status"`
	Evidence   string `json:"evidence"`
	CheckedAt  int64  `json:"checkedAt"`
	AppVersion string `json:"appVersion"`
	ExeSha256  string `json:"exeSha256"`
	PID        *int   `json:"pid"`
	Blocker    string `json:"blocker"`
}

func Dir() string {
	return strings.TrimSpace(os.Getenv(EnvDir))
}

func validID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_'
		if !ok {
			return false
		}
	}
	return true
}

func validate(s *Sentinel) error {
	if !validID(s.FeatureID) {
		return fmt.Errorf("rtev: featureId %q is not valid", s.FeatureID)
	}
	if err := validateOS(s); err != nil {
		return err
	}
	if err := validateLevelStatus(s); err != nil {
		return err
	}
	if strings.TrimSpace(s.Evidence) == "" {
		return errors.New("rtev: evidence is empty")
	}
	if s.Level == LevelRunningApp && strings.TrimSpace(s.ExeSha256) == "" {
		return errors.New("rtev: level running-app needs exeSha256")
	}
	if s.CheckedAt == 0 {
		s.CheckedAt = time.Now().UnixMilli()
	}
	if s.AppVersion == "" {
		s.AppVersion = os.Getenv(EnvAppVersion)
	}
	return nil
}

func validateOS(s *Sentinel) error {
	if s.OS == "" {
		s.OS = osLinux
	}
	if s.OS != osLinux {
		return fmt.Errorf("rtev: os %q is not %q", s.OS, osLinux)
	}
	return nil
}

func validateLevelStatus(s *Sentinel) error {
	switch s.Level {
	case LevelRunningApp, LevelInProcessWebKit:
	default:
		return fmt.Errorf("rtev: level %q is not known", s.Level)
	}
	switch s.Status {
	case StatusPass, StatusPartial, StatusFail:
	default:
		return fmt.Errorf("rtev: status %q is not known", s.Status)
	}
	return nil
}

func encodeSentinel(s Sentinel) ([]byte, error) {
	body, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(body, '\n'), nil
}

var createTemp = os.CreateTemp

func writeTemp(dir string, body []byte) (string, error) {
	tmp, err := createTemp(dir, ".rtev-*.tmp")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	fail := func(err error, closeFirst bool) (string, error) {
		if closeFirst {
			_ = tmp.Close()
		}
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Chmod(0o600); err != nil {
		return fail(err, true)
	}
	if _, err := tmp.Write(body); err != nil {
		return fail(err, true)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err, true)
	}
	if err := tmp.Close(); err != nil {
		return fail(err, false)
	}
	return tmpName, nil
}

func Write(s Sentinel) (string, error) {
	dir := Dir()
	if dir == "" {
		return "", nil
	}
	if err := validate(&s); err != nil {
		return "", err
	}
	body, err := encodeSentinel(s)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmpName, err := writeTemp(dir, body)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, s.FeatureID+".json")
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return path, nil
}
