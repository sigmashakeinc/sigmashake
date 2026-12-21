package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const sockPathReserve = len(".next")

const fallbackSocketBase = "/tmp"

func socketPathLimit() int {
	if runtime.GOOS == "linux" || runtime.GOOS == "android" {
		return 107 - sockPathReserve
	}
	return 103 - sockPathReserve
}

func socketPathTooLong(p string) bool {
	return runtime.GOOS != "windows" && len(p) > socketPathLimit()
}

func longDaemonSocketPath() string {
	if p := os.Getenv("SSG_DAEMON_SOCKET"); p != "" {
		return p
	}
	return Path("run", WorkspaceHash(), "evald.sock")
}

func fallbackSocketPath(long string) (string, bool) {
	if runtime.GOOS == "windows" {
		return "", false
	}
	base, err := filepath.EvalSymlinks(fallbackSocketBase)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256([]byte(long))
	name := fmt.Sprintf("ssg-%d-%s", os.Getuid(), hex.EncodeToString(sum[:])[:12])
	p := filepath.Join(base, name, "evald.sock")
	if socketPathTooLong(p) {
		return "", false
	}
	return p, true
}

func EnsureDaemonSocketDir(sock string) error {
	long := longDaemonSocketPath()
	if fb, ok := fallbackSocketPath(long); ok && sock == fb && fb != long {
		dir := filepath.Dir(fb)
		if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
			return err
		}
		if _, safe := ownedSocketDir(dir); !safe {
			return fmt.Errorf("socket directory %s is not a private directory owned by this user; remove it or set SSG_DAEMON_SOCKET", dir)
		}
		_ = os.Chmod(dir, 0o700)
		return nil
	}
	if socketPathTooLong(sock) {
		return fmt.Errorf("socket path %s is %d bytes; the limit is %d bytes; set SSG_DAEMON_SOCKET to a shorter path", sock, len(sock), socketPathLimit())
	}
	return os.MkdirAll(filepath.Dir(sock), 0o755)
}

func removeOwnedEmptyDir(dir string) bool {
	if _, safe := ownedSocketDir(dir); !safe {
		return false
	}
	return os.Remove(dir) == nil
}

var fallbackSocketDirName = regexp.MustCompile(`^ssg-[0-9]+-[0-9a-f]{12}$`)

func RemoveAllFallbackSocketDirs() int {
	if runtime.GOOS == "windows" {
		return 0
	}
	base, err := filepath.EvalSymlinks(fallbackSocketBase)
	if err != nil {
		return 0
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return 0
	}
	prefix := fmt.Sprintf("ssg-%d-", os.Getuid())
	removed := 0
	for _, e := range entries {
		name := e.Name()
		if fallbackSocketDirName.MatchString(name) && strings.HasPrefix(name, prefix) &&
			removeFallbackDirOf(filepath.Join(base, name)) {
			removed++
		}
	}
	return removed
}

func removeFallbackDirOf(dir string) bool {
	if _, safe := ownedSocketDir(dir); !safe {
		return false
	}
	sock := filepath.Join(dir, "evald.sock")
	if fi, err := os.Lstat(sock); err == nil && fi.Mode()&os.ModeSocket != 0 {
		if socketAnswers(sock) {
			return false
		}
		_ = os.Remove(sock)
	}
	return removeOwnedEmptyDir(dir)
}

func socketAnswers(sock string) bool {
	st, _ := ProbeDialClass(sock, 200*time.Millisecond)
	return st != SocketDead
}
