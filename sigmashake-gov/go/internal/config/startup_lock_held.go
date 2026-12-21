package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
	"sync"
)

const StartupLockEnv = "SSG_STARTUP_LOCK_HELD"

var heldStartupLock struct {
	mu    sync.Mutex
	value string
}

func TryCreateStartupLock() bool {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return false
	}
	lf, err := os.OpenFile(DaemonLockPath(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false
	}
	_, _ = lf.WriteString(hex.EncodeToString(raw))
	_ = lf.Close()
	return true
}

func StartupLockMarkerValue() string {
	nonce := ""
	if raw, err := os.ReadFile(DaemonLockPath()); err == nil {
		nonce = strings.TrimSpace(string(raw))
	}
	return DaemonLockPath() + "|" + nonce
}

func StartupLockEnvEntry() string { return StartupLockEnv + "=" + StartupLockMarkerValue() }

func ClaimStartupLockMarker() {
	value := os.Getenv(StartupLockEnv)
	if value == "" {
		return
	}
	_ = os.Unsetenv(StartupLockEnv)
	heldStartupLock.mu.Lock()
	heldStartupLock.value = value
	heldStartupLock.mu.Unlock()
}

func takeHeldStartupLock() string {
	ClaimStartupLockMarker()
	heldStartupLock.mu.Lock()
	defer heldStartupLock.mu.Unlock()
	value := heldStartupLock.value
	heldStartupLock.value = ""
	return value
}

func removeHeldLock(value string) bool {
	cut := strings.LastIndex(value, "|")
	if cut < 0 {
		return false
	}
	path, nonce := value[:cut], value[cut+1:]
	if nonce == "" || path != DaemonLockPath() {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(raw)) != nonce {
		return false
	}
	return os.Remove(path) == nil
}

func ReleaseHeldStartupLock() bool { return removeHeldLock(takeHeldStartupLock()) }

func ReleaseStartupLockAtBind() {
	value := takeHeldStartupLock()
	if value == "" {
		_ = os.Remove(DaemonLockPath())
		return
	}
	removeHeldLock(value)
}

func StripStartupLockEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if key, _, _ := strings.Cut(kv, "="); strings.EqualFold(key, StartupLockEnv) {
			continue
		}
		out = append(out, kv)
	}
	return out
}
