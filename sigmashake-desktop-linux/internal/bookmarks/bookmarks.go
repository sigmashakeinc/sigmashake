package bookmarks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const FileName = "governed-folder.json"

const portalTimeout = 5 * time.Second

type Folder struct {
	Path     string `json:"path"`
	HostPath string `json:"hostPath,omitempty"`
	DocID    string `json:"docId,omitempty"`
}

type Docs interface {
	Lookup(ctx context.Context, path string) (string, error)
	Info(ctx context.Context, docID string) (string, error)
	Persist(ctx context.Context, path string) (string, error)
}

type Store struct {
	Dir       string
	Sandboxed bool
	Docs      func() (Docs, error)
	DocRoot   string
	Log       func(string)
}

func (s Store) logf(format string, args ...any) {
	if s.Log != nil {
		s.Log(fmt.Sprintf(format, args...))
	}
}

func (s Store) statePath() string { return filepath.Join(s.Dir, FileName) }

func (s Store) docRoot() string {
	if s.DocRoot != "" {
		return s.DocRoot
	}
	return fmt.Sprintf("/run/user/%d/doc", os.Getuid())
}

var docMountRe = regexp.MustCompile(`^/run/user/[0-9]+/doc/([0-9a-f]+)/`)

func (s Store) Record(ctx context.Context, path string) (Folder, error) {
	if !filepath.IsAbs(path) {
		return Folder{}, fmt.Errorf("the governed folder must be an absolute path: %q", path)
	}
	path = filepath.Clean(path)
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		return Folder{}, fmt.Errorf("%s is not a folder that the shell can open", path)
	}
	f := Folder{Path: path}
	if s.Sandboxed {
		f = s.registerWithPortal(ctx, f)
	}
	if err := s.save(f); err != nil {
		return Folder{}, err
	}
	return f, nil
}

func (s Store) registerWithPortal(ctx context.Context, f Folder) Folder {
	docs, err := s.Docs()
	if err != nil {
		s.logf("governed folder: the Documents portal is not available (%v); the folder works for this session only", err)
		return f
	}
	ctx, cancel := context.WithTimeout(ctx, portalTimeout)
	defer cancel()
	id, err := docs.Persist(ctx, f.Path)
	if err != nil {
		s.logf("governed folder: the portal did not keep the folder (%v); it works for this session only", err)
		if known, ok := DocIDOf(f.Path); ok {
			id = known
		} else if id, err = docs.Lookup(ctx, f.Path); err != nil || id == "" {
			return f
		}
	}
	f.DocID = id
	if host, err := docs.Info(ctx, id); err == nil {
		f.HostPath = host
	} else {
		s.logf("governed folder: the portal gave no host path (%v)", err)
	}
	return f
}

func (s Store) Primary(ctx context.Context) (Folder, bool) {
	raw, err := os.ReadFile(s.statePath())
	if err != nil {
		return Folder{}, false
	}
	var f Folder
	if json.Unmarshal(raw, &f) != nil || !filepath.IsAbs(f.Path) {
		return Folder{}, false
	}
	if isDir(f.Path) {
		return f, true
	}
	if !s.Sandboxed || f.DocID == "" {
		return Folder{}, false
	}
	return s.relocate(ctx, f)
}

func (s Store) relocate(ctx context.Context, f Folder) (Folder, bool) {
	docs, err := s.Docs()
	if err != nil {
		return Folder{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, portalTimeout)
	defer cancel()
	host, err := docs.Info(ctx, f.DocID)
	if err != nil || host == "" {
		return Folder{}, false
	}
	moved := filepath.Join(s.docRoot(), f.DocID, filepath.Base(host))
	if !isDir(moved) {
		return Folder{}, false
	}
	f.Path, f.HostPath = moved, host
	if err := s.save(f); err != nil {
		s.logf("governed folder: the new path could not be saved (%v)", err)
	}
	s.logf("governed folder: found again through the portal")
	return f, true
}

func (s Store) Clear() error {
	if err := os.Remove(s.statePath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func Label(f *Folder, home string) string {
	if f == nil || f.Path == "" {
		return "Folder: ~ (default)"
	}
	shown := f.Path
	if f.HostPath != "" {
		shown = f.HostPath
	}
	if shown == home {
		return "Folder: ~"
	}
	if home != "" && home != "/" && strings.HasPrefix(shown, home+"/") {
		return "Folder: ~" + shown[len(home):]
	}
	return "Folder: " + shown
}

func DocIDOf(path string) (string, bool) {
	m := docMountRe.FindStringSubmatch(path)
	if m == nil {
		return "", false
	}
	return m[1], true
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func (s Store) save(f Folder) error {
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, FileName+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, s.statePath()); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
