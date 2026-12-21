package clients

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultMailboxBase = "http://127.0.0.1:7944"
	DefaultBoardBase   = "http://127.0.0.1:7934"
	callTimeout        = 5 * time.Second
	maxBody            = 4 << 20
)

func NoRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

type Mailbox struct {
	Base  string
	HTTP  *http.Client
	KeyFn func() (string, error)
	Now   func() time.Time
	Nonce func() (string, error)
}

func NewMailbox(base string, env func(string) string, home string) *Mailbox {
	return &Mailbox{
		Base:  base,
		HTTP:  &http.Client{Timeout: callTimeout, CheckRedirect: NoRedirect},
		KeyFn: keySource(env, home),
		Now:   time.Now,
	}
}

func keySource(env func(string) string, home string) func() (string, error) {
	return func() (string, error) {
		if k := env("MAILBOX_HMAC_KEY"); k != "" {
			return k, nil
		}
		dir := env("MAILBOX_DIR")
		if dir == "" {
			if home == "" {
				return "", errors.New("mailbox: no HMAC key (home directory unknown; set MAILBOX_HMAC_KEY or MAILBOX_DIR)")
			}
			dir = filepath.Join(home, ".sigmashake", "mailbox")
		}
		raw, err := os.ReadFile(filepath.Join(dir, "hmac.key"))
		if err != nil {
			return "", errors.New("mailbox: no HMAC key (set MAILBOX_HMAC_KEY or create hmac.key)")
		}
		if k := strings.TrimSpace(string(raw)); k != "" {
			return k, nil
		}
		return "", errors.New("mailbox: hmac.key is empty")
	}
}

func newNonce() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", errors.New("mailbox: no random nonce available")
	}
	return hex.EncodeToString(b[:]), nil
}

func signV1(key, ts, method, path string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(ts + "." + method + "." + path + "."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func signV2(key, ts, nonce, method, path string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("v2." + ts + "." + nonce + "." + method + "." + path + "."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func (m *Mailbox) call(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	var rd io.Reader
	hdr := http.Header{}
	if method == http.MethodPost {
		key, err := m.KeyFn()
		if err != nil {
			return 0, nil, err
		}
		nonceFn := m.Nonce
		if nonceFn == nil {
			nonceFn = newNonce
		}
		nonce, err := nonceFn()
		if err != nil {
			return 0, nil, err
		}
		ts := strconv.FormatInt(m.Now().Unix(), 10)
		hdr.Set("X-Mailbox-Ts", ts)
		hdr.Set("X-Mailbox-Nonce", nonce)
		hdr.Set("X-Mailbox-Signature-V2", signV2(key, ts, nonce, method, path, body))
		hdr.Set("X-Mailbox-Sig", signV1(key, ts, method, path, body))
		hdr.Set("Content-Type", "application/json")
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, m.Base+path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header = hdr
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("mailbox: %w", err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	return resp.StatusCode, out, err
}

func (m *Mailbox) Host(ctx context.Context) (string, error) {
	status, raw, err := m.call(ctx, http.MethodGet, "/health", nil)
	if err != nil {
		return "", err
	}
	var h struct {
		OK   bool   `json:"ok"`
		Host string `json:"host"`
	}
	if status != http.StatusOK || json.Unmarshal(raw, &h) != nil || !h.OK || h.Host == "" {
		return "", fmt.Errorf("mailbox: health check failed (HTTP %d)", status)
	}
	return h.Host, nil
}

func (m *Mailbox) Op(ctx context.Context, kind, op string, req map[string]any) (map[string]any, int, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, 0, err
	}
	status, raw, err := m.call(ctx, http.MethodPost, "/api/"+kind+"/"+op, body)
	if err != nil {
		return nil, 0, err
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return nil, status, fmt.Errorf("mailbox: answer is not JSON (HTTP %d)", status)
	}
	return out, status, nil
}

var ErrRecipientDead = errors.New("mailbox: recipient session is dead")

func StatusError(status int, out map[string]any) error {
	switch status {
	case http.StatusUnauthorized:
		return fmt.Errorf("mailbox: refused the signature (HTTP 401): check the HMAC key and the clock")
	case http.StatusUpgradeRequired:
		return fmt.Errorf("mailbox: requires the v2 signature (HTTP 426): the request had no valid v2 headers")
	case http.StatusServiceUnavailable:
		return fmt.Errorf("mailbox: temporarily unavailable (HTTP 503): try again")
	}
	return fmt.Errorf("mailbox: send failed: %v", out["error"])
}

func (m *Mailbox) Send(ctx context.Context, from, to, subject, body string) error {
	out, status, err := m.Op(ctx, "msg", "send", map[string]any{"from": from, "to": to, "subject": subject, "body": body})
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return StatusError(status, out)
	}
	if out["status"] == "recipient_dead" {
		return ErrRecipientDead
	}
	return nil
}
