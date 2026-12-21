package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	pitstopStreamURL     = "http://127.0.0.1:7915/api/stream"
	pitstopStreamTimeout = 500 * time.Millisecond
	pitstopStreamTTL     = 4 * time.Second
	pitstopStreamMaxBody = 64 << 10
)

func (r *Router) registerStreamState() {
	r.mux.HandleFunc("GET /api/json/stream-state", r.handleStreamState)
}

type streamStateFetcher func(ctx context.Context) *bool

type streamStateCache struct {
	mu    sync.Mutex
	at    time.Time
	have  bool
	val   *bool
	now   func() time.Time
	fetch streamStateFetcher
}

func (c *streamStateCache) get() *bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.have && now.Sub(c.at) >= 0 && now.Sub(c.at) < pitstopStreamTTL {
		return c.val
	}
	ctx, cancel := context.WithTimeout(context.Background(), pitstopStreamTimeout)
	defer cancel()
	c.val = c.fetch(ctx)
	c.at = c.now()
	c.have = true
	return c.val
}

var pitstopStreamCache = &streamStateCache{
	now:   time.Now,
	fetch: fetchPitstopStreaming,
}

var pitstopHTTPClient = &http.Client{
	Timeout: pitstopStreamTimeout,
	Transport: &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func fetchPitstopStreaming(ctx context.Context) *bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pitstopStreamURL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/json")
	resp, err := pitstopHTTPClient.Do(req)
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, pitstopStreamMaxBody+1))
	if err != nil || len(body) > pitstopStreamMaxBody {
		return nil
	}
	return parseStreamingField(body)
}

func parseStreamingField(body []byte) *bool {
	var v struct {
		Streaming *bool `json:"streaming"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return nil
	}
	return v.Streaming
}

func (r *Router) handleStreamState(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"streaming": pitstopStreamCache.get(),
	})
}
