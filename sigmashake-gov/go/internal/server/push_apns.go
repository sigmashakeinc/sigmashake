package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	apnsProductionURL = "https://api.push.apple.com"
	apnsSandboxURL    = "https://api.sandbox.push.apple.com"
	apnsJWTLifetime   = 50 * time.Minute
	apnsJWTMinRefresh = 20 * time.Minute
	apnsReplyMax      = 1 << 10
)

func apnsEndpoint(env string) string {
	if env == "development" {
		return apnsSandboxURL
	}
	return apnsProductionURL
}

type apnsConfig struct {
	KeyID, TeamID, Topic string
	Key                  *ecdsa.PrivateKey
	fingerprint          string
}

func apnsCheckKeyFile(keyPath string) error {
	st, err := os.Stat(keyPath)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("apns not configured: %s is missing", keyPath)
	}
	if err != nil {
		return fmt.Errorf("apns key: %w", err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("apns key %s has mode %v: it must be 0600", keyPath, st.Mode().Perm())
	}
	return nil
}

func apnsReadIDs(cfgPath string) (*apnsConfig, error) {
	raw, err := os.ReadFile(cfgPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("apns not configured: %s is missing", cfgPath)
	}
	if err != nil {
		return nil, fmt.Errorf("apns config: %w", err)
	}
	var cj struct {
		KeyID  string `json:"keyId"`
		TeamID string `json:"teamId"`
		Topic  string `json:"topic"`
	}
	if err := json.Unmarshal(raw, &cj); err != nil {
		return nil, fmt.Errorf("apns config.json is not valid JSON: %w", err)
	}
	c := &apnsConfig{KeyID: strings.TrimSpace(cj.KeyID), TeamID: strings.TrimSpace(cj.TeamID), Topic: strings.TrimSpace(cj.Topic)}
	if c.KeyID == "" || c.TeamID == "" || c.Topic == "" {
		return nil, errors.New("apns config.json needs keyId, teamId and topic")
	}
	return c, nil
}

func loadAPNSConfig(dir string) (*apnsConfig, error) {
	if dir == "" {
		return nil, errors.New("apns not configured: no data dir")
	}
	keyPath := filepath.Join(dir, "key.p8")
	if err := apnsCheckKeyFile(keyPath); err != nil {
		return nil, err
	}
	c, err := apnsReadIDs(filepath.Join(dir, "config.json"))
	if err != nil {
		return nil, err
	}
	rawKey, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("apns key: %w", err)
	}
	if c.Key, err = apnsParseKey(rawKey); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(rawKey)
	c.fingerprint = hex.EncodeToString(sum[:8])
	return c, nil
}

func apnsParseKey(pemBytes []byte) (*ecdsa.PrivateKey, error) {
	blk, _ := pem.Decode(pemBytes)
	if blk == nil {
		return nil, errors.New("apns key.p8 is not PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, errors.New("apns key.p8 is not a PKCS#8 key")
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, errors.New("apns key.p8 must be an EC P-256 key")
	}
	return ec, nil
}

type apnsOutcome int

const (
	apnsSent apnsOutcome = iota
	apnsDropToken
	apnsBadProviderToken
	apnsFailed
)

type apnsSender struct {
	client   *http.Client
	endpoint func(env string) string
	dir      func() string
	now      func() time.Time
	logf     func(format string, args ...any)

	mu      sync.Mutex
	jwt     string
	jwtAt   time.Time
	jwtFor  string
	lastLog string
	provLog string
}

func newAPNSSender(client *http.Client, endpoint func(string) string, dir func() string) *apnsSender {
	if endpoint == nil {
		endpoint = apnsEndpoint
	}
	return &apnsSender{client: client, endpoint: endpoint, dir: dir, now: time.Now, logf: log.Printf}
}

func pushAPNSDir() string {
	if testing.Testing() && os.Getenv("SIGMASHAKE_TEST_DIR") == "" && os.Getenv("SIGMASHAKE_HOME") == "" {
		return ""
	}
	return config.Path("apns")
}

func apnsTLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13}
}

func newProductionAPNSSender() *apnsSender {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		TLSClientConfig:       apnsTLSConfig(),
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	}
	return newAPNSSender(&http.Client{Transport: tr, Timeout: 15 * time.Second}, nil, pushAPNSDir)
}

