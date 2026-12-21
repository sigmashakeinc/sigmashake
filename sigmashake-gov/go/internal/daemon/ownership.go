package daemon

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/procsweep"
)

const daemonOwnerFilename = "owner.json"

type daemonOwnershipRecord struct {
	Birth      string `json:"birth"`
	Cwd        string `json:"cwd"`
	Executable string `json:"executable"`
	Nonce      string `json:"nonce"`
	PID        int    `json:"pid"`
	Version    int    `json:"version"`
	Workspace  string `json:"workspace"`
}

type daemonOwnershipLease struct {
	path                string
	record              daemonOwnershipRecord
	recoveredStaleOwner bool
}

type ownershipLiveOwnerError struct {
	lockPath string
	pid      int
}

func (e *ownershipLiveOwnerError) Error() string {
	return fmt.Sprintf(
		"ownership lock %s is held by live ssg daemon pid %d (identity verified: pid, birth token, executable, workspace); it was not reclaimed. If its endpoint does not answer, `ssg daemon --stop` cannot reach it: terminate pid %d, then retry",
		e.lockPath, e.pid, e.pid)
}

func daemonOwnershipPath(socketPath string) string { return socketPath + ".owner" }

func newOwnershipRecord() (daemonOwnershipRecord, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return daemonOwnershipRecord{}, fmt.Errorf("ownership nonce: %w", err)
	}
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return daemonOwnershipRecord{}, fmt.Errorf("ownership executable unavailable: %w", err)
	}
	birth, ok := processBirthToken(os.Getpid())
	if !ok || birth == "" {
		return daemonOwnershipRecord{}, errors.New("ownership process birth token unavailable")
	}
	cwd, err := os.Getwd()
	if err != nil || cwd == "" {
		return daemonOwnershipRecord{}, fmt.Errorf("ownership cwd unavailable: %w", err)
	}
	return daemonOwnershipRecord{
		Version:    1,
		Nonce:      hex.EncodeToString(random[:]),
		PID:        os.Getpid(),
		Executable: exe,
		Workspace:  config.WorkspaceHash(),
		Birth:      birth,
		Cwd:        cwd,
	}, nil
}

func validOwnershipRecord(record daemonOwnershipRecord) bool {
	return record.Version == 1 && validOwnershipNonce(record.Nonce) && record.PID > 0 &&
		record.Executable != "" && record.Workspace != "" && record.Birth != "" && record.Cwd != ""
}

func validOwnershipNonce(nonce string) bool {
	_, err := hex.DecodeString(nonce)
	return len(nonce) == 64 && err == nil
}

func decodeOwnershipRecord(raw []byte) (daemonOwnershipRecord, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	first, err := decoder.Token()
	if err != nil || first != json.Delim('{') {
		return daemonOwnershipRecord{}, errors.New("ownership record is not an object")
	}
	if err := scanOwnershipRecordKeys(decoder); err != nil {
		return daemonOwnershipRecord{}, err
	}
	decoder = json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var record daemonOwnershipRecord
	if err := decoder.Decode(&record); err != nil {
		return daemonOwnershipRecord{}, err
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return daemonOwnershipRecord{}, err
	}
	if !validOwnershipRecord(record) {
		return daemonOwnershipRecord{}, errors.New("ownership record has invalid values")
	}
	return record, nil
}

func scanOwnershipRecordKeys(decoder *json.Decoder) error {
	seen := make(map[string]bool, 7)
	allowed := map[string]bool{
		"birth": true, "cwd": true, "executable": true, "nonce": true,
		"pid": true, "version": true, "workspace": true,
	}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok || !allowed[key] || seen[key] {
			return errors.New("ownership record has duplicate or unknown fields")
		}
		seen[key] = true
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return err
		}
	}
	if _, err := decoder.Token(); err != nil {
		return err
	}
	if len(seen) != len(allowed) {
		return errors.New("ownership record is incomplete")
	}
	return nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	err := decoder.Decode(&extra)
	if err == io.EOF {
		return nil
	}
	if err == nil {
		return errors.New("ownership record has trailing JSON")
	}
	return err
}

