//go:build !mas

package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

type desktopRollbackState struct {
	PreviousVersion string    `json:"previous_version"`
	RetainedBinary  string    `json:"retained_binary"`
	RecordedAt      time.Time `json:"recorded_at"`
}

func rollbackStatePath() (string, error) {
	dir, err := appDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "rollback.json"), nil
}

func writeRollbackState(s desktopRollbackState) error {
	p, err := rollbackStatePath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}

func readRollbackState() (*desktopRollbackState, error) {
	p, err := rollbackStatePath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, nil
	}
	var s desktopRollbackState
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	if s.PreviousVersion == "" || s.RetainedBinary == "" {
		return nil, nil
	}
	return &s, nil
}

func retainPreviousBinaryForRollback(previousVersion string) error {
	exePath, err := osExecutable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}
	retained, err := stageRetainedCopy(exePath, exePath+".prev")
	if err != nil {
		return err
	}
	if previousVersion == "" {
		previousVersion = "unknown"
	}
	return writeRollbackState(desktopRollbackState{
		PreviousVersion: previousVersion,
		RetainedBinary:  retained,
		RecordedAt:      time.Now().UTC(),
	})
}

func stageRetainedCopy(src, dest string) (string, error) {
	if _, err := os.Stat(src); err != nil {
		return "", err
	}
	staged := fmt.Sprintf("%s.staging-%d", dest, os.Getpid())
	if err := copyFileMode(src, staged); err != nil {
		_ = os.Remove(staged)
		return "", err
	}
	if err := os.Rename(staged, dest); err != nil {
		_ = os.Remove(staged)
		return "", err
	}
	return dest, nil
}

func copyFileMode(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, cErr := io.Copy(out, in); cErr != nil {
		out.Close()
		return cErr
	}
	return out.Close()
}

var ErrNoRollbackPoint = errors.New("no previous desktop version is retained; nothing to roll back to.\n" +
	"      A rollback point is recorded automatically the next time an update is applied.")

type RollbackResult struct {
	Restored        bool
	PreviousVersion string
	RetainedBinary  string
	RecordedAt      time.Time
}

func RollbackCheck() (RollbackResult, error) {
	st, err := readRollbackState()
	if err != nil {
		return RollbackResult{}, err
	}
	if st == nil {
		return RollbackResult{}, ErrNoRollbackPoint
	}
	return RollbackResult{PreviousVersion: st.PreviousVersion, RetainedBinary: st.RetainedBinary, RecordedAt: st.RecordedAt}, nil
}

func RollbackRun() (RollbackResult, error) {
	if runtime.GOOS == "windows" {
		return RollbackResult{}, fmt.Errorf("desktop rollback is not supported on windows for the Wails build")
	}
	st, err := readRollbackState()
	if err != nil {
		return RollbackResult{}, err
	}
	if st == nil {
		return RollbackResult{}, ErrNoRollbackPoint
	}
	fi, statErr := os.Stat(st.RetainedBinary)
	if statErr != nil {
		return RollbackResult{}, fmt.Errorf("retained previous binary is missing at %s; nothing to roll back to", st.RetainedBinary)
	}
	if fi.Mode()&0o111 == 0 {
		return RollbackResult{}, fmt.Errorf("retained previous binary at %s is not executable; refusing to roll back", st.RetainedBinary)
	}

	exePath, err := osExecutable()
	if err != nil {
		return RollbackResult{}, err
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}

	if err := placeFileAtomically(st.RetainedBinary, exePath); err != nil {
		return RollbackResult{}, fmt.Errorf("rollback failed: %s (your existing install is untouched)", err.Error())
	}

	return RollbackResult{Restored: true, PreviousVersion: st.PreviousVersion, RetainedBinary: st.RetainedBinary, RecordedAt: st.RecordedAt}, nil
}

func placeFileAtomically(src, dest string) error {
	staged := fmt.Sprintf("%s.new-%d", dest, os.Getpid())
	if err := copyFileMode(src, staged); err != nil {
		_ = os.Remove(staged)
		return err
	}
	if err := os.Rename(staged, dest); err != nil {
		_ = os.Remove(staged)
		return err
	}
	return nil
}
