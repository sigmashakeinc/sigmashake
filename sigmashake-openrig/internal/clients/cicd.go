package clients

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

const DefaultCICDBase = "http://127.0.0.1:7917"

type CICD struct {
	Base string
	HTTP *http.Client
}

func NewCICD(base string) *CICD {
	return &CICD{Base: base, HTTP: &http.Client{Timeout: callTimeout, CheckRedirect: NoRedirect}}
}

func (c *CICD) State(ctx context.Context) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/api/state", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cicd: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	var out map[string]any
	if (resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusServiceUnavailable) || json.Unmarshal(raw, &out) != nil {
		return nil, fmt.Errorf("cicd: state is not available (HTTP %d)", resp.StatusCode)
	}
	return out, nil
}
