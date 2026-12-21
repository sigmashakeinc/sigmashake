package terminal

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	EnvTerminalHookKey  = "SSG_TERMINAL_HOOK_KEY"
	ClaudeHookKeyHeader = "X-SSG-Terminal-Hook-Key"
	EnvServePort        = "SSG_SERVE_PORT"

	claudeHookSecretFile = "terminal-hook.secret"
	claudeHookSecretLen  = 32
)

var claudeHookSecret struct {
	mu  sync.Mutex
	key []byte
}

var claudeServePort atomic.Int64

func SetClaudeServePort(port int) {
	if port < 0 {
		port = 0
	}
	claudeServePort.Store(int64(port))
}

func newClaudeHookSecret() ([]byte, error) {
	k := make([]byte, claudeHookSecretLen)
	if _, err := rand.Read(k); err != nil {
		return nil, fmt.Errorf("claude hook key: random: %w", err)
	}
	return k, nil
}

func claudeHookSecretBytes() []byte {
	claudeHookSecret.mu.Lock()
	defer claudeHookSecret.mu.Unlock()
	if claudeHookSecret.key == nil {
		if k, err := newClaudeHookSecret(); err == nil {
			claudeHookSecret.key = k
		}
	}
	return claudeHookSecret.key
}

func setClaudeHookSecret(k []byte) {
	claudeHookSecret.mu.Lock()
	claudeHookSecret.key = k
	claudeHookSecret.mu.Unlock()
}

func readClaudeHookSecretFile(path string) ([]byte, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	k, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(k) != claudeHookSecretLen {
		return nil, false
	}
	return k, true
}

const (
	claudeHookSecretRetries   = 5
	claudeHookSecretRetryWait = 20 * time.Millisecond
)

var claudeHookSecretSleep = time.Sleep

func writeClaudeHookSecretTemp(dir string, line []byte) (string, error) {
	f, err := os.CreateTemp(dir, "."+claudeHookSecretFile+".tmp-*")
	if err != nil {
		return "", err
	}
	name := f.Name()
	_, werr := f.Write(line)
	if serr := f.Sync(); werr == nil {
		werr = serr
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(name)
		return "", werr
	}
	return name, nil
}

func LoadClaudeHookSecret() error {
	path := config.Path(claudeHookSecretFile)
	if k, ok := readClaudeHookSecretFile(path); ok {
		setClaudeHookSecret(k)
		return nil
	}
	k, err := newClaudeHookSecret()
	if err != nil {
		return err
	}
	setClaudeHookSecret(k)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("claude hook key: %w", err)
	}
	tmp, err := writeClaudeHookSecretTemp(dir, []byte(hex.EncodeToString(k)+"\n"))
	if err != nil {
		return fmt.Errorf("claude hook key: write: %w", err)
	}
	defer os.Remove(tmp)
	err = os.Link(tmp, path)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrExist):
		return publishClaudeHookSecretExists(tmp, path)
	default:
		return publishClaudeHookSecretNoLink(tmp, path, err)
	}
}

func publishClaudeHookSecretExists(tmp, path string) error {
	for i := 0; ; i++ {
		if other, ok := readClaudeHookSecretFile(path); ok {
			setClaudeHookSecret(other)
			return nil
		}
		if i >= claudeHookSecretRetries {
			break
		}
		claudeHookSecretSleep(claudeHookSecretRetryWait)
	}
	if rerr := os.Rename(tmp, path); rerr != nil {
		return fmt.Errorf("claude hook key: replace: %w", rerr)
	}
	return nil
}

func publishClaudeHookSecretNoLink(tmp, path string, err error) error {
	if _, serr := os.Lstat(path); serr == nil {
		if other, ok := readClaudeHookSecretFile(path); ok {
			setClaudeHookSecret(other)
			return nil
		}
	}
	if rerr := os.Rename(tmp, path); rerr != nil {
		return fmt.Errorf("claude hook key: %w", err)
	}
	return nil
}

func ClaudeHookPaneKey(id string) string {
	secret := claudeHookSecretBytes()
	if id == "" || len(secret) == 0 {
		return ""
	}
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("ssg-claude-hook-pane\x00" + id))
	return hex.EncodeToString(m.Sum(nil))
}

func ClaudeHookKeyValid(id, key string) bool {
	want := ClaudeHookPaneKey(id)
	if want == "" || key == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(want), []byte(key)) == 1
}
