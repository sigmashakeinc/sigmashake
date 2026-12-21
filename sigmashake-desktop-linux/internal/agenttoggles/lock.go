package agenttoggles

import (
	"fmt"
	"os"
	"time"
)

const (
	lockRetryInterval = 50 * time.Millisecond
	lockAcquireBudget = 2 * time.Second
	lockStaleAfter    = 10 * time.Second
)

func WithLock(path string, fn func() error) error {
	lockPath := path + ".lock"
	release, err := acquireLock(lockPath)
	if err != nil {
		return err
	}
	defer release()
	return fn()
}

func acquireLock(lockPath string) (release func(), err error) {
	deadline := time.Now().Add(lockAcquireBudget)
	for {
		f, openErr := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if openErr == nil {
			fmt.Fprintf(f, "pid:%d at:%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339))
			f.Close()
			return func() { os.Remove(lockPath) }, nil
		}
		if !os.IsExist(openErr) {
			return nil, fmt.Errorf("could not create lock file %s: %w", lockPath, openErr)
		}

		if info, statErr := os.Stat(lockPath); statErr == nil {
			if time.Since(info.ModTime()) > lockStaleAfter {
				os.Remove(lockPath)
				continue
			}
		}

		if time.Now().After(deadline) {
			return nil, fmt.Errorf(
				"could not acquire lock %s within %s — another process (the wizard or ssg) is writing agent-toggles.json",
				lockPath, lockAcquireBudget)
		}
		time.Sleep(lockRetryInterval)
	}
}
