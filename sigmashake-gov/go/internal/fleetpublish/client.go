package fleetpublish

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type AgentHTTP interface {
	GetJSON(ctx context.Context, path, etag string) (status int, body []byte, etag2 string, err error)
	PostJSON(ctx context.Context, path string, body any) (int, []byte, error)
}

const (
	clientTimeout    = 30 * time.Second
	maxResponseBytes = 1 << 20
	maxRequestBytes  = 5 << 20
)

type agentClient struct {
	base    string
	baseErr error
	jwtPath string
	http    *http.Client
}

func NewAgentClient(baseURL, jwtPath string) AgentHTTP {
	c := &agentClient{jwtPath: jwtPath}
	c.http = &http.Client{
		Timeout:       clientTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	switch {
	case err != nil || u.Hostname() == "":
		c.baseErr = errors.New("fleet url is not a valid URL")
	case u.Scheme == "https":
	case u.Scheme == "http" && isLoopback(u.Hostname()):
	default:
		c.baseErr = errors.New("fleet url must use https (http is allowed only for 127.0.0.1, ::1 and localhost)")
	}
	c.base = strings.TrimRight(baseURL, "/")
	return c
}

func isLoopback(host string) bool {
	return host == "127.0.0.1" || host == "::1" || host == "localhost"
}

func (c *agentClient) jwt() (string, error) {
	raw, err := os.ReadFile(c.jwtPath)
	if err != nil {
		return "", errors.New("agent.jwt is missing: this host is not enrolled")
	}
	tok := strings.TrimSpace(string(raw))
	if tok == "" || strings.ContainsAny(tok, "\r\n ") {
		return "", errors.New("agent.jwt is not valid")
	}
	return tok, nil
}

func validRequestPath(path string) bool {
	return strings.HasPrefix(path, "/") && !strings.Contains(path, "://") && !strings.ContainsAny(path, "\r\n")
}

func (c *agentClient) buildRequest(ctx context.Context, method, path, etag string, body []byte, tok string) (*http.Request, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rdr)
	if err != nil {
		return nil, errors.New("request could not be built")
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ssg-fleet-publisher")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	return req, nil
}

func (c *agentClient) do(ctx context.Context, method, path, etag string, body []byte) (int, []byte, string, error) {
	if c.baseErr != nil {
		return 0, nil, "", c.baseErr
	}
	if !validRequestPath(path) {
		return 0, nil, "", errors.New("request path is not valid")
	}
	tok, err := c.jwt()
	if err != nil {
		return 0, nil, "", err
	}
	req, err := c.buildRequest(ctx, method, path, etag, body, tok)
	if err != nil {
		return 0, nil, "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, nil, "", fmt.Errorf("fleet request failed: %w", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	return resp.StatusCode, out, resp.Header.Get("ETag"), nil
}

func (c *agentClient) GetJSON(ctx context.Context, path, etag string) (int, []byte, string, error) {
	return c.do(ctx, http.MethodGet, path, etag, nil)
}

func (c *agentClient) PostJSON(ctx context.Context, path string, body any) (int, []byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, nil, errors.New("request body could not be encoded")
	}
	if len(raw) > maxRequestBytes {
		return 0, nil, errors.New("request body exceeds the 5 MiB limit")
	}
	status, out, _, err := c.do(ctx, http.MethodPost, path, "", raw)
	return status, out, err
}