func (a *apnsSender) config() (*apnsConfig, bool) {
	c, err := loadAPNSConfig(a.dir())
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		if msg := err.Error(); msg != a.lastLog {
			a.lastLog = msg
			a.logf("[push] disabled: %s", msg)
		}
		return nil, false
	}
	a.lastLog = ""
	return c, true
}

func (a *apnsSender) providerToken(c *apnsConfig) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	id := c.KeyID + "/" + c.TeamID + "/" + c.fingerprint
	now := a.now()
	if a.jwt != "" && a.jwtFor == id && now.Sub(a.jwtAt) < apnsJWTLifetime {
		return a.jwt, nil
	}
	tok, err := apnsSignJWT(c, now)
	if err != nil {
		return "", err
	}
	a.jwt, a.jwtAt, a.jwtFor = tok, now, id
	return tok, nil
}

func (a *apnsSender) providerRefused(reason string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if reason != a.provLog {
		a.provLog = reason
		a.logf("[push] provider token refused: %s (check the key id, the team id and the clock)", reason)
	}
	if a.now().Sub(a.jwtAt) >= apnsJWTMinRefresh {
		a.jwt = ""
	}
}

func (a *apnsSender) providerAccepted() {
	a.mu.Lock()
	a.provLog = ""
	a.mu.Unlock()
}

func apnsSignJWT(c *apnsConfig, now time.Time) (string, error) {
	hdr, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": c.KeyID})
	claims, _ := json.Marshal(map[string]any{"iss": c.TeamID, "iat": now.Unix()})
	enc := base64.RawURLEncoding
	signing := enc.EncodeToString(hdr) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	der, err := ecdsa.SignASN1(rand.Reader, c.Key, sum[:])
	if err != nil {
		return "", fmt.Errorf("apns sign: %w", err)
	}
	var rs struct{ R, S *big.Int }
	if _, err := asn1.Unmarshal(der, &rs); err != nil {
		return "", fmt.Errorf("apns sign: %w", err)
	}
	sig := make([]byte, 64)
	rs.R.FillBytes(sig[:32])
	rs.S.FillBytes(sig[32:])
	return signing + "." + enc.EncodeToString(sig), nil
}

func apnsClassify(status int, reason string) apnsOutcome {
	switch {
	case status == http.StatusOK:
		return apnsSent
	case status == http.StatusGone, status == http.StatusBadRequest && reason == "BadDeviceToken":
		return apnsDropToken
	case status == http.StatusForbidden && (reason == "ExpiredProviderToken" || reason == "InvalidProviderToken"):
		return apnsBadProviderToken
	}
	return apnsFailed
}

func (a *apnsSender) apnsRequest(ctx context.Context, c *apnsConfig, d pushDevice, collapseID string, body []byte) (*http.Request, error) {
	tok, err := a.providerToken(c)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint(d.Environment)+"/3/device/"+d.Token, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	h := req.Header
	h.Set("Authorization", "bearer "+tok)
	h.Set("Content-Type", "application/json")
	h.Set("apns-topic", c.Topic)
	h.Set("apns-push-type", "alert")
	h.Set("apns-priority", "10")
	h.Set("apns-collapse-id", collapseID)
	return req, nil
}

func (a *apnsSender) send(ctx context.Context, c *apnsConfig, d pushDevice, collapseID string, body []byte) apnsOutcome {
	req, err := a.apnsRequest(ctx, c, d, collapseID, body)
	if err != nil {
		a.logf("[push] %v", err)
		return apnsFailed
	}
	resp, err := a.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		a.logf("[push] send to ...%s failed: %v", pushTokenTail(d.Token), err)
		return apnsFailed
	}
	defer func() { _ = resp.Body.Close() }()
	var reply struct {
		Reason string `json:"reason"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, apnsReplyMax))
	_ = json.Unmarshal(raw, &reply)
	out := apnsClassify(resp.StatusCode, reply.Reason)
	switch out {
	case apnsSent:
		a.providerAccepted()
	case apnsBadProviderToken:
		a.providerRefused(reply.Reason)
	}
	if out == apnsFailed {
		a.logf("[push] send to ...%s refused: %d %s", pushTokenTail(d.Token), resp.StatusCode, reply.Reason)
	}
	return out
}

func pushTokenTail(tok string) string {
	if len(tok) <= 6 {
		return tok
	}
	return tok[len(tok)-6:]
}
