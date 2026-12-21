package crashlog

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
)

const (
	FileName = "desktop-crash.log"
	KeptName = "desktop-crash.1.log"
	MaxBytes = 256 << 10
)

type Report struct {
	Path     string
	Bytes    int64
	Cut      bool
	Headline string
}

var (
	setCrashOutput = func(f *os.File) error { return debug.SetCrashOutput(f, debug.CrashOptions{}) }

	installMu sync.Mutex
	installed *os.File
)

func Install(dir string) error {
	installMu.Lock()
	defer installMu.Unlock()
	if installed != nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, FileName), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if err := setCrashOutput(f); err != nil {
		_ = f.Close()
		return err
	}
	installed = f
	return nil
}

func Sweep(dir string, redact func(string) string) (*Report, error) {
	if redact == nil {
		return nil, errors.New("crashlog: a sweep needs a redact function")
	}
	live := filepath.Join(dir, FileName)
	raw, err := readTail(live)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if raw.size == 0 {
		return nil, nil
	}
	lines := strings.Split(string(raw.tail), "\n")
	if raw.cut && len(lines) > 1 {
		lines = lines[1:]
	}
	for i, l := range lines {
		lines[i] = redact(l)
	}
	kept := filepath.Join(dir, KeptName)
	if err := os.WriteFile(kept, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		return nil, err
	}
	if err := os.Remove(live); err != nil {
		return nil, err
	}
	return &Report{Path: kept, Bytes: raw.size, Cut: raw.cut, Headline: headline(lines)}, nil
}

func (r *Report) SweepMessage() string {
	cut := ""
	if r.Cut {
		cut = ", cut to the last " + fmt.Sprint(MaxBytes) + " bytes"
	}
	return fmt.Sprintf("the previous run ended with a crash (%d bytes%s). Record: %s. First line: %s", r.Bytes, cut, r.Path, r.Headline)
}

type tail struct {
	tail []byte
	size int64
	cut  bool
}

func readTail(path string) (tail, error) {
	f, err := os.Open(path)
	if err != nil {
		return tail{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return tail{}, err
	}
	t := tail{size: info.Size()}
	start := int64(0)
	if t.size > MaxBytes {
		start, t.cut = t.size-MaxBytes, true
	}
	t.tail = make([]byte, t.size-start)
	if _, err := f.ReadAt(t.tail, start); err != nil && t.size > 0 {
		return tail{}, err
	}
	return t, nil
}

func headline(lines []string) string {
	for _, l := range lines {
		if s := strings.TrimSpace(l); s != "" {
			if r := []rune(s); len(r) > 200 {
				s = string(r[:200])
			}
			return s
		}
	}
	return ""
}
