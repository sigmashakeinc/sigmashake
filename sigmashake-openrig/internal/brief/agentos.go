package brief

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
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"sigmashake-openrig/internal/clients"
	"sigmashake-openrig/internal/datadir"
	"sigmashake-openrig/internal/winhide"
)

const DefaultAgentOSBase = "http://127.0.0.1:7930"

const DefaultAgentOSRepo = "mono"

var RepoIDShape = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

const (
	agentOSBudget = 5 * time.Second
	mintBudget    = 1500 * time.Millisecond
	maxTerms      = 6
	minTermBytes  = 3
	maxTermBytes  = 128
	maxAnswer     = 256 << 10
)

var (
	tokenShape = regexp.MustCompile(`^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$`)
	termShape  = regexp.MustCompile(`[A-Za-z0-9_./-]+`)
	alnum      = regexp.MustCompile(`[A-Za-z0-9]`)
)

var queryStopWords = map[string]bool{
	"about": true, "after": true, "all": true, "also": true, "and": true, "any": true,
	"are": true, "but": true, "can": true, "could": true, "did": true, "does": true,
	"each": true, "every": true, "for": true, "from": true, "get": true, "had": true,
	"has": true, "have": true, "her": true, "here": true, "his": true, "how": true,
	"into": true, "its": true, "just": true, "make": true, "may": true, "more": true,
	"most": true, "must": true, "need": true, "not": true, "now": true, "our": true,
	"out": true, "over": true, "please": true, "should": true, "some": true, "such": true,
	"than": true, "that": true, "the": true, "their": true, "them": true, "then": true,
	"there": true, "these": true, "they": true, "this": true, "those": true, "through": true,
	"under": true, "very": true, "want": true, "was": true, "were": true, "what": true,
	"when": true, "where": true, "which": true, "while": true, "who": true, "why": true,
	"will": true, "with": true, "would": true, "you": true, "your": true, "via": true,
}

type AgentOS struct {
	Base string
	Repo string
	HTTP *http.Client
	Mint func(ctx context.Context) (string, error)
}

func NewAgentOS(base string) *AgentOS {
	return &AgentOS{Base: base, Repo: DefaultAgentOSRepo, HTTP: &http.Client{CheckRedirect: clients.NoRedirect}, Mint: MintToken}
}

var windowsSSGNames = []string{"ssg-go-console.exe", "ssg-go.exe"}

func ssgBinary(env func(string) string, goos string, stat func(string) (os.FileInfo, error), look func(string) (string, error)) string {
	if p := env("OPENRIG_SSG"); p != "" && filepath.IsAbs(p) {
		return p
	}
	if _, err := look("ssg"); err == nil {
		return "ssg"
	}
	if goos == "windows" {
		if dir, err := datadir.Dir(env); err == nil {
			for _, name := range windowsSSGNames {
				p := filepath.Join(dir, "bin", name)
				if info, err := stat(p); err == nil && !info.IsDir() {
					return p
				}
			}
		}
	}
	return "ssg"
}

func SSGCommand(env func(string) string) string {
	return ssgBinary(env, runtime.GOOS, os.Stat, exec.LookPath)
}

func MintToken(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, mintBudget)
	defer cancel()
	cmd := exec.CommandContext(ctx, ssgBinary(os.Getenv, runtime.GOOS, os.Stat, exec.LookPath), "agent-os", "token")
	winhide.Hide(cmd)
	cmd.Env = append(os.Environ(), "SSG_NO_UPDATE_CHECK=1")
	cmd.WaitDelay = 500 * time.Millisecond
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", errors.New("agent-os: token command failed")
	}
	tok := strings.TrimSpace(out.String())
	if len(tok) > 4096 || !tokenShape.MatchString(tok) {
		return "", errors.New("agent-os: token command gave no token")
	}
	return tok, nil
}

func QueryTerms(goal string) []string {
	var terms []string
	seen := map[string]bool{}
	for _, t := range termShape.FindAllString(strings.ToLower(goal), -1) {
		t = Truncate(t, maxTermBytes)
		if len(t) < minTermBytes || seen[t] || queryStopWords[t] || !alnum.MatchString(t) {
			continue
		}
		seen[t] = true
		if terms = append(terms, t); len(terms) == maxTerms {
			break
		}
	}
	return terms
}

