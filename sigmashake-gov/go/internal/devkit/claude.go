package devkit

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
)

const (
	marketplaceName = "sigmashake"
	pluginName      = "sigmashake-devkit"
)

func (k *kit) marketplaceDir() string { return filepath.Join(k.o.Root, "claude-marketplace") }

func (k *kit) pluginFiles(s MCPServer) (map[string][]byte, error) {
	owner := map[string]string{"name": "SigmaShake"}
	desc := "Playwright MCP server for the SigmaShake devkit"
	marketplace := map[string]any{
		"name":        marketplaceName,
		"description": "SigmaShake devkit plugins",
		"owner":       owner,
		"plugins": []any{map[string]any{
			"name":        pluginName,
			"source":      "./plugins/" + pluginName,
			"description": desc,
		}},
	}
	mcp := map[string]any{
		"mcpServers": map[string]any{
			s.Name: map[string]any{"command": s.Command, "args": s.Args},
		},
	}
	out := map[string][]byte{}
	keys := []string{
		filepath.Join(".claude-plugin", "marketplace.json"),
		filepath.Join("plugins", pluginName, ".mcp.json"),
	}
	for i, doc := range []any{marketplace, mcp} {
		b, err := marshalDoc(doc)
		if err != nil {
			return nil, err
		}
		out[keys[i]] = b
	}
	sum := sha256.Sum256(append(append([]byte{}, out[keys[0]]...), out[keys[1]]...))
	plugin, err := marshalDoc(map[string]any{
		"name":        pluginName,
		"version":     "0.0.0-" + hex.EncodeToString(sum[:6]),
		"description": desc,
		"author":      owner,
	})
	if err != nil {
		return nil, err
	}
	out[filepath.Join("plugins", pluginName, ".claude-plugin", "plugin.json")] = plugin
	return out, nil
}

func marshalDoc(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	return append(b, '\n'), err
}

func writeIfChanged(path string, data []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return allowrule.WriteFileAtomic(path, data, 0o644)
}

func (k *kit) detectPlugin(t Tool, st state) Detection {
	prev := st.Tools[t.ID]
	if prev.Status != StatusInstalled && prev.Status != StatusOK {
		return Detection{}
	}
	s, err := k.mcpServer()
	if err != nil {
		return Detection{}
	}
	files, err := k.pluginFiles(s)
	if err != nil {
		return Detection{}
	}
	dir := k.marketplaceDir()
	for rel, want := range files {
		got, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil || !bytes.Equal(got, want) {
			return Detection{}
		}
	}
	return Detection{Found: true, Usable: true, Source: sourceDevkit, Path: dir}
}

func (k *kit) installPlugin(ctx context.Context, t Tool) Result {
	s, err := k.mcpServer()
	if err != nil {
		return failed(err, npxNextStep(err))
	}
	files, err := k.pluginFiles(s)
	if err != nil {
		return failed(err, "")
	}
	dir := k.marketplaceDir()
	_, serr := os.Stat(dir)
	known := serr == nil
	for rel, data := range files {
		if err := writeIfChanged(filepath.Join(dir, rel), data); err != nil {
			return failed(err, "")
		}
	}
	claude, err := k.o.LookPath("claude")
	if err != nil {
		return Result{Status: StatusGuided, Path: dir, Note: "claude is not on PATH",
			NextStep: "claude plugin marketplace add " + quoteArg(dir) + "\n" + "claude " + strings.Join(pluginInstallArgs, " ")}
	}
	if args, err := k.registerPlugin(ctx, claude, dir, known); err != nil {
		var ce *marketplaceConflictError
		if errors.As(err, &ce) {
			return failed(err, ce.nextStep())
		}
		return failed(fmt.Errorf("claude %s failed: %w", strings.Join(args[:2], " "), err), claudeLine(args))
	}
	r := Result{Status: StatusInstalled, Source: sourceDevkit, Path: dir}
	if known {
		r.Note = "plugin refreshed: restart Claude Code to load it"
	}
	return r
}

