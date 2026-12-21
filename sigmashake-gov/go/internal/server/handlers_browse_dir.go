package server

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

var browseDirMaxEntries = 2000

type browseDirEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Dir  bool   `json:"dir"`
}

type browseDirErrResult struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason"`
	Error  string `json:"error"`
}

func (r *Router) registerBrowseDir() {
	r.mux.HandleFunc("GET /api/json/browse-dir", r.handleJSONBrowseDir)
}

func (r *Router) handleJSONBrowseDir(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	home := browseDirHome()

	reqPath := q.Get("path")
	if reqPath == "" || strings.HasPrefix(reqPath, "~") {
		if isUNCOrDevicePath(browseDirGOOS, home) {
			writeJSON(w, http.StatusBadRequest, browseDirErrResult{
				Reason: "invalid_path",
				Error:  "the home folder is on a network share (UNC path); the folder picker does not open it. Give a local drive path.",
			})
			return
		}
	}
	if reqPath == "" {
		reqPath = home
	} else {
		reqPath = browseDirExpandTilde(reqPath, home)
	}

	cleaned, status, errRes := browseDirResolveDir(reqPath)
	if errRes != nil {
		writeJSON(w, status, *errRes)
		return
	}

	dirEntries, readErr := os.ReadDir(cleaned)
	if readErr != nil {
		writeJSON(w, browseDirStatErrStatus(readErr), browseDirErrResult{
			Reason: browseDirStatErrReason(readErr),
			Error:  readErr.Error(),
		})
		return
	}

	entries := browseDirCollect(cleaned, dirEntries, q.Get("files") == "1", q.Get("hidden") == "1")
	entries, truncated := browseDirSortAndCap(entries)

	parent := filepath.Dir(cleaned)
	if parent == cleaned {
		parent = ""
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"path":      cleaned,
		"parent":    parent,
		"home":      home,
		"entries":   entries,
		"truncated": truncated,
	})
}

func browseDirResolveDir(reqPath string) (string, int, *browseDirErrResult) {
	if strings.ContainsRune(reqPath, 0) {
		return "", http.StatusBadRequest, &browseDirErrResult{
			Reason: "invalid_path",
			Error:  "path must not contain a NUL byte.",
		}
	}

	cleaned := filepath.Clean(reqPath)
	if isUNCOrDevicePath(browseDirGOOS, reqPath) || isUNCOrDevicePath(browseDirGOOS, cleaned) {
		return "", http.StatusBadRequest, &browseDirErrResult{
			Reason: "invalid_path",
			Error:  "a UNC or device path (network share) is not allowed; give a local drive path.",
		}
	}
	if cleaned == "" || !filepath.IsAbs(cleaned) {
		return "", http.StatusBadRequest, &browseDirErrResult{
			Reason: "invalid_path",
			Error:  "path must be an absolute directory path.",
		}
	}

	info, statErr := os.Stat(cleaned)
	if statErr != nil {
		return "", browseDirStatErrStatus(statErr), &browseDirErrResult{
			Reason: browseDirStatErrReason(statErr),
			Error:  statErr.Error(),
		}
	}
	if !info.IsDir() {
		return "", http.StatusBadRequest, &browseDirErrResult{
			Reason: "not_dir",
			Error:  cleaned + " is not a directory.",
		}
	}
	return cleaned, 0, nil
}

func browseDirCollect(cleaned string, dirEntries []fs.DirEntry, includeFiles, includeHidden bool) []browseDirEntry {
	entries := make([]browseDirEntry, 0, len(dirEntries))
	for _, de := range dirEntries {
		name := de.Name()
		if !includeHidden && strings.HasPrefix(name, ".") {
			continue
		}

		isDir := browseDirEntryIsDir(de, cleaned)
		if !isDir && !includeFiles {
			continue
		}

		entries = append(entries, browseDirEntry{
			Name: name,
			Path: filepath.Join(cleaned, name),
			Dir:  isDir,
		})
	}
	return entries
}

func browseDirEntryIsDir(de fs.DirEntry, cleaned string) bool {
	isDir := de.IsDir()
	if de.Type()&fs.ModeSymlink != 0 {
		if target, err := os.Stat(filepath.Join(cleaned, de.Name())); err == nil {
			isDir = target.IsDir()
		} else {
			isDir = false
		}
	}
	return isDir
}

func browseDirSortAndCap(entries []browseDirEntry) ([]browseDirEntry, bool) {
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Dir != entries[j].Dir {
			return entries[i].Dir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	truncated := false
	if len(entries) > browseDirMaxEntries {
		entries = entries[:browseDirMaxEntries]
		truncated = true
	}
	return entries, truncated
}

var (
	browseDirUserHome = os.UserHomeDir
	browseDirGOOS     = runtime.GOOS
)

func isUNCOrDevicePath(goos, p string) bool {
	if goos != "windows" || len(p) < 2 {
		return false
	}
	isSep := func(c byte) bool { return c == '\\' || c == '/' }
	return isSep(p[0]) && isSep(p[1])
}

func browseDirHome() string {
	if home, err := browseDirUserHome(); err == nil && home != "" {
		return home
	}
	if browseDirGOOS == "windows" {
		vol := filepath.VolumeName(os.Getenv("SystemDrive"))
		if vol == "" {
			vol = "C:"
		}
		return vol + `\`
	}
	return "/"
}

func browseDirExpandTilde(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || (browseDirGOOS == "windows" && strings.HasPrefix(p, `~\`)) {
		return filepath.Join(home, p[2:])
	}
	return p
}

func browseDirStatErrStatus(err error) int {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return http.StatusForbidden
	case errors.Is(err, fs.ErrNotExist):
		return http.StatusNotFound
	default:
		return http.StatusNotFound
	}
}

func browseDirStatErrReason(err error) string {
	if errors.Is(err, fs.ErrPermission) {
		return "forbidden"
	}
	return "not_found"
}
