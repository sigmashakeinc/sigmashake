package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"sigmashake-openrig/internal/winhide"
)

const DefaultMeshBase = "http://127.0.0.1:7929"

type Runner struct {
	Name     string   `json:"name"`
	Platform string   `json:"platform"`
	Status   string   `json:"status"`
	Caps     []string `json:"caps"`
}

func (r Runner) OSCap() string {
	for _, c := range r.Caps {
		if strings.HasPrefix(c, "os:") {
			return c
		}
	}
	return ""
}

func (r Runner) Dispatchable() bool { return r.Status == "ready" || r.Status == "online" }

type MeshTask struct {
	ID        string `json:"id"`
	Repo      string `json:"repo"`
	Prompt    string `json:"prompt"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"createdAt"`
	Source    string `json:"source"`
	DedupKey  string `json:"dedupKey,omitempty"`
}

type DispatchRequest struct {
	Repo       string   `json:"repo"`
	Prompt     string   `json:"prompt"`
	Requires   []string `json:"requires"`
	SHA        string   `json:"sha,omitempty"`
	GovProfile string   `json:"govProfile"`
	DedupKey   string   `json:"dedupKey"`
}

type Outcome struct {
	HTTP   int
	Status string `json:"status"`
	TaskID string `json:"taskId"`
	Reason string `json:"reason"`
	Error  string `json:"error"`
	Result struct {
		Status  string `json:"status"`
		Summary string `json:"summary"`
	} `json:"result"`
}

type Mesh struct {
	Base      string
	TokenFile string
	HTTP      *http.Client
}

func NewMesh(base, tokenFile string) *Mesh {
	return &Mesh{Base: base, TokenFile: tokenFile, HTTP: &http.Client{CheckRedirect: NoRedirect}}
}

func (m *Mesh) call(ctx context.Context, method, path string, body []byte, auth bool) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, m.Base+path, rd)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		raw, err := os.ReadFile(m.TokenFile)
		tok := strings.TrimSpace(string(raw))
		if err != nil || tok == "" {
			return 0, nil, errors.New("mesh: planner token is not readable")
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("mesh: %w", err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	return resp.StatusCode, out, err
}

func (m *Mesh) get(ctx context.Context, path string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	status, raw, err := m.call(ctx, http.MethodGet, path, nil, false)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("mesh: %s failed (HTTP %d)", path, status)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("mesh: %s answer is not valid", path)
	}
	return nil
}

func (m *Mesh) Health(ctx context.Context) (map[string]any, error) {
	var h map[string]any
	return h, m.get(ctx, "/health", &h)
}

func (m *Mesh) Runners(ctx context.Context) ([]Runner, error) {
	var out struct {
		Runners []Runner `json:"runners"`
	}
	return out.Runners, m.get(ctx, "/runners", &out)
}

func (m *Mesh) Tasks(ctx context.Context) ([]MeshTask, error) {
	var out struct {
		Tasks []MeshTask `json:"tasks"`
	}
	if err := m.get(ctx, "/tasks?limit=200", &out); err != nil {
		return nil, err
	}
	mesh := out.Tasks[:0]
	for _, t := range out.Tasks {
		if t.Source == "mesh" {
			mesh = append(mesh, t)
		}
	}
	return mesh, nil
}

func (m *Mesh) Dispatch(ctx context.Context, d DispatchRequest) (Outcome, error) {
	body, err := json.Marshal(d)
	if err != nil {
		return Outcome{}, err
	}
	status, raw, err := m.call(ctx, http.MethodPost, "/dispatch", body, true)
	if err != nil {
		return Outcome{}, err
	}
	var o Outcome
	if err := json.Unmarshal(raw, &o); err != nil {
		return Outcome{}, fmt.Errorf("mesh: dispatch answer is not valid (HTTP %d)", status)
	}
	o.HTTP = status
	return o, nil
}

func GitHead(ctx context.Context, dir string) string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "HEAD")
	winhide.Hide(cmd)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	sha := strings.TrimSpace(string(out))
	if err != nil || len(sha) != 40 {
		return ""
	}
	return sha
}

func OnOrigin(ctx context.Context, dir, sha string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "for-each-ref", "--count=1", "--contains", sha, "--format=%(refname)", "refs/remotes/origin")
	winhide.Hide(cmd)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("git could not look up the commit in origin: %w", err)
	}
	return strings.TrimSpace(string(out)) != "", nil
}
