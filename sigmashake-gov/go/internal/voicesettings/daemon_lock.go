package voicesettings

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

var (
	daemonLockWait  = 5 * time.Second
	daemonLockPoll  = 25 * time.Millisecond
	staleBreakGrace = 150 * time.Millisecond
)

type lockHolder struct {
	PID        int    `json:"pid"`
	BirthToken string `json:"birthToken"`
}

func currentLockHolder() lockHolder {
	pid := os.Getpid()
	token, _ := processBirthToken(pid)
	return lockHolder{PID: pid, BirthToken: token}
}

func writeLockHolderIdentity(path string, holder lockHolder) error {
	data, err := json.Marshal(holder)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteAt(data, 1); err != nil {
		return err
	}
	return f.Truncate(int64(len(data) + 1))
}

func readLockHolderIdentity(path string) (lockHolder, bool) {
	f, err := os.Open(path)
	if err != nil {
		return lockHolder{}, false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || info.Size() <= 1 {
		return lockHolder{}, false
	}
	buf := make([]byte, info.Size()-1)
	if _, err := f.ReadAt(buf, 1); err != nil {
		return lockHolder{}, false
	}
	var holder lockHolder
	if json.Unmarshal(buf, &holder) != nil || holder.PID <= 0 {
		return lockHolder{}, false
	}
	return holder, true
}

func isLockHolderAlive(holder lockHolder) bool {
	switch processStateOf(holder.PID) {
	case processStateDead:
		return false
	case processStateAlive:
		if holder.BirthToken == "" {
			return true
		}
		token, ok := processBirthToken(holder.PID)
		if !ok {
			return true
		}
		return token == holder.BirthToken
	default:
		return true
	}
}

func (s *Store) tryAcquireDaemonLockOnce() (release func(), acquired bool, err error) {
	release, acquired, err = tryLockExclusive(s.daemonLockPath)
	if err != nil || !acquired {
		return release, acquired, err
	}
	if werr := writeLockHolderIdentity(s.daemonLockPath, currentLockHolder()); werr != nil {
		log.Printf("voicesettings: write daemon lock identity at %s: %v", s.daemonLockPath, werr)
	}
	return release, true, nil
}

func (s *Store) breakStaleDaemonLock() bool {
	recorded, hadIdentity := readLockHolderIdentity(s.daemonLockPath)
	if hadIdentity && isLockHolderAlive(recorded) {
		return false
	}
	if err := os.Remove(s.daemonLockPath); err != nil {
		if !os.IsNotExist(err) {
			log.Printf("voicesettings: break stale daemon lock %s: %v", s.daemonLockPath, err)
		}
		return false
	}
	if hadIdentity {
		log.Printf("voicesettings: broke stale daemon lock %s — recorded holder pid=%d is not a live process",
			s.daemonLockPath, recorded.PID)
	} else {
		log.Printf("voicesettings: broke stale daemon lock %s — no holder identity recorded (pre-fix binary, or a corrupt/empty lock)",
			s.daemonLockPath)
	}
	return true
}

func (s *Store) DaemonLockPath() string { return s.daemonLockPath }

func (s *Store) TryDaemonLock() (release func(), acquired bool, err error) {
	if err := s.ensureLockDir(); err != nil {
		return nil, false, err
	}
	release, acquired, err = s.tryAcquireDaemonLockOnce()
	if err != nil || acquired {
		return release, acquired, err
	}
	if s.breakStaleDaemonLock() {
		return s.tryAcquireDaemonLockOnce()
	}
	return nil, false, nil
}

func (s *Store) HoldDaemonLock() (release func(), err error) {
	if err := s.ensureLockDir(); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(daemonLockWait)
	staleCheckAt := time.Now().Add(staleBreakGrace)
	staleChecked := false
	for {
		release, acquired, lockErr := s.tryAcquireDaemonLockOnce()
		if lockErr != nil {
			return nil, lockErr
		}
		if acquired {
			return release, nil
		}
		if !staleChecked && time.Now().After(staleCheckAt) {
			staleChecked = true
			if s.breakStaleDaemonLock() {
				continue
			}
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf(
				"voicesettings: %s held by another process for >%s; refusing to start unlocked",
				s.daemonLockPath, daemonLockWait)
		}
		time.Sleep(daemonLockPoll)
	}
}

func (s *Store) ensureLockDir() error {
	if err := os.MkdirAll(filepath.Dir(s.daemonLockPath), 0o755); err != nil {
		return fmt.Errorf("voicesettings: mkdir state dir: %w", err)
	}
	return nil
}
