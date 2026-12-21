package server

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const terminalDirsMaxEntries = 500

var terminalDirRoots = func() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	return []string{home}
}

type terminalDirsResponse struct {
	Path      string   `json:"path"`
	Parent    *string  `json:"parent"`
	Dirs      []string `json:"dirs"`
	Truncated bool     `json:"truncated"`
}

func (r *Router) terminalDirsHandler() http.HandlerFunc {
	return r.handleTerminalDirs
}

func (r *Router) handleTerminalDirs(w http.ResponseWriter, req *http.Request) {
	raw := req.URL.Query().Get("path")
	if raw == "" {
		raw = "~"
	}
	if strings.IndexByte(raw, 0) >= 0 {
		writeTerminalError(w, http.StatusBadRequest, "bad_path", "invalid path")
		return
	}
	roots := terminalDirRoots()
	dirRaw, prefix := splitTerminalDirsPath(raw)
	if prefix == ".." {
		writeTerminalError(w, http.StatusBadRequest, "bad_path", "invalid path")
		return
	}
	resolved, err := terminal.ResolveUnderRoots(roots, dirRaw)
	if errors.Is(err, terminal.ErrOutsideRoot) && prefix != "" {
		if whole, werr := terminal.ResolveUnderRoots(roots, raw); werr == nil && terminal.IsRoot(roots, whole) {
			resolved, err, prefix = whole, nil, ""
		}
	}
	if err == nil && prefix != "" {
		if _, werr := terminal.ResolveUnderRoots(roots, raw); errors.Is(werr, terminal.ErrOutsideRoot) {
			err = werr
		}
	}
	if err != nil {
		writeTerminalDirsError(w, err)
		return
	}
	dirs, truncated, err := listTerminalDirs(roots, resolved, prefix)
	if err != nil {
		writeTerminalDirsError(w, err)
		return
	}
	var parent *string
	if !terminal.IsRoot(roots, resolved) {
		p := filepath.Dir(resolved)
		parent = &p
	}
	writeJSON(w, http.StatusOK, terminalDirsResponse{Path: resolved, Parent: parent, Dirs: dirs, Truncated: truncated})
}

func splitTerminalDirsPath(raw string) (string, string) {
	if raw == "~" {
		return raw, ""
	}
	i := strings.LastIndexByte(raw, '/')
	if filepath.Separator == '\\' {
		if j := strings.LastIndexByte(raw, '\\'); j > i {
			i = j
		}
	}
	if i < 0 {
		return raw, ""
	}
	return raw[:i+1], raw[i+1:]
}

func listTerminalDirs(roots []string, resolved, prefix string) ([]string, bool, error) {
	entries, err := os.ReadDir(resolved)
	if err != nil {
		return nil, false, err
	}
	showDot := strings.HasPrefix(prefix, ".")
	dirs := make([]string, 0, 16)
	for _, de := range entries {
		name := de.Name()
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		if !showDot && strings.HasPrefix(name, ".") {
			continue
		}
		if !terminalDirEntryIsDir(roots, resolved, de) {
			continue
		}
		if len(dirs) == terminalDirsMaxEntries {
			return dirs, true, nil
		}
		dirs = append(dirs, name)
	}
	return dirs, false, nil
}

func terminalDirEntryIsDir(roots []string, parent string, de fs.DirEntry) bool {
	if de.IsDir() {
		return true
	}
	if de.Type()&fs.ModeSymlink == 0 {
		return false
	}
	_, err := terminal.ResolveUnderRoots(roots, filepath.Join(parent, de.Name()))
	return err == nil
}

func writeTerminalDirsError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, terminal.ErrBadPath):
		writeTerminalError(w, http.StatusBadRequest, "bad_path", "invalid path")
	case errors.Is(err, terminal.ErrNotDir):
		writeTerminalError(w, http.StatusBadRequest, "not_dir", "path is not a directory")
	case errors.Is(err, terminal.ErrOutsideRoot), errors.Is(err, fs.ErrPermission):
		writeTerminalError(w, http.StatusForbidden, "outside_root", "path is outside the allowed folders")
	case errors.Is(err, fs.ErrNotExist):
		writeTerminalError(w, http.StatusNotFound, "not_found", "directory not found")
	default:
		writeTerminalError(w, http.StatusInternalServerError, "dir_read_failed", "directory could not be read")
	}
}
