package toolchain

import "fmt"

const GraphifyPin = "0.8.35"

const GoMinVersion = "1.26"

const (
	kindGoCLI    = "go-cli"
	kindCFWorker = "cf-worker"
)

type Service struct {
	Args []string
	Port int
	Path string
}

func (s Service) URL() string {
	return fmt.Sprintf("http://127.0.0.1:%d%s", s.Port, s.Path)
}

type Tool struct {
	ID          string
	Bin         string
	Min         string
	VersionArgs []string
	Cond        string
	Needs       []string
	Service     *Service
}

func Tools() []Tool {
	return []Tool{
		{ID: "git", Bin: "git", VersionArgs: []string{"--version"}},
		{ID: "bun", Bin: "bun", Min: "1.3.11", VersionArgs: []string{"--version"}},
		{ID: "ssg", Bin: "ssg", VersionArgs: []string{"--version"}},
		{ID: "go", Bin: "go", Min: GoMinVersion, VersionArgs: []string{"version"}, Cond: kindGoCLI},
		{ID: "node", Bin: "node", Min: "22", VersionArgs: []string{"--version"}, Cond: kindCFWorker},
		{ID: "uv", Bin: "uv", VersionArgs: []string{"--version"}},
		{ID: "graphify", Bin: "graphify", Needs: []string{"uv"}},
		{ID: "stk", Bin: "stk", VersionArgs: []string{"--version"}},
		{ID: "headroom", Bin: "headroom", VersionArgs: []string{"--version"}},
		{ID: "tokens", Bin: "tokens", Service: &Service{Args: []string{"serve"}, Port: 7913, Path: "/healthz"}},
		{ID: "agent-os", Bin: "agent-os", Needs: []string{"bun"}, Service: &Service{Args: []string{"daemon"}, Port: 7930, Path: "/health"}},
		{ID: "wt", Bin: "wt", VersionArgs: []string{"--version"}},
		{ID: "messageboard", Bin: "messageboard", Needs: []string{"bun"}, Service: &Service{Args: []string{"serve"}, Port: 7934, Path: "/health"}},
		{ID: "mailbox", Bin: "mailbox", Needs: []string{"bun"}, Service: &Service{Args: []string{"serve"}, Port: 7944, Path: "/health"}},
	}
}

func requiredFor(t Tool, m *Manifest) bool {
	if t.Cond == "" {
		return true
	}
	return m != nil && m.HasKind(t.Cond)
}