func claudeLine(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = quoteArg(a)
	}
	return "claude " + strings.Join(q, " ")
}

var pluginInstallArgs = []string{"plugin", "install", pluginName + "@" + marketplaceName}

func (k *kit) registerPlugin(ctx context.Context, claude, dir string, known bool) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, k.o.Timeout)
	defer cancel()
	found, err := k.checkMarketplace(ctx, claude, dir)
	var ce *marketplaceConflictError
	if errors.As(err, &ce) {
		return nil, err
	}
	cmds := pluginCommands(dir, err == nil && found, known)
	for _, args := range cmds {
		out, err := k.o.Runner.Run(ctx, "", nil, claude, args...)
		if err == nil {
			continue
		}
		if args[1] == "marketplace" && args[2] == "add" {
			if verr := k.verifyMarketplace(ctx, claude, dir); verr != nil {
				return args, fmt.Errorf("%v: %s: %w", err, tail(out), verr)
			}
			continue
		}
		if !benignClaude(args, out) {
			return args, fmt.Errorf("%v: %s", err, tail(out))
		}
	}
	return nil, nil
}

func pluginCommands(dir string, listed, known bool) [][]string {
	var cmds [][]string
	if !listed {
		cmds = append(cmds, []string{"plugin", "marketplace", "add", dir})
	}
	cmds = append(cmds, pluginInstallArgs)
	if known {
		cmds = append(cmds,
			[]string{"plugin", "marketplace", "update", marketplaceName},
			[]string{"plugin", "update", pluginName + "@" + marketplaceName})
	}
	return cmds
}

func benignClaude(args []string, out []byte) bool {
	s := strings.ToLower(string(out))
	switch {
	case len(args) > 1 && args[1] == "install":
		return strings.Contains(s, `plugin "`+pluginName+"@"+marketplaceName+`" is already installed`)
	case len(args) > 1 && args[1] == "update":
		return strings.Contains(s, "is already at the latest version")
	}
	return false
}

type marketplaceConflictError struct{ source string }

func (e *marketplaceConflictError) Error() string {
	return "marketplace " + marketplaceName + " exists with another source: " + e.source
}

func (e *marketplaceConflictError) nextStep() string {
	return "claude plugin marketplace remove " + marketplaceName + "\n" + installStep(IDClaudePlugin)
}

func (k *kit) verifyMarketplace(ctx context.Context, claude, dir string) error {
	found, err := k.checkMarketplace(ctx, claude, dir)
	if err == nil && !found {
		return errors.New("marketplace " + marketplaceName + " is not listed")
	}
	return err
}

func (k *kit) checkMarketplace(ctx context.Context, claude, dir string) (bool, error) {
	out, err := k.o.Runner.Run(ctx, "", nil, claude, "plugin", "marketplace", "list", "--json")
	if err != nil {
		return false, fmt.Errorf("marketplace list failed: %w", err)
	}
	var list []struct {
		Name         string `json:"name"`
		Source       string `json:"source"`
		Path         string `json:"path"`
		InstallPlace string `json:"installLocation"`
		Repo         string `json:"repo"`
		URL          string `json:"url"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return false, fmt.Errorf("marketplace list is not JSON: %w", err)
	}
	for _, m := range list {
		if m.Name != marketplaceName {
			continue
		}
		if m.Source == "directory" && (sameDir(m.Path, dir) || sameDir(m.InstallPlace, dir)) {
			return true, nil
		}
		return true, &marketplaceConflictError{source: m.Source + " " + cmp.Or(m.Path, m.Repo, m.URL)}
	}
	return false, nil
}

func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if samePath(a, b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && samePath(ra, rb)
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	return a == b || (runtime.GOOS == "windows" && strings.EqualFold(a, b))
}

func (k *kit) guided(t Tool) Result {
	return Result{ID: t.ID, Name: t.Name, Status: StatusGuided,
		NextStep: "Install the extension from " + chromeExtensionURL + " (extension id " + chromeExtensionID +
			"), then run `claude --chrome`, or run `/chrome` in Claude Code and select \"Enabled by default\"."}
}
