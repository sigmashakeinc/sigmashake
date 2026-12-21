package configguard

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

func listHookFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		out = append(out, filepath.Join(dir, e.Name()))
	}
	return out
}

func listMarkdownFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
			continue
		}
		out = append(out, filepath.Join(dir, e.Name()))
	}
	return out
}

type fileSnapshot struct {
	exists   bool
	size     int64
	modeBits int64
	mtimeNS  int64
	sha256   string
}

func statPath(path string) fileSnapshot {
	fi, err := os.Stat(path)
	if err != nil {
		return fileSnapshot{exists: false}
	}
	if fi.IsDir() {
		return fileSnapshot{exists: true, size: 0, modeBits: int64(fi.Mode()), mtimeNS: fi.ModTime().UnixNano()}
	}
	return fileSnapshot{
		exists:   true,
		size:     fi.Size(),
		modeBits: int64(fi.Mode()),
		mtimeNS:  fi.ModTime().UnixNano(),
	}
}

func hashPath(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(data) > hashMaxBytes {
		data = data[:hashMaxBytes]
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hashBytes(data []byte) string {
	if len(data) > hashMaxBytes {
		data = data[:hashMaxBytes]
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

const hashMaxBytes = 4 << 20

func snapshotWithHash(path string) fileSnapshot {
	s := statPath(path)
	if s.exists {
		s.sha256 = hashPath(path)
	}
	return s
}
