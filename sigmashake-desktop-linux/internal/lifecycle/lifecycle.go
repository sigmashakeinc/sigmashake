package lifecycle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

const schemaVersion = 1

type State string

const (
	StateNormal       State = "NORMAL"
	StateQuiescing    State = "QUIESCING"
	StateRemoved      State = "REMOVED"
	StateReinstalling State = "REINSTALLING"
)

type Marker struct {
	SchemaVersion  int    `json:"schema_version"`
	State          State  `json:"state"`
	OperationID    string `json:"operation_id"`
	Actor          string `json:"actor"`
	UpdatedAt      string `json:"updated_at"`
	RecoveryDetail string `json:"recovery_detail,omitempty"`
}

type ReadResult struct {
	Marker       Marker
	LegacyNormal bool
	FailClosed   bool
	Err          error
}

func (r ReadResult) MayAdoptOrSpawn() bool {
	if r.FailClosed {
		return false
	}
	if r.LegacyNormal {
		return true
	}
	return r.Marker.State == StateNormal
}

func (r ReadResult) Message() string {
	if r.FailClosed {
		msg := "The governance daemon's lifecycle marker could not be read"
		if r.Err != nil {
			msg += ": " + r.Err.Error()
		}
		return msg + ". Run 'ssg doctor --fix' to repair it, then relaunch SigmaShake Desktop."
	}
	if !r.LegacyNormal && r.Marker.State != StateNormal {
		return fmt.Sprintf(
			"The governance daemon is currently %s (a package-remove/reinstall operation is in "+
				"progress on this machine) and cannot be started or adopted right now. "+
				"Wait for the operation to finish, or run 'ssg doctor --fix' if it appears stuck, "+
				"then relaunch SigmaShake Desktop.",
			r.Marker.State,
		)
	}
	return ""
}

func homeDir() string {
	if d := os.Getenv("HOME"); d != "" {
		return d
	}
	if d := os.Getenv("USERPROFILE"); d != "" {
		return d
	}
	d, _ := os.UserHomeDir()
	return d
}

func dataDir() string {
	if d := os.Getenv("SIGMASHAKE_TEST_DIR"); d != "" {
		return filepath.Join(d, ".sigmashake")
	}
	if d := os.Getenv("SIGMASHAKE_HOME"); d != "" {
		return d
	}
	return filepath.Join(homeDir(), ".sigmashake")
}

func MarkerPath() string { return filepath.Join(dataDir(), "lifecycle.json") }

func ReadForAdoptSpawn() ReadResult {
	raw, err := os.ReadFile(MarkerPath())
	if err != nil {
		if os.IsNotExist(err) {
			return ReadResult{
				LegacyNormal: true,
				Marker:       Marker{SchemaVersion: schemaVersion, State: StateNormal},
			}
		}
		return ReadResult{FailClosed: true, Err: fmt.Errorf("read marker: %w", err)}
	}
	var m Marker
	if err := json.Unmarshal(raw, &m); err != nil {
		return ReadResult{FailClosed: true, Err: fmt.Errorf("parse marker: %w", err)}
	}
	if m.SchemaVersion <= 0 || m.SchemaVersion > schemaVersion {
		return ReadResult{FailClosed: true, Err: fmt.Errorf("unknown schema_version %d", m.SchemaVersion)}
	}
	switch m.State {
	case StateNormal, StateQuiescing, StateRemoved, StateReinstalling:
	default:
		return ReadResult{FailClosed: true, Err: fmt.Errorf("unknown state %q", m.State)}
	}
	return ReadResult{Marker: m}
}
