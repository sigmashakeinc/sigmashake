package ccusage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	keychainService         = "Claude Code-credentials"
	keychainTimeout         = 5 * time.Second
	keychainFailTTL         = 10 * time.Minute
	keychainPlanTTL         = 30 * time.Second
	keychainHashHexLen      = 8
	keychainReasonNoSupport = "keychain is not available on this OS"
	keychainReasonSkipped   = "keychain is disabled for this process"

	keychainOptOutEnv  = "SSG_NO_KEYCHAIN"
	keychainTestDirEnv = "SIGMASHAKE_TEST_DIR"

	keychainMaxWriteLine = 3500
)

type keychainRunner func(ctx context.Context, service, account string) ([]byte, error)

type keychainWriter func(ctx context.Context, service, account string, secret []byte) error

var (
	keychainRun       keychainRunner = runSecurity
	keychainWrite     keychainWriter = writeSecurity
	keychainSupported                = keychainSupportedDefault
	keychainAccount                  = defaultKeychainAccount
	keychainNow                      = time.Now

	keychainMu      sync.Mutex
	keychainSkipLog = map[string]bool{}
	keychainFails   = map[string]time.Time{}
	keychainPlans   = map[string]keychainPlanEntry{}
)

type keychainPlanEntry struct {
	plan string
	at   time.Time
}

func KeychainServiceName(configDir string) string {
	if configDir == "" {
		return keychainService
	}
	abs, err := filepath.Abs(configDir)
	if err != nil {
		abs = configDir
	}
	sum := sha256.Sum256([]byte(abs))
	return keychainService + "-" + hex.EncodeToString(sum[:])[:keychainHashHexLen]
}

func keychainSkipReason() string {
	if os.Getenv(keychainTestDirEnv) != "" {
		return keychainTestDirEnv
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv(keychainOptOutEnv))) {
	case "", "0", "false":
		return ""
	}
	return keychainOptOutEnv
}

func keychainEnabled() bool {
	if !keychainSupported {
		return false
	}
	reason := keychainSkipReason()
	if reason == "" {
		return true
	}
	keychainMu.Lock()
	first := !keychainSkipLog[reason]
	keychainSkipLog[reason] = true
	keychainMu.Unlock()
	if first {
		log.Printf("ccusage: keychain access skipped (%s is set); no Keychain read or write in this process", reason)
	}
	return false
}

func defaultKeychainAccount() string {
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

func keychainCredential(configDir string) []byte {
	if !keychainEnabled() {
		return nil
	}
	service := KeychainServiceName(configDir)
	keychainMu.Lock()
	failedAt, failed := keychainFails[service]
	keychainMu.Unlock()
	if failed && keychainNow().Sub(failedAt) < keychainFailTTL {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), keychainTimeout)
	defer cancel()
	out, err := keychainRun(ctx, service, keychainAccount())
	data := []byte(strings.TrimSpace(string(out)))
	if err != nil || len(data) == 0 {
		keychainMu.Lock()
		keychainFails[service] = keychainNow()
		keychainMu.Unlock()
		log.Printf("ccusage: keychain read failed service=%q; the next try is in %s", service, keychainFailTTL)
		return nil
	}
	keychainMu.Lock()
	delete(keychainFails, service)
	keychainMu.Unlock()
	return data
}

func KeychainPlan(configDir string) (found bool, plan string) {
	if !keychainEnabled() {
		return false, ""
	}
	service := KeychainServiceName(configDir)
	keychainMu.Lock()
	e, ok := keychainPlans[service]
	keychainMu.Unlock()
	if ok && keychainNow().Sub(e.at) < keychainPlanTTL {
		return true, e.plan
	}
	data := keychainCredential(configDir)
	if data == nil {
		return false, ""
	}
	_, plan = parseCreds(data)
	keychainMu.Lock()
	keychainPlans[service] = keychainPlanEntry{plan: plan, at: keychainNow()}
	keychainMu.Unlock()
	return true, plan
}

func keychainStore(configDir string, data []byte) error {
	if !keychainSupported {
		return errors.New(keychainReasonNoSupport)
	}
	if !keychainEnabled() {
		return errors.New(keychainReasonSkipped)
	}
	service := KeychainServiceName(configDir)
	ctx, cancel := context.WithTimeout(context.Background(), keychainTimeout)
	defer cancel()
	if err := keychainWrite(ctx, service, keychainAccount(), data); err != nil {
		return errKeychainWrite
	}
	keychainMu.Lock()
	delete(keychainFails, service)
	delete(keychainPlans, service)
	keychainMu.Unlock()
	return nil
}

var (
	errKeychainWrite   = errors.New("keychain write failed")
	errKeychainSyntax  = errors.New("keychain service or account cannot be quoted")
	errKeychainTooLong = errors.New("keychain write line is too long")
	keychainBadQuoting = "\"\\\n\r\x00"
)

func securityWriteInput(service, account string, secret []byte) (args []string, stdin string, err error) {
	if service == "" || account == "" ||
		strings.ContainsAny(service, keychainBadQuoting) || strings.ContainsAny(account, keychainBadQuoting) {
		return nil, "", errKeychainSyntax
	}
	stdin = `add-generic-password -U -s "` + service + `" -a "` + account +
		`" -X "` + hex.EncodeToString(secret) + "\"\n"
	if len(stdin) > keychainMaxWriteLine {
		return nil, "", errKeychainTooLong
	}
	return []string{"-i"}, stdin, nil
}

func keychainWriteFits(configDir string, snap *oauthSnapshot) bool {
	secret, err := json.Marshal(snap.top)
	if err != nil {
		return false
	}
	_, _, err = securityWriteInput(KeychainServiceName(configDir), keychainAccount(), secret)
	return err == nil
}
