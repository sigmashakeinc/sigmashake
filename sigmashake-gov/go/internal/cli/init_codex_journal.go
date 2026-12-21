package cli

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
	"strconv"
	"time"
)

const codexJournalVersion = 1

type codexJournalIdentity struct {
	Dev      string `json:"dev"`
	Ino      string `json:"ino"`
	Nlink    uint64 `json:"nlink"`
	FileMode uint32 `json:"fileMode"`
}

//goperf:ignore GP001 persisted json key order
type codexJournalSnapshot struct {
	Exists   bool                  `json:"exists"`
	Data     []byte                `json:"data"`
	Mode     uint32                `json:"mode"`
	Identity *codexJournalIdentity `json:"identity"`
}

type codexJournalFingerprint struct {
	Dev   string `json:"dev"`
	Ino   string `json:"ino"`
	Mode  uint32 `json:"mode"`
	Nlink uint64 `json:"nlink"`
	Size  int64  `json:"size"`
}

type codexJournalPrepared struct {
	Fingerprint *codexJournalFingerprint `json:"fingerprint"`
	TempPath    string                   `json:"tempPath"`
	BackupPath  *string                  `json:"backupPath"`
}

type codexJournalEntry struct {
	Path         string                `json:"path"`
	Before       codexJournalSnapshot  `json:"before"`
	After        codexJournalSnapshot  `json:"after"`
	Stage        string                `json:"stage"`
	Prepared     *codexJournalPrepared `json:"prepared"`
	RecoveryPath *string               `json:"recoveryPath"`
}

type codexTransactionJournal struct {
	Version int                 `json:"version"`
	Phase   string              `json:"phase"`
	Entries []codexJournalEntry `json:"entries"`
}

type codexJournalController struct {
	journal *codexTransactionJournal
}

type codexTransactionLock struct {
	file  *os.File
	nonce string
}

var codexActiveJournal *codexJournalController

func codexTransactionJournalPath() string {
	return filepath.Join(codexHomeDir(), ".ssg-native-transaction.json")
}

func codexTransactionLockPath() string {
	return filepath.Join(codexHomeDir(), ".ssg-native-transaction.lock")
}

func codexJournalSnapshotFromState(state codexFileState) codexJournalSnapshot {
	var identity *codexJournalIdentity
	if state.Exists && state.IdentityDev != "" && state.IdentityIno != "" {
		identity = &codexJournalIdentity{
			Dev:      state.IdentityDev,
			Ino:      state.IdentityIno,
			Nlink:    state.Links,
			FileMode: uint32(state.FileMode),
		}
	}
	return codexJournalSnapshot{
		Exists:   state.Exists,
		Data:     append([]byte{}, state.Data...),
		Mode:     uint32(state.Mode),
		Identity: identity,
	}
}

func codexJournalState(snapshot codexJournalSnapshot) codexFileState {
	state := codexFileState{
		Exists: snapshot.Exists,
		Data:   append([]byte(nil), snapshot.Data...),
		Mode:   os.FileMode(snapshot.Mode),
	}
	if snapshot.Identity != nil {
		state.FileMode = os.FileMode(snapshot.Identity.FileMode)
		state.Links = snapshot.Identity.Nlink
		state.IdentityDev = snapshot.Identity.Dev
		state.IdentityIno = snapshot.Identity.Ino
	}
	return state
}

func codexJournalPreparedFromReceipt(receipt codexWriteReceipt, tempPath string) *codexJournalPrepared {
	var fingerprint *codexJournalFingerprint
	if receipt.Exists {
		fingerprint = &codexJournalFingerprint{
			Dev:   receipt.IdentityDev,
			Ino:   receipt.IdentityIno,
			Mode:  uint32(receipt.Mode),
			Nlink: receipt.Links,
			Size:  receipt.Size,
		}
	}
	var backupPath *string
	if receipt.BackupPath != "" {
		copyPath := receipt.BackupPath
		backupPath = &copyPath
	}
	return &codexJournalPrepared{Fingerprint: fingerprint, TempPath: tempPath, BackupPath: backupPath}
}