func readOwnershipRecord(lockPath string) (daemonOwnershipRecord, error) {
	raw, err := os.ReadFile(filepath.Join(lockPath, daemonOwnerFilename))
	if err != nil {
		return daemonOwnershipRecord{}, err
	}
	return decodeOwnershipRecord(raw)
}

func ownershipRecordsEqual(left, right daemonOwnershipRecord) bool {
	return left == right
}

func ownershipRecordStatus(record daemonOwnershipRecord) daemonPIDStatus {
	if !validOwnershipRecord(record) || record.Workspace != config.WorkspaceHash() {
		return daemonPIDUnknown
	}
	return ownershipRecordIdentityStatus(record)
}

func ownershipRecordIdentityStatus(record daemonOwnershipRecord) daemonPIDStatus {
	return classifyProcessIdentity(record.PID, record.Birth, record.Workspace, record.Cwd, record.Executable)
}

func classifyProcessIdentity(pid int, birth, workspace, cwd, executable string) daemonPIDStatus {
	currentBirth, readable := processBirthToken(pid)
	if readable {
		if currentBirth != birth {
			return daemonPIDStale
		}
		if processIsZombie(pid) {
			return daemonPIDStale
		}
		if procsweep.IsWorkspaceDaemonPIDWithExecutable(pid, workspace, cwd, executable) {
			return daemonPIDLive
		}
		return daemonPIDUnknown
	}
	switch processPIDStatus(pid) {
	case processDead:
		return daemonPIDStale
	default:
		return daemonPIDUnknown
	}
}

func ownershipRecordReclaimStatus(record daemonOwnershipRecord) daemonPIDStatus {
	if !validOwnershipRecord(record) {
		return daemonPIDUnknown
	}
	if record.Workspace != config.WorkspaceHash() {
		return ownershipRecordIdentityStatus(record)
	}
	return ownershipRecordStatus(record)
}

func syncOwnershipDirectory(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func publishOwnershipCandidate(lockPath string, record daemonOwnershipRecord) error {
	candidate := filepath.Join(filepath.Dir(lockPath), "."+filepath.Base(lockPath)+"."+record.Nonce+".candidate")
	if err := os.Mkdir(candidate, 0o700); err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(candidate)
		}
	}()
	recordBytes, err := json.Marshal(record)
	if err != nil {
		return err
	}
	recordBytes = append(recordBytes, '\n')
	recordPath := filepath.Join(candidate, daemonOwnerFilename)
	file, err := os.OpenFile(recordPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err = file.Write(recordBytes); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := syncOwnershipDirectory(candidate); err != nil {
		return err
	}
	if err := os.Rename(candidate, lockPath); err != nil {
		return err
	}
	published = true
	return syncOwnershipDirectory(filepath.Dir(lockPath))
}

var ownershipStatusFn = ownershipRecordReclaimStatus

func acquireDaemonOwnership(socketPath string) (*daemonOwnershipLease, error) {
	lockPath := daemonOwnershipPath(socketPath)
	sweepOrphanedStaleOwnershipCaptures(lockPath)
	record, err := newOwnershipRecord()
	if err != nil {
		return nil, err
	}
	recovered := false
	for attempt := 0; attempt < 4; attempt++ {
		res := acquireOwnershipAttempt(lockPath, socketPath, record, attempt, recovered)
		if res.recovered {
			recovered = true
		}
		if res.retry {
			continue
		}
		return res.lease, res.err
	}
	return nil, errors.New("ownership changed during acquisition")
}

type ownershipAttemptResult struct {
	lease     *daemonOwnershipLease
	err       error
	retry     bool
	recovered bool
}

func acquireOwnershipAttempt(lockPath, socketPath string, record daemonOwnershipRecord, attempt int, recovered bool) ownershipAttemptResult {
	if err := publishOwnershipCandidate(lockPath, record); err == nil {
		return ownershipVerifyPublished(lockPath, record, recovered)
	}

	observed, readErr := readOwnershipRecord(lockPath)
	if readErr != nil {
		return ownershipAttemptWedged(lockPath, socketPath, readErr)
	}
	if status := ownershipStatusFn(observed); status != daemonPIDStale {
		return ownershipAttemptResult{err: ownershipNotStaleError(lockPath, observed, status)}
	}
	return ownershipAttemptCapture(lockPath, record, observed, attempt)
}

