package chatbridge

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const needsInputKeyFile = "needsinput.key"

var (
	fpKey         atomic.Pointer[[]byte]
	ephemeralOnce sync.Once
	ephemeralKey  []byte
)

func fingerprintKey() []byte {
	if p := fpKey.Load(); p != nil {
		return *p
	}
	ephemeralOnce.Do(func() {
		ephemeralKey = make([]byte, 32)
		_, _ = rand.Read(ephemeralKey)
	})
	return ephemeralKey
}

var fpKeyHardenFn = config.HardenFileACL

func NeedsInputKeyPath() string {
	return filepath.Join(config.Dir(), chatbridgeDirName, needsInputKeyFile)
}

func loadOrCreateKey(path string) ([]byte, error) {
	if raw, err := os.ReadFile(path); err == nil {
		if k, derr := hex.DecodeString(strings.TrimSpace(string(raw))); derr == nil && len(k) == 32 {
			if herr := fpKeyHardenFn(path); herr != nil {
				return k, errors.New("needsinput key: cannot make the key file owner-only")
			}
			return k, nil
		}
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, errors.New("needsinput key: no random bytes")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return k, errors.New("needsinput key: cannot create the directory")
	}
	err := config.AtomicWriteSecretWith(path, []byte(hex.EncodeToString(k)+"\n"), func(tmp string) error {
		return fpKeyHardenFn(tmp)
	})
	if err != nil {
		return k, errors.New("needsinput key: cannot write the key file")
	}
	return k, nil
}

func installFingerprintKey() error {
	k, err := loadOrCreateKey(NeedsInputKeyPath())
	if k != nil {
		fpKey.Store(&k)
	}
	return err
}

func inputFingerprint(sessionID, kind, text string) string {
	m := hmac.New(sha256.New, fingerprintKey())
	m.Write([]byte(sessionID + "\x00" + kind + "\x00" + text))
	return hex.EncodeToString(m.Sum(nil))[:fingerprintHexLen]
}