func codexJournalReceipt(prepared *codexJournalPrepared) codexWriteReceipt {
	receipt := codexWriteReceipt{}
	if prepared == nil {
		return receipt
	}
	if prepared.BackupPath != nil {
		receipt.BackupPath = *prepared.BackupPath
	}
	if prepared.Fingerprint != nil {
		receipt.Exists = true
		receipt.IdentityDev = prepared.Fingerprint.Dev
		receipt.IdentityIno = prepared.Fingerprint.Ino
		receipt.Mode = os.FileMode(prepared.Fingerprint.Mode)
		receipt.Links = prepared.Fingerprint.Nlink
		receipt.Size = prepared.Fingerprint.Size
	}
	return receipt
}

func (controller *codexJournalController) entry(path string) (*codexJournalEntry, error) {
	for i := range controller.journal.Entries {
		if controller.journal.Entries[i].Path == path {
			return &controller.journal.Entries[i], nil
		}
	}
	return nil, fmt.Errorf("Codex transaction journal has no entry for %s", path)
}

func (controller *codexJournalController) persist() error {
	data, err := json.Marshal(controller.journal)
	if err != nil {
		return err
	}
	return codexPersistJournalBytes(append(data, '\n'))
}

func codexPersistJournalBytes(data []byte) error {
	path := codexTransactionJournalPath()
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".ssg-codex-journal-*.tmp")
	if err != nil {
		return err
	}
	tempPath := f.Name()
	published := false
	defer func() {
		if !published {
			_ = os.Remove(tempPath)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := codexJournalPublish(tempPath, path); err != nil {
		return err
	}
	published = true
	if err := codexJournalSyncDirectory(dir); err != nil {
		return fmt.Errorf("persist Codex transaction journal namespace: %w", err)
	}
	return nil
}

func (controller *codexJournalController) recordPrepared(path string, receipt codexWriteReceipt, tempPath string) error {
	entry, err := controller.entry(path)
	if err != nil {
		return err
	}
	entry.Prepared = codexJournalPreparedFromReceipt(receipt, tempPath)
	entry.Stage = "prepared"
	return controller.persist()
}

func (controller *codexJournalController) recordApplied(path string) error {
	entry, err := controller.entry(path)
	if err != nil {
		return err
	}
	if entry.Prepared == nil {
		return errors.New("cannot apply a Codex journal entry without a prepared receipt")
	}
	entry.Stage = "applied"
	return controller.persist()
}

func (controller *codexJournalController) recordRollbackPrepared(path, recoveryPath string) error {
	entry, err := controller.entry(path)
	if err != nil {
		return err
	}
	entry.Stage = "rolling-back"
	if recoveryPath == "" {
		entry.RecoveryPath = nil
	} else {
		copyPath := recoveryPath
		entry.RecoveryPath = &copyPath
	}
	return controller.persist()
}

func (controller *codexJournalController) recordRolledBack(path string) error {
	entry, err := controller.entry(path)
	if err != nil {
		return err
	}
	entry.Stage = "rolled-back"
	return controller.persist()
}

func codexValidateJournalSnapshot(snapshot codexJournalSnapshot, requireIdentity bool) error {
	if !snapshot.Exists && snapshot.Identity != nil {
		return errors.New("transaction snapshot identity/existence mismatch")
	}
	if !snapshot.Exists {
		if len(snapshot.Data) != 0 {
			return errors.New("absent transaction snapshot contains bytes")
		}
		return nil
	}
	if snapshot.Identity == nil {
		if requireIdentity {
			return errors.New("existing transaction snapshot has no identity")
		}
		return nil
	}
	return codexValidateJournalIdentity(snapshot.Identity)
}

func codexValidateJournalIdentity(identity *codexJournalIdentity) error {
	if identity.Dev == "" || identity.Ino == "" {
		return errors.New("transaction snapshot identity is empty")
	}
	if _, err := strconv.ParseUint(identity.Dev, 10, 64); err != nil {
		return errors.New("transaction snapshot device is invalid")
	}
	if _, err := strconv.ParseUint(identity.Ino, 10, 64); err != nil {
		return errors.New("transaction snapshot inode is invalid")
	}
	if identity.Nlink != 1 {
		return errors.New("transaction snapshot link count is not one")
	}
	return nil
}

func codexValidateTransactionJournal(journal *codexTransactionJournal) error {
	if journal.Version != codexJournalVersion || (journal.Phase != "applying" && journal.Phase != "committed") {
		return errors.New("invalid Codex transaction journal header")
	}
	seen := map[string]struct{}{}
	for i := range journal.Entries {
		if err := codexValidateJournalEntry(i, &journal.Entries[i], seen); err != nil {
			return err
		}
	}
	return nil
}

func codexJournalStageValid(stage string) bool {
	switch stage {
	case "pending", "prepared", "applied", "rolling-back", "rolled-back":
		return true
	}
	return false
}

func codexJournalSiblingPath(p, entryPath string) bool {
	return filepath.IsAbs(p) && filepath.Dir(p) == filepath.Dir(entryPath)
}

func codexValidateJournalEntry(i int, entry *codexJournalEntry, seen map[string]struct{}) error {
	if !filepath.IsAbs(entry.Path) || !codexJournalStageValid(entry.Stage) {
		return fmt.Errorf("invalid Codex transaction journal entry %d", i)
	}
	if _, duplicate := seen[entry.Path]; duplicate {
		return fmt.Errorf("duplicate Codex transaction path %s", entry.Path)
	}
	seen[entry.Path] = struct{}{}
	if err := codexValidateJournalEntrySnapshots(entry); err != nil {
		return err
	}
	return codexValidateJournalEntryReceipts(entry)
}

func codexValidateJournalEntrySnapshots(entry *codexJournalEntry) error {
	if err := codexValidateJournalSnapshot(entry.Before, true); err != nil {
		return fmt.Errorf("entry %s before snapshot: %w", entry.Path, err)
	}
	if err := codexValidateJournalSnapshot(entry.After, false); err != nil {
		return fmt.Errorf("entry %s after snapshot: %w", entry.Path, err)
	}
	return nil
}

func codexValidateJournalEntryReceipts(entry *codexJournalEntry) error {
	if entry.Stage != "pending" && entry.Prepared == nil {
		return fmt.Errorf("entry %s is missing its prepared receipt", entry.Path)
	}
	if entry.Prepared != nil {
		if err := codexValidateJournalPrepared(entry); err != nil {
			return err
		}
	}
	if entry.RecoveryPath != nil && !codexJournalSiblingPath(*entry.RecoveryPath, entry.Path) {
		return fmt.Errorf("entry %s has an invalid recovery path", entry.Path)
	}
	return nil
}

func codexValidateJournalPrepared(entry *codexJournalEntry) error {
	if entry.Prepared.TempPath != "" && !codexJournalSiblingPath(entry.Prepared.TempPath, entry.Path) {
		return fmt.Errorf("entry %s has an invalid temporary path", entry.Path)
	}
	if entry.Prepared.BackupPath != nil && !codexJournalSiblingPath(*entry.Prepared.BackupPath, entry.Path) {
		return fmt.Errorf("entry %s has an invalid backup path", entry.Path)
	}
	if fp := entry.Prepared.Fingerprint; fp != nil && !codexJournalFingerprintValid(fp) {
		return fmt.Errorf("entry %s has an invalid prepared fingerprint", entry.Path)
	}
	return nil
}

func codexJournalFingerprintValid(fp *codexJournalFingerprint) bool {
	return fp.Dev != "" && fp.Ino != "" && fp.Nlink == 1 && fp.Size >= 0
}

func codexReadTransactionJournal() (*codexTransactionJournal, error) {
	state, err := codexReadStrictState(codexTransactionJournalPath(), "Codex transaction journal")
	if err != nil {
		return nil, err
	}
	if !state.Exists {
		return nil, nil
	}
	if runtime.GOOS != "windows" && state.Mode.Perm()&0o077 != 0 {
		return nil, errors.New("Codex transaction journal is not private")
	}
	if err := codexRejectDuplicateJSONKeys(state.Data); err != nil {
		return nil, fmt.Errorf("parse Codex transaction journal: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(state.Data))
	decoder.DisallowUnknownFields()
	journal := &codexTransactionJournal{}
	if err := decoder.Decode(journal); err != nil {
		return nil, fmt.Errorf("parse Codex transaction journal: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("Codex transaction journal has trailing JSON")
	}
	if err := codexValidateTransactionJournal(journal); err != nil {
		return nil, err
	}
	return journal, nil
}

func codexJournalSnapshotMatches(state codexFileState, snapshot codexJournalSnapshot) bool {
	expected := codexJournalState(snapshot)
	if state.Exists != expected.Exists {
		return false
	}
	if !state.Exists {
		return true
	}
	if expected.IdentityDev != "" && (state.IdentityDev != expected.IdentityDev || state.IdentityIno != expected.IdentityIno) {
		return false
	}
	return state.FileMode == expected.FileMode && state.Mode == expected.Mode && state.Links == expected.Links && bytes.Equal(state.Data, expected.Data)
}

func codexJournalPreparedMatches(state codexFileState, entry *codexJournalEntry) bool {
	if entry.Prepared == nil {
		return false
	}
	if err := codexStateMatchesDesired(state, codexJournalState(entry.After)); err != nil {
		return false
	}
	return codexReceiptMatchesCommitted(codexJournalReceipt(entry.Prepared), state) == nil
}

func codexFinishTransactionJournal() error {
	if err := os.Remove(codexTransactionJournalPath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	if dir, err := os.Open(filepath.Dir(codexTransactionJournalPath())); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

func codexRecoverTransactionJournal() error {
	journal, err := codexReadTransactionJournal()
	if err != nil || journal == nil {
		return err
	}
	controller := &codexJournalController{journal: journal}
	previous := codexActiveJournal
	codexActiveJournal = controller
	defer func() { codexActiveJournal = previous }()
	if journal.Phase == "committed" {
		if err := codexRecoverCommittedEntries(journal); err != nil {
			return err
		}
		return codexFinishTransactionJournal()
	}

	for i := len(journal.Entries) - 1; i >= 0; i-- {
		if err := codexRecoverEntry(controller, &journal.Entries[i]); err != nil {
			return err
		}
	}
	return codexFinishTransactionJournal()
}

func codexRecoverCommittedEntries(journal *codexTransactionJournal) error {
	for i := range journal.Entries {
		entry := &journal.Entries[i]
		if entry.Prepared == nil || entry.Prepared.BackupPath == nil {
			continue
		}
		backup, readErr := codexReadFileState(*entry.Prepared.BackupPath)
		if readErr != nil {
			return readErr
		}
		if !backup.Exists {
			continue
		}
		if !codexJournalSnapshotMatches(backup, entry.Before) {
			return fmt.Errorf("committed Codex recovery artifact %s is not owned", *entry.Prepared.BackupPath)
		}
	}
	return nil
}

func codexRecoverEntry(controller *codexJournalController, entry *codexJournalEntry) error {
	current, readErr := codexReadFileState(entry.Path)
	if readErr != nil {
		return readErr
	}
	if entry.Stage == "pending" {
		return codexRecoverPendingEntry(entry, current)
	}
	if codexJournalSnapshotMatches(current, entry.Before) {
		return codexRecoverUnappliedEntry(controller, entry)
	}
	if entry.Stage == "prepared" {
		rolledBack, err := codexRecoverPreparedEntry(controller, entry, current)
		if err != nil || rolledBack {
			return err
		}
		current, readErr = codexReadFileState(entry.Path)
		if readErr != nil {
			return readErr
		}
	}
	return codexRecoverAppliedEntry(controller, entry, current)
}

func codexRecoverPendingEntry(entry *codexJournalEntry, current codexFileState) error {
	if !codexJournalSnapshotMatches(current, entry.Before) {
		return fmt.Errorf("pending Codex transaction target %s diverged", entry.Path)
	}
	return nil
}

func codexRecoverUnappliedEntry(controller *codexJournalController, entry *codexJournalEntry) error {
	if err := codexRecoverCheckTemp(entry); err != nil {
		return err
	}
	if err := codexRecoverCheckRecovery(entry); err != nil {
		return err
	}
	entry.Stage = "rolled-back"
	return controller.persist()
}

func codexRecoverCheckTemp(entry *codexJournalEntry) error {
	if entry.Prepared == nil || entry.Prepared.TempPath == "" {
		return nil
	}
	temp, tempErr := codexReadFileState(entry.Prepared.TempPath)
	if tempErr != nil {
		return tempErr
	}
	if temp.Exists && !codexJournalPreparedMatches(temp, entry) {
		return fmt.Errorf("Codex prepared temporary %s is not owned", entry.Prepared.TempPath)
	}
	return nil
}

func codexRecoverCheckRecovery(entry *codexJournalEntry) error {
	if entry.RecoveryPath == nil {
		return nil
	}
	recovery, recoveryErr := codexReadFileState(*entry.RecoveryPath)
	if recoveryErr != nil {
		return recoveryErr
	}
	if recovery.Exists && !codexJournalPreparedMatches(recovery, entry) {
		return fmt.Errorf("Codex rollback recovery %s is not owned", *entry.RecoveryPath)
	}
	return nil
}

func codexRecoverPreparedEntry(controller *codexJournalController, entry *codexJournalEntry, current codexFileState) (rolledBack bool, err error) {
	switch {
	case codexJournalPreparedMatches(current, entry):
		entry.Stage = "applied"
		return false, controller.persist()
	case codexDeletionBackupPending(entry, current):
		backup, backupErr := codexReadFileState(*entry.Prepared.BackupPath)
		if backupErr != nil || !codexJournalSnapshotMatches(backup, entry.Before) {
			return false, fmt.Errorf("prepared Codex deletion backup is not owned: %v", backupErr)
		}
		entry.Stage = "applied"
		return false, controller.persist()
	case codexWindowsPartialPending(entry, current):
		if err := codexRecoverWindowsPartial(controller, entry, current); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, fmt.Errorf("prepared Codex transaction target %s diverged", entry.Path)
}

func codexDeletionBackupPending(entry *codexJournalEntry, current codexFileState) bool {
	return !entry.After.Exists && !current.Exists && entry.Prepared != nil && entry.Prepared.BackupPath != nil
}

func codexWindowsPartialPending(entry *codexJournalEntry, current codexFileState) bool {
	return runtime.GOOS == "windows" && entry.Before.Exists && entry.After.Exists && !current.Exists &&
		entry.Prepared != nil && entry.Prepared.BackupPath != nil && entry.Prepared.TempPath != ""
}

func codexRecoverWindowsPartial(controller *codexJournalController, entry *codexJournalEntry, current codexFileState) error {
	temp, tempErr := codexReadFileState(entry.Prepared.TempPath)
	backup, backupErr := codexReadFileState(*entry.Prepared.BackupPath)
	if tempErr != nil || backupErr != nil || !codexJournalPreparedMatches(temp, entry) || !codexJournalSnapshotMatches(backup, entry.Before) {
		return fmt.Errorf("partial Windows replacement artifacts diverged: temp=%v backup=%v", tempErr, backupErr)
	}
	if err := codexRecoverRestoreExact(entry, current, "partial Windows replacement"); err != nil {
		return err
	}
	entry.Stage = "rolled-back"
	return controller.persist()
}

func codexRecoverRestoreExact(entry *codexJournalEntry, current codexFileState, what string) error {
	parent, bindErr := codexBindParent(entry.Path)
	if bindErr != nil {
		return bindErr
	}
	if bindErr = codexAssertBoundParentExpected(parent, entry.Path, current); bindErr != nil {
		_ = parent.Close()
		return bindErr
	}
	_, restoreErr := codexAtomicRestoreBackupIn(parent, entry.Path, *entry.Prepared.BackupPath, "", false)
	_ = parent.Close()
	if restoreErr != nil {
		return restoreErr
	}
	restored, readErr := codexReadFileState(entry.Path)
	if readErr != nil || !codexJournalSnapshotMatches(restored, entry.Before) {
		return fmt.Errorf("%s restore was not exact: %v", what, readErr)
	}
	return nil
}

func codexRecoverAppliedEntry(controller *codexJournalController, entry *codexJournalEntry, current codexFileState) error {
	if entry.Stage == "rolled-back" {
		return nil
	}
	if codexInterruptedRollbackPending(entry, current) {
		return codexRecoverInterruptedRollback(controller, entry, current)
	}
	if !codexJournalPreparedMatches(current, entry) {
		return fmt.Errorf("applied Codex transaction target %s diverged", entry.Path)
	}
	applied := codexAppliedMutationState{
		Mutation:  codexFileMutation{Path: entry.Path, Before: codexJournalState(entry.Before), After: codexJournalState(entry.After)},
		Committed: current,
		Receipt:   codexJournalReceipt(entry.Prepared),
	}
	return codexRollbackAppliedMutation(applied)
}

func codexInterruptedRollbackPending(entry *codexJournalEntry, current codexFileState) bool {
	return entry.Stage == "rolling-back" && !current.Exists && entry.Before.Exists &&
		entry.RecoveryPath != nil && entry.Prepared != nil && entry.Prepared.BackupPath != nil
}

func codexRecoverInterruptedRollback(controller *codexJournalController, entry *codexJournalEntry, current codexFileState) error {
	quarantine, quarantineErr := codexReadFileState(*entry.RecoveryPath)
	backup, backupErr := codexReadFileState(*entry.Prepared.BackupPath)
	if quarantineErr != nil || backupErr != nil || !codexJournalPreparedMatches(quarantine, entry) || !codexJournalSnapshotMatches(backup, entry.Before) {
		return fmt.Errorf("interrupted rollback artifacts diverged: quarantine=%v backup=%v", quarantineErr, backupErr)
	}
	if err := codexRecoverRestoreExact(entry, current, "interrupted rollback"); err != nil {
		return err
	}
	entry.Stage = "rolled-back"
	return controller.persist()
}

func codexCreateTransactionJournal(mutations []codexFileMutation) (*codexJournalController, error) {
	journal := &codexTransactionJournal{Version: codexJournalVersion, Phase: "applying"}
	seen := map[string]struct{}{}
	for _, mutation := range mutations {
		if !filepath.IsAbs(mutation.Path) {
			return nil, fmt.Errorf("Codex transaction path is not absolute: %s", mutation.Path)
		}
		if _, duplicate := seen[mutation.Path]; duplicate {
			return nil, fmt.Errorf("duplicate Codex transaction path: %s", mutation.Path)
		}
		seen[mutation.Path] = struct{}{}
		journal.Entries = append(journal.Entries, codexJournalEntry{
			Path:   mutation.Path,
			Before: codexJournalSnapshotFromState(mutation.Before),
			After:  codexJournalSnapshotFromState(mutation.After),
			Stage:  "pending",
		})
	}
	controller := &codexJournalController{journal: journal}
	if err := controller.persist(); err != nil {
		return nil, err
	}
	return controller, nil
}

func codexAcquireTransactionLock() (*codexTransactionLock, error) {
	if err := os.MkdirAll(codexHomeDir(), 0o700); err != nil {
		return nil, err
	}
	lockPath := codexTransactionLockPath()
	f, err := codexOpenTransactionLock(lockPath)
	if err != nil {
		return nil, err
	}
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		_ = codexUnlockTransactionLock(f)
		return nil, err
	}
	nonce := hex.EncodeToString(nonceBytes)
	executable, _ := os.Executable()
	workspace, _ := os.Getwd()
	ownerData, err := json.Marshal(map[string]any{
		"version":    1,
		"nonce":      nonce,
		"pid":        os.Getpid(),
		"executable": executable,
		"workspace":  workspace,
		"started":    strconv.FormatInt(time.Now().UnixMilli(), 10),
	})
	if err != nil {
		_ = codexUnlockTransactionLock(f)
		return nil, err
	}
	if err := f.Truncate(0); err != nil {
		_ = codexUnlockTransactionLock(f)
		return nil, err
	}
	if _, err := f.Seek(0, 0); err != nil {
		_ = codexUnlockTransactionLock(f)
		return nil, err
	}
	if _, err := f.Write(append(ownerData, '\n')); err != nil {
		_ = codexUnlockTransactionLock(f)
		return nil, err
	}
	if err := f.Sync(); err != nil {
		_ = codexUnlockTransactionLock(f)
		return nil, err
	}
	return &codexTransactionLock{file: f, nonce: nonce}, nil
}

func codexReleaseTransactionLock(lock *codexTransactionLock) error {
	if lock == nil {
		return nil
	}
	return codexUnlockTransactionLock(lock.file)
}

func codexRecoverInterruptedTransaction() (resultErr error) {
	lock, err := codexAcquireTransactionLock()
	if err != nil {
		return err
	}
	defer func() {
		if releaseErr := codexReleaseTransactionLock(lock); releaseErr != nil && resultErr == nil {
			resultErr = releaseErr
		}
	}()
	return codexRecoverTransactionJournal()
}
