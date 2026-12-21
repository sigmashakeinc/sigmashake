package server

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

const terminalPrefsMaxBytes = 16 * 1024

var terminalPrefsRemoteKeys = map[string]bool{
	"terminal_config":   true,
	"ssg_eval_terminal": true,
	"bar_layout":        true,
}

func terminalPrefsRemoteKeyDenied(patch map[string]json.RawMessage) string {
	for key := range patch {
		if !terminalPrefsRemoteKeys[key] {
			return key
		}
	}
	return ""
}

var terminalPrefsWriteMu sync.Mutex
var errTerminalPrefsUnsafePath = errors.New("terminal prefs: unsafe managed path")

type terminalPrefsDocument struct {
	Rev   uint64                     `json:"rev"`
	Prefs map[string]json.RawMessage `json:"prefs"`
}

type terminalPrefsBodyError struct {
	message string
	cause   error
}

func (err *terminalPrefsBodyError) Error() string {
	return err.message
}

func (err *terminalPrefsBodyError) Unwrap() error {
	return err.cause
}

func terminalPrefsFilePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("terminal prefs: resolve home: %w", err)
	}
	return filepath.Join(home, ".sigmashake", "terminal", "prefs.json"), nil
}

func emptyTerminalPrefsDocument() terminalPrefsDocument {
	return terminalPrefsDocument{Prefs: make(map[string]json.RawMessage)}
}

func openTerminalPrefsManagedDir(parent *os.Root, name string, create bool) (*os.Root, error) {
	info, err := terminalPrefsLstatManaged(parent, name, create)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, fmt.Errorf("%w: %s directory", errTerminalPrefsUnsafePath, name)
	}

	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, fmt.Errorf("terminal prefs: open %s directory: %w", name, err)
	}
	rootInfo, err := root.Stat(".")
	if err != nil || !os.SameFile(info, rootInfo) {
		_ = root.Close()
		return nil, fmt.Errorf("%w: %s directory changed", errTerminalPrefsUnsafePath, name)
	}
	if create {
		if err := root.Chmod(".", 0o700); err != nil {
			_ = root.Close()
			return nil, fmt.Errorf("terminal prefs: secure %s directory: %w", name, err)
		}
	}
	return root, nil
}

func terminalPrefsLstatManaged(parent *os.Root, name string, create bool) (os.FileInfo, error) {
	info, err := parent.Lstat(name)
	if errors.Is(err, os.ErrNotExist) && create {
		if mkdirErr := parent.Mkdir(name, 0o700); mkdirErr != nil &&
			!errors.Is(mkdirErr, os.ErrExist) {
			return nil, fmt.Errorf("terminal prefs: create %s directory: %w", name, mkdirErr)
		}
		return parent.Lstat(name)
	}
	return info, err
}

func openTerminalPrefsRoot(path string, create bool) (*os.Root, error) {
	terminalDir := filepath.Dir(path)
	stateDir := filepath.Dir(terminalDir)
	baseDir := filepath.Dir(stateDir)

	baseRoot, err := os.OpenRoot(baseDir)
	if err != nil {
		return nil, fmt.Errorf("terminal prefs: open base directory: %w", err)
	}
	defer baseRoot.Close()

	stateRoot, err := openTerminalPrefsManagedDir(baseRoot, filepath.Base(stateDir), create)
	if err != nil {
		return nil, err
	}
	defer stateRoot.Close()

	root, err := openTerminalPrefsManagedDir(stateRoot, filepath.Base(terminalDir), create)
	if err != nil {
		return nil, err
	}
	return root, nil
}

func verifyTerminalPrefsFile(root *os.Root) (os.FileInfo, error) {
	info, err := root.Lstat("prefs.json")
	if errors.Is(err, os.ErrNotExist) {
		return nil, os.ErrNotExist
	}
	if err != nil {
		return nil, fmt.Errorf("terminal prefs: inspect file: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: prefs.json", errTerminalPrefsUnsafePath)
	}
	return info, nil
}

func readTerminalPrefs(path string) (terminalPrefsDocument, error) {
	root, err := openTerminalPrefsRoot(path, false)
	if errors.Is(err, os.ErrNotExist) {
		return emptyTerminalPrefsDocument(), nil
	}
	if err != nil {
		return terminalPrefsDocument{}, err
	}
	defer root.Close()

	data, missing, err := readTerminalPrefsBytes(root)
	if missing {
		return emptyTerminalPrefsDocument(), nil
	}
	if err != nil {
		return terminalPrefsDocument{}, err
	}

	var doc terminalPrefsDocument
	if err := json.Unmarshal(data, &doc); err != nil || doc.Prefs == nil {
		log.Printf("[terminal/prefs] corrupt preferences at %s — using empty preferences", path)
		return emptyTerminalPrefsDocument(), nil
	}
	return doc, nil
}

