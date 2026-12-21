package run

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"
)

const staleUnparsed = time.Hour

const lockMaxAge = 2 * time.Hour

func tryExclLock(path string, alive func(pid int) bool) (release func(), err error) {
	for attempt := 0; ; attempt++ {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			content := fmt.Appendf(nil, "%d %s\n", os.Getpid(), rand.Text())
			_, werr := f.Write(content)
			cerr := f.Close()
			if err := errors.Join(werr, cerr); err != nil {
				_ = os.Remove(path)
				return nil, err
			}
			return func() { releaseOwned(path, content) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		if attempt > 0 {
			return nil, ErrBusy
		}
		stale, serr := staleLock(path, alive)
		if serr != nil || !stale {
			return nil, ErrBusy
		}
	}
}

func releaseOwned(path string, content []byte) {
	if got, err := os.ReadFile(path); err == nil && bytes.Equal(got, content) {
		_ = os.Remove(path)
	}
}

func staleLock(path string, alive func(int) bool) (bool, error) {
	first, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if !lockIsStale(first, time.Since(fi.ModTime()), alive) {
		return false, nil
	}
	again, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(again, first) {
		return false, nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return true, nil
}

func lockIsStale(content []byte, age time.Duration, alive func(int) bool) bool {
	if age >= lockMaxAge {
		return true
	}
	word, _, _ := strings.Cut(strings.TrimSpace(string(content)), " ")
	pid, err := strconv.Atoi(word)
	if err != nil {
		return age >= staleUnparsed
	}
	return pid > 0 && !alive(pid)
}

func pidVerdict(err error, gone func(error) bool) bool {
	return err == nil || !gone(err)
}