func ownershipVerifyPublished(lockPath string, record daemonOwnershipRecord, recovered bool) ownershipAttemptResult {
	published, readErr := readOwnershipRecord(lockPath)
	if readErr != nil || !ownershipRecordsEqual(published, record) {
		return ownershipAttemptResult{err: errors.New("ownership publication verification failed")}
	}
	return ownershipAttemptResult{lease: &daemonOwnershipLease{path: lockPath, record: record, recoveredStaleOwner: recovered}}
}

func ownershipAttemptWedged(lockPath, socketPath string, readErr error) ownershipAttemptResult {
	cleared, recErr := recoverWedgedOwnershipLock(lockPath, socketPath, readErr)
	if recErr != nil {
		return ownershipAttemptResult{err: recErr}
	}
	if cleared {
		return ownershipAttemptResult{retry: true, recovered: true}
	}
	return ownershipAttemptResult{err: fmt.Errorf("ownership record unavailable: %w", readErr)}
}

func ownershipNotStaleError(lockPath string, observed daemonOwnershipRecord, status daemonPIDStatus) error {
	if observed.Workspace != config.WorkspaceHash() {
		return fmt.Errorf("ownership lock %s is held by a record for a different workspace (%s) that is not verifiably stale (%s); refusing to reclaim", lockPath, observed.Workspace, status)
	}
	if status == daemonPIDLive {
		return &ownershipLiveOwnerError{lockPath: lockPath, pid: observed.PID}
	}
	return fmt.Errorf(
		"ownership lock %s could not be classified (status: %s) — recorded owner pid %d could not be proven dead or alive (ambiguous or possibly-recycled pid), so it was not automatically reclaimed; if you are certain no ssg daemon owns this workspace, run `ssg daemon --stop` if the endpoint is reachable, or otherwise confirm pid %d is not a live process before manually removing %s",
		lockPath, status, observed.PID, observed.PID, lockPath)
}

func ownershipAttemptCapture(lockPath string, record, observed daemonOwnershipRecord, attempt int) ownershipAttemptResult {
	captured := fmt.Sprintf("%s.stale.%s.%d", lockPath, record.Nonce, attempt)
	if err := os.Rename(lockPath, captured); err != nil {
		if os.IsNotExist(err) {
			return ownershipAttemptResult{retry: true}
		}
		return ownershipAttemptResult{err: fmt.Errorf("capture stale ownership: %w", err)}
	}
	if err := syncOwnershipDirectory(filepath.Dir(lockPath)); err != nil {
		return ownershipAttemptResult{err: err}
	}
	capturedRecord, captureErr := readOwnershipRecord(captured)
	if captureErr != nil || !ownershipRecordsEqual(capturedRecord, observed) || ownershipRecordReclaimStatus(capturedRecord) != daemonPIDStale {
		_ = os.Rename(captured, lockPath)
		return ownershipAttemptResult{err: errors.New("captured ownership changed or became unverifiable")}
	}
	if err := os.RemoveAll(captured); err != nil {
		return ownershipAttemptResult{err: err}
	}
	if err := syncOwnershipDirectory(filepath.Dir(lockPath)); err != nil {
		return ownershipAttemptResult{err: err}
	}
	return ownershipAttemptResult{retry: true, recovered: true}
}

func ClearStaleOwnership(socketPath string) (bool, error) {
	lockPath := daemonOwnershipPath(socketPath)
	if _, err := os.Stat(lockPath); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	record, readErr := readOwnershipRecord(lockPath)
	if readErr != nil {
		return recoverWedgedOwnershipLock(lockPath, socketPath, readErr)
	}
	if status := ownershipRecordReclaimStatus(record); status != daemonPIDStale {
		return false, fmt.Errorf(
			"ownership lock %s is held by pid %d, which is not verifiably stale (%s); refusing to clear it",
			lockPath, record.PID, status)
	}
	if socketAlreadyLiveAtFn(socketPath) || liveWorkspaceDaemonPresentFn() {
		return false, fmt.Errorf(
			"ownership record for pid %d is stale but a live endpoint or workspace daemon was found; refusing to clear %s",
			record.PID, lockPath)
	}
	if err := os.RemoveAll(lockPath); err != nil {
		return false, fmt.Errorf("clear stale ownership lock %s: %w", lockPath, err)
	}
	if err := syncOwnershipDirectory(filepath.Dir(lockPath)); err != nil {
		return false, err
	}
	return true, nil
}

