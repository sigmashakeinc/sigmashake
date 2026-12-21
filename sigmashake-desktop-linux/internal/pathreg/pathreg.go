package pathreg

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
)

const (
	linkName    = "ssg"
	consentName = "path-registration.json"
)

var (
	ErrUnsupported  = errors.New("pathreg: not supported here (not Linux, or inside a Flatpak sandbox)")
	ErrNoBundledSsg = errors.New("pathreg: no ssg binary in the bundle next to this app")
	ErrNotOurs      = errors.New("pathreg: the link path is used by another file")
)

var (
	goos        = runtime.GOOS
	userHomeDir = os.UserHomeDir
	executable  = os.Executable
	getenv      = os.Getenv
	consentDir  = daemon.SigmashakeHome
	inFlatpak   = func() bool { _, err := os.Stat("/.flatpak-info"); return err == nil }
)

type record struct {
	Link   string `json:"link"`
	Target string `json:"target"`
}

type State struct {
	Link    string
	Target  string
	Enabled bool
	Linked  bool
	OnPath  bool
}

func linkPath() (string, error) {
	home, err := userHomeDir()
	if err != nil || home == "" {
		return "", errors.New("pathreg: no home directory")
	}
	return filepath.Join(home, ".local", "bin", linkName), nil
}

func bundledSsg() (string, error) {
	exe, err := executable()
	if err != nil {
		return "", fmt.Errorf("pathreg: find executable: %w", err)
	}
	if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = resolved
	}
	p := filepath.Join(filepath.Dir(exe), "binaries", linkName)
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return "", ErrNoBundledSsg
	}
	return p, nil
}

func supported() error {
	if goos != "linux" || inFlatpak() {
		return ErrUnsupported
	}
	return nil
}

func consentPath() string { return filepath.Join(consentDir(), consentName) }

func readRecord() (record, bool) {
	raw, err := os.ReadFile(consentPath())
	if err != nil {
		return record{}, false
	}
	var r record
	if json.Unmarshal(raw, &r) != nil || r.Link == "" || r.Target == "" {
		return record{}, false
	}
	return r, true
}

func writeRecord(r record) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(consentDir(), 0o700); err != nil {
		return fmt.Errorf("pathreg: create %s: %w", consentDir(), err)
	}
	tmp, err := os.CreateTemp(consentDir(), "."+consentName+".*.tmp")
	if err != nil {
		return fmt.Errorf("pathreg: temp file: %w", err)
	}
	name := tmp.Name()
	_, werr := tmp.Write(raw)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(name, 0o600)
	}
	if werr == nil {
		werr = os.Rename(name, consentPath())
	}
	if werr != nil {
		_ = os.Remove(name)
		return fmt.Errorf("pathreg: write %s: %w", consentPath(), werr)
	}
	return nil
}

func place(link, target string, prev record, hadPrev bool) error {
	if done, err := clearLink(link, target, prev, hadPrev); done || err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return fmt.Errorf("pathreg: create %s: %w", filepath.Dir(link), err)
	}
	if err := os.Symlink(target, link); err != nil {
		return fmt.Errorf("pathreg: link %s: %w", link, err)
	}
	return nil
}

func clearLink(link, target string, prev record, hadPrev bool) (done bool, err error) {
	cur, rerr := os.Readlink(link)
	switch {
	case rerr == nil && cur == target:
		return true, nil
	case rerr == nil && hadPrev && prev.Link == link && cur == prev.Target:
		if rmErr := os.Remove(link); rmErr != nil {
			return false, fmt.Errorf("pathreg: replace %s: %w", link, rmErr)
		}
	case rerr == nil:
		return false, fmt.Errorf("%w: %s points at %s", ErrNotOurs, link, cur)
	default:
		if _, statErr := os.Lstat(link); statErr == nil {
			return false, fmt.Errorf("%w: %s is not a symlink", ErrNotOurs, link)
		}
	}
	return false, nil
}

func Enable() (State, error) {
	if err := supported(); err != nil {
		return State{}, err
	}
	link, err := linkPath()
	if err != nil {
		return State{}, err
	}
	target, err := bundledSsg()
	if err != nil {
		return State{Link: link}, err
	}
	prev, hadPrev := readRecord()
	if err := place(link, target, prev, hadPrev); err != nil {
		return State{Link: link, Target: target}, err
	}
	if err := writeRecord(record{Link: link, Target: target}); err != nil {
		return State{Link: link, Target: target}, err
	}
	return Status(), nil
}

func Disable() (removed bool, err error) {
	if err := supported(); err != nil {
		return false, err
	}
	r, ok := readRecord()
	if !ok {
		return false, nil
	}
	if cur, rerr := os.Readlink(r.Link); rerr == nil && cur == r.Target {
		if err := os.Remove(r.Link); err != nil {
			return false, fmt.Errorf("pathreg: remove %s: %w", r.Link, err)
		}
		removed = true
	}
	if err := os.Remove(consentPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return removed, fmt.Errorf("pathreg: remove consent record: %w", err)
	}
	return removed, nil
}

func Refresh() (changed bool, err error) {
	if err := supported(); err != nil {
		return false, nil
	}
	prev, ok := readRecord()
	if !ok {
		return false, nil
	}
	target, err := bundledSsg()
	if err != nil {
		return false, err
	}
	if prev.Target == target {
		if cur, rerr := os.Readlink(prev.Link); rerr == nil && cur == target {
			return false, nil
		}
	}
	if err := place(prev.Link, target, prev, true); err != nil {
		return false, err
	}
	if err := writeRecord(record{Link: prev.Link, Target: target}); err != nil {
		return true, err
	}
	return true, nil
}

func Status() State {
	var st State
	link, err := linkPath()
	if err != nil {
		return st
	}
	st.Link = link
	rec, ok := readRecord()
	st.Enabled = ok
	if ok {
		st.Link = rec.Link
	}
	if t, terr := bundledSsg(); terr == nil {
		st.Target = t
	}
	if cur, rerr := os.Readlink(st.Link); rerr == nil && st.Target != "" && cur == st.Target {
		st.Linked = true
	}
	dir := filepath.Dir(st.Link)
	for _, p := range strings.Split(getenv("PATH"), string(os.PathListSeparator)) {
		if p != "" && filepath.Clean(p) == dir {
			st.OnPath = true
		}
	}
	return st
}
