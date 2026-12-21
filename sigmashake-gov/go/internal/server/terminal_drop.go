package server

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	terminalDropMaxBytes = 20 << 20
	terminalDropRetain   = 7 * 24 * time.Hour
	terminalDropPrefix   = "drop-"

	terminalDropMaxInflight = 4
	terminalDropMaxAttempts = 3
	terminalDropMaxSide     = 32768
	terminalDropMaxPixels   = 1 << 28
)

var terminalDropSem = make(chan struct{}, terminalDropMaxInflight)

var (
	errDropEmpty   = errors.New("terminal drop: empty body")
	errDropWrite   = errors.New("terminal drop: write failed")
	errDropDamaged = errors.New("terminal drop: damaged or oversized image")
)

func terminalDropPaste(goos, path string) string {
	if goos == "windows" {
		if strings.ContainsRune(path, ' ') {
			return `"` + path + `"`
		}
		return path
	}
	var b strings.Builder
	for _, r := range path {
		if !terminalDropShellSafe(r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func terminalDropShellSafe(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r >= 0x80:
		return true
	}
	return strings.ContainsRune("_@%+=:,./-", r)
}

var terminalDropDir = func() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".sigmashake", "terminal-drops"), nil
}

var (
	terminalDropRandRead = rand.Read
	terminalDropWrite    = func(f *os.File, b []byte) (int, error) { return f.Write(b) }
	terminalDropChmod    = os.Chmod
)

func terminalDropImageExt(body []byte) (string, bool) {
	switch http.DetectContentType(body) {
	case "image/png":
		return ".png", true
	case "image/jpeg":
		return ".jpg", true
	case "image/gif":
		return ".gif", true
	case "image/webp":
		return ".webp", true
	}
	return "", false
}

func terminalDropWebPDims(b []byte) (w, h int, ok bool) {
	if len(b) < 20 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return 0, 0, false
	}
	switch string(b[12:16]) {
	case "VP8 ":
		return terminalDropWebPLossy(b)
	case "VP8L":
		return terminalDropWebPLossless(b)
	case "VP8X":
		return terminalDropWebPExtended(b)
	}
	return 0, 0, false
}

func terminalDropWebPLossy(b []byte) (w, h int, ok bool) {
	if len(b) < 30 || b[23] != 0x9d || b[24] != 0x01 || b[25] != 0x2a {
		return 0, 0, false
	}
	return int(binary.LittleEndian.Uint16(b[26:]) & 0x3fff), int(binary.LittleEndian.Uint16(b[28:]) & 0x3fff), true
}

func terminalDropWebPLossless(b []byte) (w, h int, ok bool) {
	if len(b) < 25 || b[20] != 0x2f {
		return 0, 0, false
	}
	v := binary.LittleEndian.Uint32(b[21:])
	return int(v&0x3fff) + 1, int(v>>14&0x3fff) + 1, true
}

func terminalDropWebPExtended(b []byte) (w, h int, ok bool) {
	if len(b) < 30 {
		return 0, 0, false
	}
	return (int(b[24]) | int(b[25])<<8 | int(b[26])<<16) + 1, (int(b[27]) | int(b[28])<<8 | int(b[29])<<16) + 1, true
}

func terminalDropNameExt(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	i := strings.LastIndexByte(name, '.')
	if i < 0 {
		return ".bin"
	}
	ext := strings.ToLower(name[i+1:])
	if len(ext) < 1 || len(ext) > 16 {
		return ".bin"
	}
	for _, c := range ext {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return ".bin"
		}
	}
	return "." + ext
}

func terminalDropImageNameExt(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}

func terminalDropValidate(body []byte, ext string) error {
	var w, h int
	if ext == ".webp" {
		var ok bool
		if w, h, ok = terminalDropWebPDims(body); !ok {
			return errDropDamaged
		}
	} else {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(body))
		if err != nil {
			return errDropDamaged
		}
		w, h = cfg.Width, cfg.Height
	}
	if w <= 0 || h <= 0 || w > terminalDropMaxSide || h > terminalDropMaxSide || int64(w)*int64(h) > terminalDropMaxPixels {
		return errDropDamaged
	}
	return nil
}

func terminalDropResolveExt(body []byte, name string) (string, error) {
	if ext, isImage := terminalDropImageExt(body); isImage {
		return ext, terminalDropValidate(body, ext)
	}
	ext := terminalDropNameExt(name)
	if terminalDropImageNameExt(ext) {
		return "", errDropDamaged
	}
	return ext, nil
}

func terminalDropPrepareDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("[terminal/drop] mkdir failed: %v", err)
		return errDropWrite
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	if di, err := os.Stat(dir); err == nil && di.Mode().Perm()&^0o700 != 0 {
		if err := terminalDropChmod(dir, 0o700); err != nil {
			log.Printf("[terminal/drop] chmod dir failed: %v", err)
		}
	}
	return nil
}

func terminalDropCreate(dir, ext string, now time.Time) (string, *os.File, error) {
	for attempt := 1; ; attempt++ {
		var rnd [4]byte
		if _, err := terminalDropRandRead(rnd[:]); err != nil {
			log.Printf("[terminal/drop] rand failed: %v", err)
			return "", nil, errDropWrite
		}
		name := terminalDropPrefix + now.Format("20060102-150405") + "-" + hex.EncodeToString(rnd[:]) + ext
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			return path, f, nil
		}
		if errors.Is(err, fs.ErrExist) && attempt < terminalDropMaxAttempts {
			continue
		}
		log.Printf("[terminal/drop] create failed: %v", err)
		return "", nil, errDropWrite
	}
}

func saveTerminalDrop(dir string, body []byte, name string, now time.Time) (string, error) {
	if len(body) == 0 {
		return "", errDropEmpty
	}
	ext, err := terminalDropResolveExt(body, name)
	if err != nil {
		return "", err
	}
	if err := terminalDropPrepareDir(dir); err != nil {
		return "", err
	}
	path, f, err := terminalDropCreate(dir, ext, now)
	if err != nil {
		return "", err
	}
	_, werr := terminalDropWrite(f, body)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(path)
		log.Printf("[terminal/drop] write failed: %v %v", werr, cerr)
		return "", errDropWrite
	}
	pruneTerminalDrops(dir, now)
	return path, nil
}

func pruneTerminalDrops(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		log.Printf("[terminal/drop] prune readdir: %v", err)
		return
	}
	cutoff := now.Add(-terminalDropRetain)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), terminalDropPrefix) || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			log.Printf("[terminal/drop] prune %s: %v", e.Name(), err)
		}
	}
}

func (r *Router) handleTerminalDrop(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	if id == "" || r.termHub.Get(id) == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return
	}
	select {
	case terminalDropSem <- struct{}{}:
		defer func() { <-terminalDropSem }()
	default:
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "Too many uploads in progress. Try again."})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, terminalDropMaxBytes))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "File is larger than 20 MB"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "could not read request body"})
		return
	}
	dir, err := terminalDropDir()
	if err != nil {
		log.Printf("[terminal/drop] resolve dir: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Could not save file"})
		return
	}
	path, err := saveTerminalDrop(dir, body, req.URL.Query().Get("name"), time.Now())
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"path": path, "paste": terminalDropPaste(runtime.GOOS, path)})
	case errors.Is(err, errDropEmpty):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Empty file"})
	case errors.Is(err, errDropDamaged):
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": "The image is damaged or too large to attach"})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Could not save file"})
	}
}
