package allowrule

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/safefs"
)

var fileMu sync.Mutex

var ErrLockTimeout = errors.New("allowlist lock: timed out waiting for another process")

var LockWait = 30 * time.Second

const lockPollInterval = 20 * time.Millisecond

var lockFallbackOnce = new(sync.Once)

var lockLogOut io.Writer = os.Stderr

func logLock(format string, args ...any) {
	fmt.Fprintf(lockLogOut, format+"\n", args...)
}

func lockFilePath() string { return config.Path("locks", "allowlist.lock") }

func LockFiles() (func(), error) {
	fileMu.Lock()
	release, err := lockExclusivePath(lockFilePath(), LockWait)
	return finishLock(release, err, LockWait)
}

func LockFilesTimeout(wait time.Duration) (func(), error) {
	deadline := time.Now().Add(wait)
	for !fileMu.TryLock() {
		if !time.Now().Before(deadline) {
			logLock("allowlist: the in-process lock was not free after %s", wait)
			return nil, ErrLockTimeout
		}
		time.Sleep(lockPollInterval)
	}
	release, err := lockExclusivePath(lockFilePath(), time.Until(deadline))
	return finishLock(release, err, wait)
}

func finishLock(release func(), err error, wait time.Duration) (func(), error) {
	if errors.Is(err, ErrLockTimeout) {
		fileMu.Unlock()
		logLock("allowlist: the cross-process lock %s was not free after %s: %v", lockFilePath(), wait, err)
		return nil, err
	}
	if err != nil {
		lockFallbackOnce.Do(func() {
			logLock("allowlist: cannot create the cross-process lock %s, using the in-process lock only: %v", lockFilePath(), err)
		})
		return fileMu.Unlock, nil
	}
	return func() {
		release()
		fileMu.Unlock()
	}, nil
}

func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	if fi, err := os.Stat(path); err == nil {
		if fi.Mode().Perm()&0o200 == 0 {
			return &fs.PathError{Op: "open", Path: path, Err: fs.ErrPermission}
		}
		perm = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Chmod(perm); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	syncParentDir(filepath.Dir(path))
	return nil
}

var syncDirHook = syncDir

func syncParentDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	_ = syncDirHook(dir)
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	serr := d.Sync()
	if cerr := d.Close(); serr == nil {
		serr = cerr
	}
	return serr
}

func allowlistUpsertBlockImpl(filePath, ruleID, newBlock string) (string, error) {
	return upsertBlockChecked(filePath, ruleID, newBlock, upsertGuard{})
}

type upsertGuard struct {
	before   func() error
	existing func(existingBlock string) error
	final    func(old, updated string) error
}

func (g upsertGuard) runBefore() error {
	if g.before == nil {
		return nil
	}
	return g.before()
}

func (g upsertGuard) runFinal(name, ruleID, old, updated string) error {
	if g.final != nil {
		if err := g.final(old, updated); err != nil {
			return err
		}
	}
	replaced := len(upsertBlockRe(ruleID).FindAllStringIndex(old, -1))
	return checkUpsert(name, ruleID, replaced, old, updated)
}

func checkBlocks(blockRe *regexp.Regexp, content string, check func(existingBlock string) error) error {
	if check == nil {
		return nil
	}
	for _, old := range blockRe.FindAllString(content, -1) {
		if err := check(old); err != nil {
			return err
		}
	}
	return nil
}

func upsertBlockRe(ruleID string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^rule[ \t]+` + regexp.QuoteMeta(ruleID) + `[ \t]*\{[\s\S]*?\n\}[ \t]*(\r?\n)?`)
}

func UpsertedText(content, ruleID, newBlock string) (updated, status string) {
	blockRe := upsertBlockRe(ruleID)
	if blockRe.MatchString(content) {
		return blockRe.ReplaceAllLiteralString(content, newBlock), "updated"
	}
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return content + newBlock, "created"
}

func upsertBlockChecked(filePath, ruleID, newBlock string, guard upsertGuard) (string, error) {
	return upsertBlockVia(pathAccess(filePath), ruleID, newBlock, guard)
}

func upsertBlockVia(acc fileAccess, ruleID, newBlock string, guard upsertGuard) (string, error) {
	unlock, err := LockFiles()
	if err != nil {
		return "", err
	}
	defer unlock()

	if err := guard.runBefore(); err != nil {
		return "", err
	}

	existing, err := acc.read()
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	content := string(existing)

	updated, status := UpsertedText(content, ruleID, newBlock)
	if status == "updated" {
		if err := checkBlocks(upsertBlockRe(ruleID), content, guard.existing); err != nil {
			return "", err
		}
	}
	if err := guard.runFinal(acc.name, ruleID, content, updated); err != nil {
		return "", err
	}
	if err := acc.write([]byte(updated)); err != nil {
		return "", err
	}
	return status, nil
}

type fileAccess struct {
	name  string
	read  func() ([]byte, error)
	write func(data []byte) error
}

func pathAccess(filePath string) fileAccess {
	return fileAccess{
		name:  filePath,
		read:  func() ([]byte, error) { return os.ReadFile(filePath) },
		write: func(data []byte) error { return WriteFileAtomic(filePath, data, 0o644) },
	}
}

func rootAccess(root, rel string) fileAccess {
	return fileAccess{
		name:  filepath.Join(root, rel),
		read:  func() ([]byte, error) { return safefs.ReadUnderRoot(root, rel, 0) },
		write: func(data []byte) error { return WriteFileAtomicUnder(root, rel, data, 0o644) },
	}
}

func WriteFileAtomicUnder(root, rel string, data []byte, perm os.FileMode) error {
	if fi, err := safefs.StatUnderRoot(root, rel); err == nil && fi.Mode().IsRegular() {
		if fi.Mode().Perm()&0o200 == 0 {
			return &fs.PathError{Op: "open", Path: rel, Err: fs.ErrPermission}
		}
	}
	return safefs.WriteUnderRoot(root, rel, data, perm)
}
