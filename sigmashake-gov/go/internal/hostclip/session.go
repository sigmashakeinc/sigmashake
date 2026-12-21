package hostclip

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var xSocketDir = "/tmp/.X11-unix"

type Session struct {
	RuntimeDir     string
	WaylandDisplay string
	Display        string
	Added          []string
}

func (s Session) Env() []string { return append([]string(nil), s.Added...) }

func (s Session) WaylandSocketPath() string {
	if s.WaylandDisplay == "" {
		return ""
	}
	if filepath.IsAbs(s.WaylandDisplay) {
		return s.WaylandDisplay
	}
	if s.RuntimeDir == "" {
		return ""
	}
	return filepath.Join(s.RuntimeDir, s.WaylandDisplay)
}

func Discover() Session {
	var s Session
	if goos == "darwin" || goos == "windows" {
		return s
	}
	s.RuntimeDir = getenv("XDG_RUNTIME_DIR")
	if s.RuntimeDir == "" {
		if dir := runtimeDirFor(getuid()); dir != "" {
			s.RuntimeDir = dir
			s.Added = append(s.Added, "XDG_RUNTIME_DIR="+dir)
		}
	}
	s.WaylandDisplay = getenv("WAYLAND_DISPLAY")
	if s.WaylandDisplay == "" {
		if name := waylandSocketIn(s.RuntimeDir); name != "" {
			s.WaylandDisplay = name
			s.Added = append(s.Added, "WAYLAND_DISPLAY="+name)
		}
	}
	s.Display = getenv("DISPLAY")
	if s.Display == "" {
		if d := xDisplay(); d != "" {
			s.Display = d
			s.Added = append(s.Added, "DISPLAY="+d)
		}
	}
	return s
}

func runtimeDirFor(uid int) string {
	if uid < 0 {
		return ""
	}
	dir := filepath.Join(runtimeRoot, strconv.Itoa(uid))
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
		return dir
	}
	return ""
}

var runtimeRoot = "/run/user"

func xDisplay() string {
	entries, err := os.ReadDir(xSocketDir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		digits, ok := strings.CutPrefix(e.Name(), "X")
		if !ok || digits == "" || !allDigits(digits) {
			continue
		}
		fi, err := os.Lstat(filepath.Join(xSocketDir, e.Name()))
		if err != nil {
			continue
		}
		if ownedSocket(fi, getuid()) {
			return ":" + digits
		}
	}
	return ""
}

func allDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func FromEnv() Session {
	return Session{
		RuntimeDir:     getenv("XDG_RUNTIME_DIR"),
		WaylandDisplay: getenv("WAYLAND_DISPLAY"),
		Display:        getenv("DISPLAY"),
	}
}
