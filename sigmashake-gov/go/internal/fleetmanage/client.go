package fleetmanage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	DefaultTimeout       = 20 * time.Second
	DefaultMaxBody int64 = 8 << 20
	agentAPIPrefix       = "/api/v1/agents/"
)

var ErrBodyTooLarge = errors.New("fleetmanage: response body is too large")

type Client struct {
	BaseURL func() string
	JWT     func() string
	Timeout time.Duration
	MaxBody int64
}

func NewClient(baseURL, jwt func() string) *Client {
	return &Client{BaseURL: baseURL, JWT: jwt}
}

func endpointPathOK(path string) bool {
	if !strings.HasPrefix(path, agentAPIPrefix) || strings.ContainsAny(path, "\r\n \\") {
		return false
	}
	return !strings.Contains(path, "..") && !strings.Contains(path, "//")
}

func endpointSchemeErr(u *url.URL) error {
	host := u.Hostname()
	switch {
	case host == "":
		return errors.New("fleetmanage: the fleet URL has no host")
	case u.Scheme == "https":
	case u.Scheme == "http" && (host == "127.0.0.1" || host == "::1" || host == "localhost"):
	default:
		return errors.New("fleetmanage: the fleet URL must use https (http is allowed only for 127.0.0.1, ::1 and localhost)")
	}
	return nil
}

func (c *Client) endpoint(path string) (string, error) {
	if c == nil || c.BaseURL == nil {
		return "", errors.New("fleetmanage: client has no base URL")
	}
	if !endpointPathOK(path) {
		return "", errors.New("fleetmanage: path is not an agent API path")
	}
	base := strings.TrimRight(c.BaseURL(), "/")
	u, err := url.Parse(base)
	if err != nil {
		return "", errors.New("fleetmanage: the fleet URL is not a valid URL")
	}
	if err := endpointSchemeErr(u); err != nil {
		return "", err
	}
	return base + path, nil
}

func (c *Client) httpClient() *http.Client {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	hc := config.HTTPClient(timeout)
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return hc
}

func (c *Client) limit() int64 {
	if c.MaxBody > 0 {
		return c.MaxBody
	}
	return DefaultMaxBody
}

func (c *Client) do(ctx context.Context, method, path string, body []byte, etag string) (int, []byte, http.Header, error) {
	endpoint, err := c.endpoint(path)
	if err != nil {
		return 0, nil, nil, err
	}
	jwt := c.doJWT()
	if jwt == "" {
		return 0, nil, nil, errors.New("fleetmanage: agent is not enrolled")
	}
	req, err := doRequest(ctx, method, endpoint, body, etag, jwt)
	if err != nil {
		return 0, nil, nil, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("fleetmanage: request failed: %w", scrubURLError(err))
	}
	defer resp.Body.Close()
	max := c.limit()
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return 0, nil, nil, errors.New("fleetmanage: cannot read the response")
	}
	if int64(len(data)) > max {
		return 0, nil, nil, ErrBodyTooLarge
	}
	return resp.StatusCode, data, resp.Header, nil
}

func (c *Client) doJWT() string {
	if c.JWT == nil {
		return ""
	}
	return c.JWT()
}

func doRequest(ctx context.Context, method, endpoint string, body []byte, etag, jwt string) (*http.Request, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, rdr)
	if err != nil {
		return nil, errors.New("fleetmanage: cannot build the request")
	}
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ssg-daemon")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	return req, nil
}

func scrubURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err
	}
	return err
}

func (c *Client) GetJSON(ctx context.Context, path, etag string) (status int, body []byte, etag2 string, err error) {
	status, body, hdr, err := c.GetJSONHeader(ctx, path, etag)
	if err != nil {
		return 0, nil, "", err
	}
	return status, body, hdr.Get("ETag"), nil
}

func (c *Client) GetJSONHeader(ctx context.Context, path, etag string) (int, []byte, http.Header, error) {
	return c.do(ctx, http.MethodGet, path, nil, etag)
}

func (c *Client) PostJSON(ctx context.Context, path string, v any) (int, []byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return 0, nil, errors.New("fleetmanage: cannot encode the request body")
	}
	status, body, _, err := c.do(ctx, http.MethodPost, path, raw, "")
	return status, body, err
}
