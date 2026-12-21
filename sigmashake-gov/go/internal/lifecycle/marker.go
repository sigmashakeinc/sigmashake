package lifecycle

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const SchemaVersion = 1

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

	OwnerPID        int      `json:"owner_pid,omitempty"`
	OwnerStartToken string   `json:"owner_start_token,omitempty"`
	OwnerExecutable string   `json:"owner_executable,omitempty"`
	CleanupSteps    []string `json:"cleanup_steps,omitempty"`
}

const (
	ActorUninstall = "cli-uninstall"
	ActorInit      = "cli-init"
	ActorDoctor    = "cli-doctor"
)

const (
	StepHookStrip        = "hook-strip"
	StepAutostartDisable = "autostart-disable"
	StepEvalDaemonStop   = "eval-daemon-stop"
	StepServeStopAttempt = "serve-stop-attempt"
)

func DefaultCleanupSteps() []string {
	return []string{StepHookStrip, StepAutostartDisable, StepEvalDaemonStop, StepServeStopAttempt}
}

var allowedTransitions = map[State]map[State]bool{
	StateNormal:       {StateQuiescing: true},
	StateQuiescing:    {StateQuiescing: true, StateRemoved: true},
	StateRemoved:      {StateReinstalling: true},
	StateReinstalling: {StateReinstalling: true, StateNormal: true},
}

var ErrIllegalTransition = errors.New("lifecycle: illegal state transition")

func MarkerPath() string { return config.Path("lifecycle.json") }

func LockPath() string { return config.Path("lifecycle.lock") }

type ReadResult struct {
	Marker       Marker
	LegacyNormal bool
	FailClosed   bool
	Err          error
}