type opAnswer struct {
	OK   bool            `json:"ok"`
	Code string          `json:"code"`
	Data json.RawMessage `json:"data"`
}

type opError struct{ code string }

func (e opError) Error() string { return "agent-os: " + e.code }

func (a *AgentOS) post(ctx context.Context, token string, body map[string]any) (json.RawMessage, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.Base+"/v1/operation", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.HTTP.Do(req)
	if err != nil {
		return nil, errors.New("agent-os: daemon is not reachable")
	}
	defer resp.Body.Close()
	var ans opAnswer
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAnswer)).Decode(&ans); err != nil {
		return nil, fmt.Errorf("agent-os: answer is not valid (HTTP %d)", resp.StatusCode)
	}
	if !ans.OK {
		return nil, opError{code: Truncate(Clean(ans.Code), 40)}
	}
	return ans.Data, nil
}

func (a *AgentOS) Context(ctx context.Context, goal string) string {
	terms := QueryTerms(goal)
	if a == nil || a.Mint == nil || len(terms) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, agentOSBudget)
	defer cancel()
	token, err := a.Mint(ctx)
	if err != nil {
		return ""
	}
	repo, ok := a.resolveRepo(ctx, token)
	if !ok {
		return ""
	}
	data, err := a.routeSearch(ctx, token, terms, repo)
	if err != nil {
		return ""
	}
	return formatRoutes(data)
}

func (a *AgentOS) resolveRepo(ctx context.Context, token string) (string, bool) {
	repo := a.Repo
	freshReq := map[string]any{"operation": "freshness", "deadlineMs": 1500}
	if repo != "" {
		freshReq["repo"] = repo
	}
	fresh, err := a.post(ctx, token, freshReq)
	if repo != "" && (err != nil || len(freshRepos(fresh)) == 0) {
		fresh, err = a.post(ctx, token, map[string]any{"operation": "freshness", "deadlineMs": 1500})
		repos := freshRepos(fresh)
		if err != nil || len(repos) != 1 || !RepoIDShape.MatchString(repos[0].RepoID) {
			return "", false
		}
		repo = repos[0].RepoID
	}
	if err != nil || stale(fresh) {
		return "", false
	}
	return repo, true
}

func (a *AgentOS) routeSearch(ctx context.Context, token string, terms []string, repo string) (json.RawMessage, error) {
	routeReq := map[string]any{"operation": "search-route", "query": strings.Join(terms, " "), "limit": 5, "deadlineMs": 2500}
	if repo != "" {
		routeReq["repo"] = repo
	}
	data, err := a.post(ctx, token, routeReq)
	var oe opError
	if errors.As(err, &oe) && oe.code == "E_ROUTE_NO_MATCHES" && len(terms) > 2 {
		routeReq["query"] = strings.Join(terms[:2], " ")
		data, err = a.post(ctx, token, routeReq)
	}
	return data, err
}

func formatRoutes(data json.RawMessage) string {
	var res struct {
		Matches []struct {
			SourceLocation string `json:"sourceLocation"`
			Kind           string `json:"kind"`
			Label          string `json:"label"`
		} `json:"matches"`
	}
	if json.Unmarshal(data, &res) != nil {
		return ""
	}
	var b strings.Builder
	for _, m := range res.Matches {
		fmt.Fprintf(&b, "- %s %s (%s)\n", Clean(m.Kind), Clean(m.Label), Clean(m.SourceLocation))
	}
	return Truncate(strings.TrimSpace(b.String()), MaxContextBytes)
}

type freshRepo struct {
	RepoID string `json:"repoId"`
	Stale  bool   `json:"stale"`
}

func freshRepos(data json.RawMessage) []freshRepo {
	var f struct {
		Repos []freshRepo `json:"repos"`
	}
	if json.Unmarshal(data, &f) != nil {
		return nil
	}
	return f.Repos
}

func stale(data json.RawMessage) bool {
	repos := freshRepos(data)
	if len(repos) == 0 {
		return true
	}
	for _, r := range repos {
		if r.Stale {
			return true
		}
	}
	return false
}
