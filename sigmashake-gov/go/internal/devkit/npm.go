package devkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	npmPkgRe = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*$`)
	semverRe = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	binNameR = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

type nodeEnv struct {
	node    string
	npm     []string
	pathDir string
}

func (k *kit) resolveNode(ctx context.Context) (nodeEnv, error) {
	node, npmCli, _ := k.nodePaths()
	if fileExists(node) && fileExists(npmCli) {
		return nodeEnv{node: node, npm: []string{node, npmCli}, pathDir: filepath.Dir(node)}, nil
	}
	min := "22.0.0"
	if t, ok := k.tool(IDNode); ok && t.MinVersion != "" {
		min = t.MinVersion
	}
	np, ok := k.lookBin("node")
	if !ok {
		return nodeEnv{}, errors.New("node is missing: install Node.js " + min + " or later")
	}
	if v, err := k.runVersion(ctx, np, "--version"); err != nil || !atLeast(v, min) {
		return nodeEnv{}, fmt.Errorf("node on PATH is older than %s", min)
	}
	npm, err := k.o.LookPath("npm")
	if err != nil {
		return nodeEnv{}, errors.New("npm is missing from PATH")
	}
	if np, err = filepath.Abs(np); err != nil {
		return nodeEnv{}, err
	}
	return nodeEnv{node: np, npm: []string{npm}, pathDir: filepath.Dir(np)}, nil
}

func (n nodeEnv) env() []string {
	return []string{"PATH=" + n.pathDir + string(os.PathListSeparator) + os.Getenv("PATH")}
}

func (k *kit) pkgBins(pkg string) (map[string]string, error) {
	dir := filepath.Join(k.o.Root, "npm", "node_modules", filepath.FromSlash(pkg))
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, err
	}
	var p struct {
		Bin json.RawMessage `json:"bin"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	raw := map[string]string{}
	var one string
	if json.Unmarshal(p.Bin, &one) == nil && one != "" {
		raw[pkg[strings.LastIndex(pkg, "/")+1:]] = one
	} else if err := json.Unmarshal(p.Bin, &raw); err != nil {
		return nil, fmt.Errorf("package %s has no bin", pkg)
	}
	out := map[string]string{}
	for name, rel := range raw {
		loc := filepath.FromSlash(rel)
		if !binNameR.MatchString(name) || !filepath.IsLocal(loc) {
			return nil, fmt.Errorf("package %s has an unsafe bin %q", pkg, name)
		}
		script := filepath.Join(dir, loc)
		if !fileExists(script) {
			return nil, fmt.Errorf("package %s lacks its bin file %q", pkg, rel)
		}
		out[name] = script
	}
	return out, nil
}

func (k *kit) installNPM(ctx context.Context, t Tool) Result {
	if !npmPkgRe.MatchString(t.Pkg) || !semverRe.MatchString(t.Version) {
		return failed(errUnsafeName(t.Pkg, t.Version), "")
	}
	ne, err := k.resolveNode(ctx)
	if err != nil {
		return failed(err, NextStepInstall)
	}
	prefix := filepath.Join(k.o.Root, "npm")
	if err := os.MkdirAll(prefix, 0o755); err != nil {
		return failed(err, "")
	}
	args := append(append([]string{}, ne.npm[1:]...), "install", "--prefix", prefix,
		"--no-fund", "--no-audit", "--save-exact", t.Pkg+"@"+t.Version)
	cctx, cancel := context.WithTimeout(ctx, k.o.Timeout)
	defer cancel()
	k.say("npm install %s@%s", t.Pkg, t.Version)
	out, err := k.o.Runner.Run(cctx, prefix, ne.env(), ne.npm[0], args...)
	if err != nil {
		return failed(fmt.Errorf("npm install failed: %v: %s", err, tail(out)), "npm install --prefix "+quoteArg(prefix)+" --save-exact "+t.Pkg+"@"+t.Version)
	}
	bins, err := k.pkgBins(t.Pkg)
	if err != nil {
		return failed(err, "")
	}
	if err := k.writeBinShims(ne.node, bins); err != nil {
		return failed(err, "")
	}
	v, err := k.npmPkgVersion(t.Pkg)
	if err != nil {
		return failed(err, "")
	}
	return Result{Status: StatusInstalled, Source: sourceDevkit, Version: v, Path: k.managedPath(t)}
}

func (k *kit) writeBinShims(node string, bins map[string]string) error {
	names := make([]string, 0, len(bins))
	for name := range bins {
		names = append(names, name)
	}
	if err := k.guardShims(names...); err != nil {
		return err
	}
	for name, script := range bins {
		if err := k.writeShim(name, node, script); err != nil {
			return err
		}
	}
	return nil
}

func errUnsafeName(pkg, ver string) error {
	return fmt.Errorf("devkit: refusing package %q version %q", pkg, ver)
}

