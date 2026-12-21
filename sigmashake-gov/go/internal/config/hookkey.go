package config

import (
	"os"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/secretstore"
)

const (
	HookKeyFile      = "hook.key"
	HookKeyHeader    = "X-SSG-Hook-Key"
	OwnerTokenHeader = "X-SigmaShake-Token"

	hookKeyMaxBytes = 256
)

func SetDashTokenStoreForTest(mode secretstore.Mode, open func(secretstore.Mode, string) (secretstore.Store, error)) (restore func()) {
	oldOpen, oldMode := dashTokenOpen, dashTokenMode
	dashTokenMode, dashTokenOpen = mode, open
	return func() { dashTokenOpen, dashTokenMode = oldOpen, oldMode }
}

func HookKeyPath() string { return Path(HookKeyFile) }

func ReadHookKey() string {
	path := HookKeyPath()
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, hookKeyMaxBytes)
	n, err := f.Read(buf)
	if err != nil && n == 0 {
		return ""
	}
	return strings.TrimSpace(string(buf[:n]))
}

func HookAuthHeader() (name, value string) {
	if key := ReadHookKey(); key != "" {
		return HookKeyHeader, key
	}
	rec, err := ReadDashboardTokenFileOnly()
	if err != nil || rec.Token == "" {
		return "", ""
	}
	return OwnerTokenHeader, rec.Token
}
