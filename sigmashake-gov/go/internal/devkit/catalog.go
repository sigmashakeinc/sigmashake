package devkit

type Method string

const (
	MethodArchive      Method = "archive"
	MethodNPM          Method = "npm"
	MethodBrowser      Method = "browser"
	MethodMCP          Method = "mcp"
	MethodClaudePlugin Method = "claude-plugin"
	MethodGuided       Method = "guided"
	MethodRelease      Method = "sigmashake-release"
	MethodService      Method = "service"
)

const (
	IDNode          = "node"
	IDBun           = "bun"
	IDGH            = "gh"
	IDWrangler      = "wrangler"
	IDPlaywright    = "playwright"
	IDChromium      = "chromium"
	IDPlaywrightMCP = "playwright-mcp"
	IDClaudePlugin  = "claude-plugin"
	IDClaudeChrome  = "claude-chrome"
	IDStk           = "stk"
	IDHeadroom      = "headroom"
	IDWt            = "wt"
)

const (
	SvcGo     = "go"
	SvcBunBin = "bun-bin"
	SvcBundle = "bundle"
)

type ServiceSpec struct {
	Kind   string
	Args   []string
	Port   int
	Health string
	CLI    string
}

type Asset struct {
	File   string
	URL    string
	SHA256 string
}

type Tool struct {
	ID         string
	Name       string
	Version    string
	MinVersion string
	Bin        string
	VersionArg string
	Method     Method
	Pkg        string
	Assets     map[string]Asset
	Service    *ServiceSpec
}

const (
	wranglerVersion = "4.151.1"
	playwrightVer   = "1.64.1"
	playwrightMCP   = "0.0.83"
)

const (
	chromeExtensionID  = "fcoeoabgfenejglbffodgkkbkcdhcgfn"
	chromeExtensionURL = "https://chromewebstore.google.com/detail/claude/" + chromeExtensionID
)

func Catalog() []Tool {
	out := make([]Tool, len(catalog))
	copy(out, catalog)
	return out
}

var catalog = []Tool{
	{ID: IDNode, Name: "Node.js", Version: "24.22.0", MinVersion: "22.0.0", Bin: "node", VersionArg: "--version", Method: MethodArchive, Assets: nodeAssets},
	{ID: IDBun, Name: "Bun", Version: "1.4.3", MinVersion: "1.0.0", Bin: "bun", VersionArg: "--version", Method: MethodArchive, Assets: bunAssets},
	{ID: IDGH, Name: "GitHub CLI", Version: "2.102.0", MinVersion: "2.0.0", Bin: "gh", VersionArg: "--version", Method: MethodArchive, Assets: ghAssets},
	{ID: IDWrangler, Name: "Wrangler", Version: wranglerVersion, MinVersion: "4.0.0", Bin: "wrangler", VersionArg: "--version", Method: MethodNPM, Pkg: "wrangler"},
	{ID: IDPlaywright, Name: "Playwright", Version: playwrightVer, MinVersion: "1.0.0", Bin: "playwright", VersionArg: "--version", Method: MethodNPM, Pkg: "playwright"},
	{ID: IDChromium, Name: "Playwright Chromium", Version: playwrightVer, Method: MethodBrowser},
	{ID: IDPlaywrightMCP, Name: "Playwright MCP server", Version: playwrightMCP, Method: MethodMCP, Pkg: "@playwright/mcp"},
	{ID: IDClaudePlugin, Name: "Claude Code plugin sigmashake-devkit", Method: MethodClaudePlugin},
	{ID: IDClaudeChrome, Name: "Claude in Chrome", Method: MethodGuided},
	{ID: IDStk, Name: "stk", MinVersion: "0.0.0", Bin: "stk", VersionArg: "--version", Method: MethodRelease},
	{ID: IDHeadroom, Name: "headroom", MinVersion: "0.0.0", Bin: "headroom", VersionArg: "--version", Method: MethodRelease},
	{ID: IDWt, Name: "wt", MinVersion: "0.0.0", Bin: "wt", VersionArg: "--version", Method: MethodRelease},
}

func ServiceCatalog() []Tool {
	out := make([]Tool, len(serviceCatalog))
	copy(out, serviceCatalog)
	return out
}

var serviceCatalog = []Tool{
	svc("vitals", "sigmashake-vitals", SvcGo, 7914, "/healthz", "", "daemon"),
	svc("scion", "scion", SvcGo, 7963, "/healthz", "scion", "serve"),
	svc("prompt", "sigmashake-prompt", SvcBunBin, 7973, "/healthz", "", "serve"),
	svc("worktrees", "sigmashake-worktrees", SvcBunBin, 7954, "/healthz", "", "serve"),
	svc("traffic", "sigmashake-traffic", SvcBunBin, 7912, "/healthz", "", "serve"),
	svc("mailbox", "sigmashake-mailbox", SvcBunBin, 7944, "/health", "mailbox", "serve"),
	svc("tokens", "sigmashake-tokens", SvcBunBin, 7913, "/healthz", "", "serve"),
	svc("thinktrace", "sigmashake-thinktrace", SvcBunBin, 7911, "/healthz", "", "serve"),
	svc("accept", "sigmashake-accept", SvcBunBin, 7952, "/healthz", "", "serve"),
	svc("scheduler", "sigmashake-scheduler", SvcBunBin, 7953, "/healthz", "", "serve"),
	svc("messageboard", "sigmashake-messageboard", SvcBundle, 7934, "/health", "board"),
	svc("agent-os", "sigmashake-agent-os", SvcBundle, 7930, "/health", "agent-os"),
}

func svc(id, bin, kind string, port int, health, cli string, args ...string) Tool {
	return Tool{ID: id, Name: id + " service", Bin: bin, Method: MethodService,
		Service: &ServiceSpec{Kind: kind, Args: args, Port: port, Health: health, CLI: cli}}
}

func releasePlatform(goos, goarch string) (string, bool) {
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[goarch]
	os := map[string]string{"linux": "linux", "darwin": "darwin", "windows": "win32"}[goos]
	if arch == "" || os == "" || (os == "win32" && arch != "x64") {
		return "", false
	}
	return os + "-" + arch, true
}