func (k *kit) installChromium(ctx context.Context, t Tool) Result {
	manual := "npx playwright@" + t.Version + " install chromium"
	ne, err := k.resolveNode(ctx)
	if err != nil {
		return failed(err, NextStepInstall)
	}
	name, args, err := k.playwrightCmd(ne, t.Version)
	if err != nil {
		return failed(err, NextStepInstall)
	}
	env := ne.env()
	if k.o.BrowsersDir != "" {
		env = append(env, "PLAYWRIGHT_BROWSERS_PATH="+k.o.BrowsersDir)
	}
	cctx, cancel := context.WithTimeout(ctx, k.o.Timeout)
	defer cancel()
	k.say("playwright install chromium")
	out, err := k.o.Runner.Run(cctx, "", env, name, append(args, "install", "chromium")...)
	deps := k.o.GOOS == "linux" && missingLibs(out)
	depsCmd := "sudo npx playwright@" + t.Version + " install-deps chromium"
	if err != nil {
		next := manual
		if deps {
			next = depsCmd
		}
		return failed(fmt.Errorf("playwright install failed: %v: %s", err, tail(out)), next)
	}
	r := Result{Status: StatusInstalled, Source: sourceDevkit, Version: t.Version, Path: k.browsersDir()}
	if deps {
		r.NextStep = depsCmd
	}
	return r
}

func (k *kit) playwrightCmd(ne nodeEnv, ver string) (string, []string, error) {
	if v, err := k.npmPkgVersion("playwright"); err == nil && v == ver {
		if bins, err := k.pkgBins("playwright"); err == nil && bins["playwright"] != "" {
			return ne.node, []string{bins["playwright"]}, nil
		}
	}
	pin := "playwright@" + ver
	if node, _, cli := k.nodePaths(); ne.node == node && fileExists(cli) {
		return node, []string{cli, "-y", pin}, nil
	}
	p, err := k.o.LookPath("npx")
	if err != nil {
		return "", nil, errors.New("npx is missing: install Node.js 22 or later")
	}
	return p, []string{"-y", pin}, nil
}

func missingLibs(out []byte) bool {
	s := strings.ToLower(string(out))
	return strings.Contains(s, "missing dependencies") || strings.Contains(s, "missing libraries") || strings.Contains(s, "install-deps")
}

func tail(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 400 {
		s = "..." + s[len(s)-400:]
	}
	return s
}

func quoteArg(s string) string {
	if strings.ContainsAny(s, " \t") {
		return `"` + s + `"`
	}
	return s
}

type MCPServer struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

func PlaywrightMCPServer(opts Options) (MCPServer, error) {
	k, err := newKit(opts)
	if err != nil {
		return MCPServer{}, err
	}
	return k.mcpServer()
}

func (k *kit) mcpServer() (MCPServer, error) {
	pkg, ver := "@playwright/mcp", playwrightMCP
	if t, ok := k.tool(IDPlaywrightMCP); ok {
		pkg, ver = t.Pkg, t.Version
	}
	cmd, lead, err := k.npxCommand()
	if err != nil {
		return MCPServer{}, err
	}
	return MCPServer{Name: "playwright", Command: cmd, Args: append(lead, "-y", pkg+"@"+ver)}, nil
}

var errNoWindowsNode = errors.New("node.exe or npx-cli.js is missing: install the devkit Node.js")

func (k *kit) npxCommand() (string, []string, error) {
	if k.o.GOOS == "windows" {
		node, cli, ok := k.nodeNpxCli()
		if !ok {
			return "", nil, errNoWindowsNode
		}
		return node, []string{cli}, nil
	}
	cmd := filepath.Join(k.o.BinDir, "npx"+k.shimExt())
	if fileExists(cmd) {
		return cmd, nil, nil
	}
	p, err := k.o.LookPath("npx")
	if err != nil {
		return "", nil, errors.New("npx is missing: install Node.js 22 or later")
	}
	p, err = filepath.Abs(p)
	return p, nil, err
}

func npxNextStep(err error) string {
	if errors.Is(err, errNoWindowsNode) {
		return installStep(IDNode)
	}
	return NextStepInstall
}

func (k *kit) nodeNpxCli() (node, cli string, ok bool) {
	node, _, cli = k.nodePaths()
	if !fileExists(node) {
		p, err := k.o.LookPath("node")
		if err != nil {
			return "", "", false
		}
		if node, err = filepath.Abs(p); err != nil {
			return "", "", false
		}
		cli = filepath.Join(filepath.Dir(node), "node_modules", "npm", "bin", "npx-cli.js")
	}
	return node, cli, fileExists(cli)
}

func (k *kit) mcpResult(t Tool) Result {
	s, err := k.mcpServer()
	if err != nil {
		return Result{ID: t.ID, Name: t.Name, Status: StatusFailed, Error: err.Error(), NextStep: npxNextStep(err)}
	}
	r := Result{ID: t.ID, Name: t.Name, Status: StatusExternal, Source: sourceExternal, Version: t.Version, Path: s.Command}
	if strings.HasPrefix(s.Command, k.o.Root+string(filepath.Separator)) || filepath.Dir(s.Command) == k.o.BinDir {
		r.Status, r.Source = StatusOK, sourceDevkit
	}
	return r
}
