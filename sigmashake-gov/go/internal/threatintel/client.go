package threatintel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const DigestMaxAge = 24 * time.Hour

var ErrNotConfigured = errors.New("threatintel: not configured: set a feed URL")

const cacheFileName = "threatintel-bloom.json"

type cacheEnvelope struct {
	BuiltAt time.Time   `json:"built_at"`
	Digest  BloomDigest `json:"digest"`
}

type RangeEntry struct {
	Hash       string   `json:"hash"`
	IocType    IocType  `json:"ioc_type"`
	IocClass   IocClass `json:"ioc_class"`
	FeedID     string   `json:"feed_id"`
	Confidence int      `json:"confidence"`
	Reputation int      `json:"reputation"`
	FirstSeen  string   `json:"first_seen"`
	LastSeen   string   `json:"last_seen"`
}

type RangeBucket struct {
	Hashes  []string     `json:"hashes"`
	Entries []RangeEntry `json:"entries"`
}

type ClientConfig struct {
	BaseURL    string
	AuthToken  string
	CacheDir   string
	MaxAge     time.Duration
	HTTPClient *http.Client
}

type Client struct {
	cfg    ClientConfig
	mu     sync.RWMutex
	digest *BloomDigest
}

func NewClient(cfg ClientConfig) *Client {
	if cfg.MaxAge == 0 {
		cfg.MaxAge = DigestMaxAge
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	c := &Client{cfg: cfg}
	_ = c.loadFromDisk()
	return c
}

func (c *Client) Match(raw string, t IocType) MatchResult {
	c.mu.RLock()
	d := c.digest
	c.mu.RUnlock()
	return Match(d, raw, t)
}

func (c *Client) CachedDigest() *BloomDigest {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.digest
}

func (c *Client) Refresh(ctx context.Context) error {
	if c.cfg.BaseURL == "" {
		return ErrNotConfigured
	}
	reqURL := c.cfg.BaseURL + "/v1/digest/bloom?type=all"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return fmt.Errorf("threatintel: Refresh: build request: %w", err)
	}
	if c.cfg.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.AuthToken)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("threatintel: Refresh: HTTP: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("threatintel: Refresh: unexpected status %d: %s", resp.StatusCode, body)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return fmt.Errorf("threatintel: Refresh: read body: %w", err)
	}

	digest, err := DeserializeBloom(raw)
	if err != nil {
		return fmt.Errorf("threatintel: Refresh: deserialize: %w", err)
	}

	if err := c.saveToDisk(digest); err != nil {
		c.mu.Lock()
		c.digest = digest
		c.mu.Unlock()
		return fmt.Errorf("threatintel: Refresh: save to disk (in-memory updated): %w", err)
	}

	c.mu.Lock()
	c.digest = digest
	c.mu.Unlock()
	return nil
}

func (c *Client) Confirm(ctx context.Context, valueHash string, t IocType) (*RangeEntry, error) {
	if len(valueHash) < 4 {
		return nil, fmt.Errorf("threatintel: Confirm: valueHash too short")
	}
	if c.cfg.BaseURL == "" {
		return nil, ErrNotConfigured
	}
	prefix := valueHash[:4]

	reqURL := c.cfg.BaseURL + "/v1/ioc/range?" + url.Values{
		"type": {string(t)},
		"p":    {prefix},
	}.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("threatintel: Confirm: build request: %w", err)
	}
	if c.cfg.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.AuthToken)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("threatintel: Confirm: HTTP: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("threatintel: Confirm: unexpected status %d: %s", resp.StatusCode, body)
	}

	var bucket RangeBucket
	if err := json.NewDecoder(resp.Body).Decode(&bucket); err != nil {
		return nil, fmt.Errorf("threatintel: Confirm: decode bucket: %w", err)
	}

	for i := range bucket.Entries {
		if bucket.Entries[i].Hash == valueHash {
			entry := bucket.Entries[i]
			return &entry, nil
		}
	}
	return nil, nil
}

func (c *Client) cacheDir() string {
	if c.cfg.CacheDir != "" {
		return c.cfg.CacheDir
	}
	return config.Dir()
}

func (c *Client) cacheFilePath() string {
	return filepath.Join(c.cacheDir(), cacheFileName)
}

func (c *Client) saveToDisk(d *BloomDigest) error {
	env := cacheEnvelope{
		BuiltAt: time.Now().UTC(),
		Digest:  *d,
	}
	data, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("marshal envelope: %w", err)
	}
	dir := c.cacheDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("mkdir cache dir %q: %w", dir, err)
	}
	path := c.cacheFilePath()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write tmp %q: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename %q -> %q: %w", tmp, path, err)
	}
	return nil
}

func (c *Client) loadFromDisk() error {
	path := c.cacheFilePath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("threatintel: loadFromDisk: read %q: %w", path, err)
	}

	var env cacheEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("threatintel: loadFromDisk: unmarshal: %w", err)
	}

	if time.Since(env.BuiltAt) > c.cfg.MaxAge {
		return fmt.Errorf("threatintel: loadFromDisk: digest stale (built_at=%s, maxAge=%s)",
			env.BuiltAt.Format(time.RFC3339), c.cfg.MaxAge)
	}

	if _, err := DeserializeBloom(mustMarshal(env.Digest)); err != nil {
		return fmt.Errorf("threatintel: loadFromDisk: invalid digest: %w", err)
	}

	c.mu.Lock()
	c.digest = &env.Digest
	c.mu.Unlock()
	return nil
}

func mustMarshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("threatintel: mustMarshal: %v", err))
	}
	return b
}