func readTerminalPrefsBytes(root *os.Root) (data []byte, missing bool, err error) {
	expected, err := verifyTerminalPrefsFile(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	file, err := root.Open("prefs.json")
	if err != nil {
		return nil, false, fmt.Errorf("terminal prefs: open file: %w", err)
	}
	actual, statErr := file.Stat()
	if statErr != nil || !os.SameFile(expected, actual) {
		_ = file.Close()
		return nil, false, fmt.Errorf("%w: prefs.json changed", errTerminalPrefsUnsafePath)
	}
	data, err = io.ReadAll(file)
	closeErr := file.Close()
	if err != nil {
		return nil, false, fmt.Errorf("terminal prefs: read: %w", err)
	}
	if closeErr != nil {
		return nil, false, fmt.Errorf("terminal prefs: close after read: %w", closeErr)
	}
	return data, false, nil
}

func decodeTerminalPrefsPatch(body io.Reader) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(body)
	var patch map[string]json.RawMessage
	if err := decoder.Decode(&patch); err != nil {
		return nil, &terminalPrefsBodyError{
			message: "body must be a JSON object",
			cause:   err,
		}
	}
	if patch == nil {
		return nil, errors.New("body must be a JSON object")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != nil {
		if errors.Is(err, io.EOF) {
			return patch, nil
		}
		return nil, &terminalPrefsBodyError{
			message: "body must contain one JSON object",
			cause:   err,
		}
	}
	if trailing != nil {
		return nil, errors.New("body must contain one JSON object")
	}
	return nil, errors.New("body must contain one JSON object")
}

func createTerminalPrefsTemp(root *os.Root) (*os.File, string, error) {
	var random [8]byte
	for range 10 {
		if _, err := rand.Read(random[:]); err != nil {
			return nil, "", fmt.Errorf("terminal prefs: random temp name: %w", err)
		}
		name := ".prefs-" + hex.EncodeToString(random[:]) + ".tmp"
		file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return file, name, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, "", fmt.Errorf("terminal prefs: create temp file: %w", err)
		}
	}
	return nil, "", errors.New("terminal prefs: could not allocate temp file")
}

func writeTerminalPrefs(path string, data []byte) error {
	root, err := openTerminalPrefsRoot(path, true)
	if err != nil {
		return err
	}
	defer root.Close()

	if err := terminalPrefsVerifyForWrite(root); err != nil {
		return err
	}

	tmp, tmpName, err := createTerminalPrefsTemp(root)
	if err != nil {
		return err
	}
	defer root.Remove(tmpName)

	if err := terminalPrefsWriteTemp(tmp, data); err != nil {
		return err
	}
	if err := terminalPrefsVerifyForWrite(root); err != nil {
		return err
	}
	if err := root.Rename(tmpName, "prefs.json"); err != nil {
		return fmt.Errorf("terminal prefs: replace file: %w", err)
	}
	return nil
}

func terminalPrefsVerifyForWrite(root *os.Root) error {
	if _, err := verifyTerminalPrefsFile(root); err != nil &&
		!errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func terminalPrefsWriteTemp(tmp *os.File, data []byte) error {
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("terminal prefs: secure temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("terminal prefs: write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("terminal prefs: close temp file: %w", err)
	}
	return nil
}

func logTerminalPrefsFailure(action string, err error) {
	if errors.Is(err, errTerminalPrefsUnsafePath) {
		log.Printf("[terminal/prefs] WARNING: rejected unsafe managed path during %s: %v", action, err)
		return
	}
	log.Printf("[terminal/prefs] %s failed: %v", action, err)
}

func (r *Router) handleTerminalPrefsGet(w http.ResponseWriter, _ *http.Request) {
	path, err := terminalPrefsFilePath()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "terminal preferences unavailable"})
		return
	}
	doc, err := readTerminalPrefs(path)
	if err != nil {
		logTerminalPrefsFailure("read", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "terminal preferences unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (r *Router) handleTerminalPrefsPut(w http.ResponseWriter, req *http.Request) {
	patch, ok := terminalPrefsReadPatch(w, req)
	if !ok {
		return
	}
	path, err := terminalPrefsFilePath()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "terminal preferences unavailable"})
		return
	}

	terminalPrefsWriteMu.Lock()
	defer terminalPrefsWriteMu.Unlock()

	doc, err := readTerminalPrefs(path)
	if err != nil {
		logTerminalPrefsFailure("read before write", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "terminal preferences unavailable"})
		return
	}
	terminalPrefsApplyPatch(&doc, patch)

	data, err := json.Marshal(doc)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid preferences"})
		return
	}
	if len(data) > terminalPrefsMaxBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "preferences exceed 16KB"})
		return
	}
	if err := writeTerminalPrefs(path, data); err != nil {
		logTerminalPrefsFailure("persist", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not persist terminal preferences"})
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func terminalPrefsReadPatch(w http.ResponseWriter, req *http.Request) (map[string]json.RawMessage, bool) {
	body := http.MaxBytesReader(w, req.Body, terminalPrefsMaxBytes)
	patch, err := decodeTerminalPrefsPatch(body)
	if err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "request body exceeds 16KB"})
			return nil, false
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return nil, false
	}
	if !isRemoteListenerRequest(req) {
		return patch, true
	}
	if key := terminalPrefsRemoteKeyDenied(patch); key != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "preference key not allowed from a remote client: " + key})
		return nil, false
	}
	return patch, true
}

func terminalPrefsApplyPatch(doc *terminalPrefsDocument, patch map[string]json.RawMessage) {
	for key, value := range patch {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			delete(doc.Prefs, key)
			continue
		}
		doc.Prefs[key] = value
	}
	doc.Rev++
}
