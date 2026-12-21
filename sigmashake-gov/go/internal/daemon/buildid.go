package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
)

var (
	selfBuildIDMu   sync.Mutex
	selfBuildIDDone bool
	selfBuildIDVal  atomic.Value

	selfBuildIDPath = os.Executable
)

func SelfBuildID() string {
	selfBuildIDMu.Lock()
	defer selfBuildIDMu.Unlock()
	if !selfBuildIDDone {
		selfBuildIDVal.Store(hashExecutable())
		selfBuildIDDone = true
	}
	v, _ := selfBuildIDVal.Load().(string)
	return v
}

func HashImageFile(path string) string {
	return hashFile(path)
}

func selfBuildIDIfReady() string {
	v, _ := selfBuildIDVal.Load().(string)
	return v
}

func hashExecutable() string {
	path, err := selfBuildIDHashPath()
	if err != nil {
		return ""
	}
	return hashFileIdentity(path, loadStartImage())
}

var startImageInfo atomic.Pointer[os.FileInfo]

func loadStartImage() os.FileInfo {
	if p := startImageInfo.Load(); p != nil {
		return *p
	}
	return nil
}

var selfBuildIDHashPath = func() (string, error) {
	if runtime.GOOS == "linux" {
		if _, err := os.Stat("/proc/self/exe"); err == nil {
			return "/proc/self/exe", nil
		}
	}
	return selfBuildIDPath()
}

var hashFileAfterRead = func() {}

func hashFile(path string) string {
	return hashFileIdentity(path, nil)
}

func hashFileIdentity(path string, want os.FileInfo) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return ""
	}
	if want != nil && !sameFileIdentity(want, before) {
		return ""
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	hashFileAfterRead()
	after, err := statIdentity(path)
	if err != nil || !sameFileIdentity(before, after) {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func statIdentity(path string) (os.FileInfo, error) {
	fi, err := os.Stat(path)
	if err == nil {
		_ = os.SameFile(fi, fi)
	}
	return fi, err
}

func sameFileIdentity(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