func ReadForAdoptSpawn() ReadResult {
	raw, err := os.ReadFile(MarkerPath())
	if err != nil {
		if os.IsNotExist(err) {
			return ReadResult{
				LegacyNormal: true,
				Marker:       Marker{SchemaVersion: SchemaVersion, State: StateNormal},
			}
		}
		return ReadResult{FailClosed: true, Err: fmt.Errorf("lifecycle: read marker: %w", err)}
	}
	var m Marker
	if err := json.Unmarshal(raw, &m); err != nil {
		return ReadResult{FailClosed: true, Err: fmt.Errorf("lifecycle: parse marker: %w", err)}
	}
	if m.SchemaVersion <= 0 || m.SchemaVersion > SchemaVersion {
		return ReadResult{FailClosed: true, Err: fmt.Errorf("lifecycle: unknown schema_version %d", m.SchemaVersion)}
	}
	switch m.State {
	case StateNormal, StateQuiescing, StateRemoved, StateReinstalling:
	default:
		return ReadResult{FailClosed: true, Err: fmt.Errorf("lifecycle: unknown state %q", m.State)}
	}
	return ReadResult{Marker: m}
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

func currentOrSynthesizedNormal(r ReadResult) Marker {
	if r.LegacyNormal {
		return Marker{SchemaVersion: SchemaVersion, State: StateNormal}
	}
	return r.Marker
}

var marshalIndent = json.MarshalIndent

func writeMarker(m Marker) error {
	b, err := marshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteDurable(MarkerPath(), b)
}

type OwnerIdentity struct {
	PID        int
	StartToken string
	Executable string
}

func CurrentOwnerIdentity() OwnerIdentity {
	exe, _ := os.Executable()
	pid := os.Getpid()
	token, _ := processStartToken(pid)
	return OwnerIdentity{PID: pid, StartToken: token, Executable: exe}
}

func RunQuiesceOperation(operationID string, owner OwnerIdentity, cleanupSteps []string, cleanup func() (caveat string, err error)) error {
	release, err := lockExclusive(LockPath())
	if err != nil {
		return fmt.Errorf("lifecycle: acquire lock: %w", err)
	}
	defer release()

	read := ReadForAdoptSpawn()
	if read.FailClosed {
		return fmt.Errorf("lifecycle: refusing to start over an unreadable marker (run `ssg doctor --fix`): %w", read.Err)
	}
	current := currentOrSynthesizedNormal(read)

	switch current.State {
	case StateNormal:
	case StateQuiescing:
		if current.OperationID != operationID {
			return fmt.Errorf("%w: another package-remove operation (%s) is already QUIESCING",
				ErrIllegalTransition, current.OperationID)
		}
	default:
		return fmt.Errorf("%w: %s -> %s", ErrIllegalTransition, current.State, StateQuiescing)
	}

	quiescing := Marker{
		SchemaVersion:   SchemaVersion,
		State:           StateQuiescing,
		OperationID:     operationID,
		Actor:           ActorUninstall,
		UpdatedAt:       nowRFC3339(),
		OwnerPID:        owner.PID,
		OwnerStartToken: owner.StartToken,
		OwnerExecutable: owner.Executable,
		CleanupSteps:    cleanupSteps,
	}
	if err := writeMarker(quiescing); err != nil {
		return fmt.Errorf("lifecycle: durably write QUIESCING: %w", err)
	}

	caveat, cleanupErr := cleanup()
	if cleanupErr != nil {
		failed := quiescing
		failed.RecoveryDetail = cleanupErr.Error()
		failed.UpdatedAt = nowRFC3339()
		if werr := writeMarker(failed); werr != nil {
			return fmt.Errorf("lifecycle: durably record cleanup failure: %w (cleanup error: %v)", werr, cleanupErr)
		}
		return cleanupErr
	}

	removed := Marker{
		SchemaVersion:  SchemaVersion,
		State:          StateRemoved,
		OperationID:    operationID,
		Actor:          ActorUninstall,
		UpdatedAt:      nowRFC3339(),
		RecoveryDetail: caveat,
	}
	return writeMarker(removed)
}

func BeginReinstall(operationID string) error {
	release, err := lockExclusive(LockPath())
	if err != nil {
		return fmt.Errorf("lifecycle: acquire lock: %w", err)
	}
	defer release()

	read := ReadForAdoptSpawn()
	if read.FailClosed {
		return fmt.Errorf("lifecycle: refusing reinstall over an unreadable marker (run `ssg doctor --fix`): %w", read.Err)
	}
	current := currentOrSynthesizedNormal(read)

	switch current.State {
	case StateNormal:
		return nil
	case StateRemoved:
	case StateReinstalling:
		if current.OperationID != operationID {
			return fmt.Errorf("%w: another reinstall (%s) is already in progress", ErrIllegalTransition, current.OperationID)
		}
	default:
		return fmt.Errorf("%w: %s -> %s", ErrIllegalTransition, current.State, StateReinstalling)
	}

	next := Marker{
		SchemaVersion: SchemaVersion,
		State:         StateReinstalling,
		OperationID:   operationID,
		Actor:         ActorInit,
		UpdatedAt:     nowRFC3339(),
	}
	return writeMarker(next)
}

func CompleteReinstall(operationID string) error {
	release, err := lockExclusive(LockPath())
	if err != nil {
		return fmt.Errorf("lifecycle: acquire lock: %w", err)
	}
	defer release()

	read := ReadForAdoptSpawn()
	if read.FailClosed {
		return fmt.Errorf("lifecycle: refusing to complete reinstall over an unreadable marker: %w", read.Err)
	}
	if read.LegacyNormal || read.Marker.State == StateNormal {
		return nil
	}
	if read.Marker.State != StateReinstalling {
		return fmt.Errorf("%w: %s -> %s", ErrIllegalTransition, read.Marker.State, StateNormal)
	}
	if read.Marker.OperationID != operationID {
		return fmt.Errorf("%w: reinstall operation_id mismatch", ErrIllegalTransition)
	}

	next := Marker{
		SchemaVersion: SchemaVersion,
		State:         StateNormal,
		OperationID:   operationID,
		Actor:         ActorInit,
		UpdatedAt:     nowRFC3339(),
	}
	return writeMarker(next)
}

type DoctorRepairResult struct {
	Action string
	Detail string
}

func RepairAbandonedQuiescing(resumeCleanup func(steps []string) (caveat string, err error)) (DoctorRepairResult, error) {
	release, err := lockExclusive(LockPath())
	if err != nil {
		return DoctorRepairResult{}, fmt.Errorf("lifecycle: acquire lock: %w", err)
	}
	defer release()

	read := ReadForAdoptSpawn()
	if res, done := doctorRepairSkip(read); done {
		return res, nil
	}
	m := read.Marker

	if m.OwnerPID > 0 && OwnerStillAlive(m.OwnerPID, m.OwnerStartToken, m.OwnerExecutable) {
		return DoctorRepairResult{
			Action: "refused-owner-alive",
			Detail: fmt.Sprintf("pid %d (operation %s) appears to still be running this uninstall", m.OwnerPID, m.OperationID),
		}, nil
	}

	caveat, cleanupErr := resumeCleanup(m.CleanupSteps)
	if cleanupErr != nil {
		return doctorResumeFailed(m, cleanupErr)
	}

	removed := Marker{
		SchemaVersion:  SchemaVersion,
		State:          StateRemoved,
		OperationID:    m.OperationID,
		Actor:          ActorDoctor,
		UpdatedAt:      nowRFC3339(),
		RecoveryDetail: caveat,
	}
	if werr := writeMarker(removed); werr != nil {
		return DoctorRepairResult{}, werr
	}
	return DoctorRepairResult{Action: "resumed-cleanup", Detail: caveat}, nil
}

func doctorRepairSkip(read ReadResult) (res DoctorRepairResult, done bool) {
	if read.FailClosed {
		return DoctorRepairResult{Action: "refused-corrupt", Detail: read.Err.Error()}, true
	}
	if read.LegacyNormal || read.Marker.State != StateQuiescing {
		state := StateNormal
		if !read.LegacyNormal {
			state = read.Marker.State
		}
		return DoctorRepairResult{Action: "not-applicable", Detail: string(state)}, true
	}
	return DoctorRepairResult{}, false
}

func doctorResumeFailed(m Marker, cleanupErr error) (DoctorRepairResult, error) {
	failed := m
	failed.RecoveryDetail = "doctor --fix resume: " + cleanupErr.Error()
	failed.UpdatedAt = nowRFC3339()
	if werr := writeMarker(failed); werr != nil {
		return DoctorRepairResult{}, werr
	}
	return DoctorRepairResult{Action: "resume-failed", Detail: cleanupErr.Error()}, nil
}

func OwnerStillAlive(pid int, startToken, executable string) bool {
	switch processStatusFn(pid) {
	case processDeadKind:
		return false
	case processUnknownKind:
		return true
	}
	return ownerIdentityHolds(pid, startToken, executable)
}

var processStatusFn = processStatus

type OwnerState int

const (
	OwnerGone OwnerState = iota
	OwnerAlive
	OwnerInconclusive
)

func OwnerProbe(pid int, startToken, executable string) OwnerState {
	switch processStatusFn(pid) {
	case processDeadKind:
		return OwnerGone
	case processUnknownKind:
		if startToken == "" {
			return OwnerInconclusive
		}
		if _, ok := processStartToken(pid); !ok {
			return OwnerInconclusive
		}
	}
	if ownerIdentityHolds(pid, startToken, executable) {
		return OwnerAlive
	}
	return OwnerGone
}

func ownerIdentityHolds(pid int, startToken, executable string) bool {
	if startToken != "" {
		curToken, ok := processStartToken(pid)
		if !ok {
			return true
		}
		if curToken != startToken {
			return false
		}
	}
	if executable != "" {
		if curExe, ok := processExecutablePath(pid); ok && curExe != "" && curExe != executable {
			return false
		}
	}
	return true
}