func recoverWedgedOwnershipLock(lockPath, socketPath string, readErr error) (bool, error) {
	if !ownershipRecordReadFailureEligibleForRecovery(readErr) {
		return false, nil
	}
	if socketAlreadyLiveAtFn(socketPath) || liveWorkspaceDaemonPresentFn() {
		return false, fmt.Errorf(
			"ownership lock %s has no readable owner record (%v) and a live endpoint or workspace daemon process was found; refusing to clear it automatically — run `ssg daemon --stop` to cleanly stop the owning daemon, then retry (do not hand-remove %s; that is what wedged this lock)",
			lockPath, readErr, lockPath)
	}
	if err := os.RemoveAll(lockPath); err != nil {
		return false, fmt.Errorf("recover wedged ownership lock %s: %w", lockPath, err)
	}
	if err := syncOwnershipDirectory(filepath.Dir(lockPath)); err != nil {
		return false, err
	}
	return true, nil
}

func ownershipRecordReadFailureEligibleForRecovery(readErr error) bool {
	if os.IsNotExist(readErr) {
		return true
	}
	var pathErr *os.PathError
	if errors.As(readErr, &pathErr) {
		return false
	}
	return true
}

func socketAlreadyLiveAtImpl(socketPath string) bool {
	st, _ := config.ProbeDialClassWith(daemonDialFn, socketPath, socketProbeTimeout)
	return st != config.SocketDead
}

var socketAlreadyLiveAtFn = socketAlreadyLiveAtImpl

func liveWorkspaceDaemonPresentImpl() bool {
	res := daemonScanFn(procsweep.ReapDaemonOptions{
		WorkspaceNS:  config.WorkspaceHash(),
		WorkspaceCwd: config.ProjectRoot(),
		DataHome:     config.Dir(),
	})
	return len(res.Killed) > 0
}

var daemonScanFn = procsweep.ReapStaleSiblingDaemons

var liveWorkspaceDaemonPresentFn = liveWorkspaceDaemonPresentImpl

const staleOwnershipCaptureOrphanAge = 5 * time.Minute

func sweepOrphanedStaleOwnershipCaptures(lockPath string) {
	matches, err := filepath.Glob(lockPath + ".stale.*")
	if err != nil {
		return
	}
	now := time.Now()
	for _, m := range matches {
		info, statErr := os.Stat(m)
		if statErr != nil {
			continue
		}
		if now.Sub(info.ModTime()) < staleOwnershipCaptureOrphanAge {
			continue
		}
		_ = os.RemoveAll(m)
	}
}

func (lease *daemonOwnershipLease) verify() bool {
	if lease == nil {
		return false
	}
	current, err := readOwnershipRecord(lease.path)
	return err == nil && ownershipRecordsEqual(current, lease.record)
}

func (lease *daemonOwnershipLease) release() error {
	if !lease.verify() {
		return errors.New("ownership lease no longer matches")
	}
	captured := lease.path + ".release." + lease.record.Nonce
	if err := os.Rename(lease.path, captured); err != nil {
		return err
	}
	if err := syncOwnershipDirectory(filepath.Dir(lease.path)); err != nil {
		return err
	}
	record, err := readOwnershipRecord(captured)
	if err != nil || !ownershipRecordsEqual(record, lease.record) {
		_ = os.Rename(captured, lease.path)
		return errors.New("captured release ownership does not match")
	}
	if err := os.RemoveAll(captured); err != nil {
		return err
	}
	return syncOwnershipDirectory(filepath.Dir(lease.path))
}

func (status daemonPIDStatus) String() string {
	switch status {
	case daemonPIDStale:
		return "stale"
	case daemonPIDLive:
		return "live"
	default:
		return "unknown"
	}
}
