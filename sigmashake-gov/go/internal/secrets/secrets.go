package secrets

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const DefaultCacheTTL = 300 * time.Second

const (
	tokenRelPrimary  = ".sigmashake/keys/vault-admin-token"
	tokenRelFallback = ".sigmashake/vault-admin-token"
)

var ErrNoValue = errors.New("secrets: vault response had no string value")

var ErrNoVaultToken = errors.New("secrets: no vault admin token file")

var ErrVaultNotConfigured = errors.New("secrets: vault not configured: set SIGMASHAKE_VAULT_URL")

const vaultTimeout = 5 * time.Second

type cacheEntry struct {
	value     string
	expiresAt time.Time
}

type Resolver struct {
	ttl    time.Duration
	client *http.Client

	mu    sync.Mutex
	cache map[string]cacheEntry

	now     func() time.Time
	homeDir func() string
}

func New() *Resolver {
	return &Resolver{
		ttl:     DefaultCacheTTL,
		client:  &http.Client{Timeout: vaultTimeout},
		cache:   make(map[string]cacheEntry),
		now:     time.Now,
		homeDir: homeFromEnv,
	}
}

func (r *Resolver) WithTTL(ttl time.Duration) *Resolver {
	r.ttl = ttl
	return r
}

func (r *Resolver) Resolve(name string) (string, error) {
	if v, ok := r.cacheGet(name); ok {
		return v, nil
	}
	if v := os.Getenv(name); v != "" {
		r.cachePut(name, v)
		return v, nil
	}
	v, err := r.resolveFromVault(name)
	if err != nil {
		return "", err
	}
	r.cachePut(name, v)
	return v, nil
}

func (r *Resolver) ResetCache() {
	r.mu.Lock()
	r.cache = make(map[string]cacheEntry)
	r.mu.Unlock()
}

func (r *Resolver) cacheGet(name string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.cache[name]
	if !ok {
		return "", false
	}
	if r.now().After(e.expiresAt) {
		delete(r.cache, name)
		return "", false
	}
	return e.value, true
}

func (r *Resolver) cachePut(name, value string) {
	r.mu.Lock()
	r.cache[name] = cacheEntry{value: value, expiresAt: r.now().Add(r.ttl)}
	r.mu.Unlock()
}

func (r *Resolver) resolveFromVault(name string) (string, error) {
	base := vaultBaseURL()
	if base == "" {
		return "", ErrVaultNotConfigured
	}
	token, err := r.readVaultToken()
	if err != nil {
		return "", err
	}
	url := base + "/v1/secrets/" + name
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := r.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("secrets: vault request for %q failed: %w", name, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<14))
		return "", fmt.Errorf("secrets: vault returned HTTP %d for %q", resp.StatusCode, name)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("secrets: reading vault body for %q: %w", name, err)
	}
	var decoded struct {
		Value *string `json:"value"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return "", fmt.Errorf("secrets: decoding vault body for %q: %w", name, err)
	}
	if decoded.Value == nil || *decoded.Value == "" {
		return "", ErrNoValue
	}
	return *decoded.Value, nil
}

func (r *Resolver) readVaultToken() (string, error) {
	home := r.homeDir()
	for _, rel := range []string{tokenRelPrimary, tokenRelFallback} {
		data, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		tok := strings.TrimSpace(string(data))
		if tok != "" {
			return tok, nil
		}
	}
	return "", ErrNoVaultToken
}

func vaultBaseURL() string {
	if b := os.Getenv("SIGMASHAKE_VAULT_URL"); b != "" {
		return strings.TrimRight(b, "/")
	}
	return ""
}

func homeFromEnv() string {
	if d := os.Getenv("SIGMASHAKE_TEST_DIR"); d != "" {
		return d
	}
	if d := os.Getenv("HOME"); d != "" {
		return d
	}
	if d := os.Getenv("USERPROFILE"); d != "" {
		return d
	}
	d, _ := os.UserHomeDir()
	return d
}

var (
	defaultOnce     sync.Once
	defaultResolver *Resolver
)

func shared() *Resolver {
	defaultOnce.Do(func() { defaultResolver = New() })
	return defaultResolver
}

func Resolve(name string) (string, error) { return shared().Resolve(name) }

func ResetCache() { shared().ResetCache() }
