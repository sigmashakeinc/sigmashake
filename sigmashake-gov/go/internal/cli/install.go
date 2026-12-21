package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

var installGithubAPI = "https://api.github.com"

const installMaxTarballBytes = 100 * 1024 * 1024

const installDefaultRulesDir = ".sigmashake/rules"

const installDiscoveryMaxListed = 20

const installManifestMaxBytes = 4 * 1024 * 1024

type installParsedRef struct {
	Owner string
	Repo  string
	Ref   string
}

type installSourceEntry struct {
	Owner       string `json:"owner"`
	Repo        string `json:"repo"`
	Ref         string `json:"ref"`
	SHA         string `json:"sha"`
	RulesDir    string `json:"rulesDir"`
	InstalledAt string `json:"installedAt"`
}

type installSourcesJSON struct {
	Sources map[string]installSourceEntry `json:"sources"`
}

func newInstallCmd() *cobra.Command {
	var force bool
	var ref string
	var dir string
	cmd := &cobra.Command{
		Use:   "install <github-url>",
		Short: "Install .rules files from a GitHub repo into the local rules dir",
		Long: "Fetch .rules files from a public or private GitHub repository into the local\n" +
			".sigmashake/rules/ directory. URL forms: github.com/<owner>/<repo>[@ref],\n" +
			"https://github.com/<owner>/<repo>, or git@github.com:<owner>/<repo>. The installed\n" +
			"commit SHA is pinned in .sigmashake/sources.json so `ssg update` can detect changes.\n" +
			"If the repo has no .sigmashake/rules, ssg looks for the rules dirs in manifest.json\n" +
			"and in rulesets/*/.sigmashake/rules. It installs the one it finds. If there are\n" +
			"several, it lists them: choose one with --dir.",
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return runInstall(args[0], ref, dir, force)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&force, "force", false, "Overwrite existing files / reinstall even if recorded in sources.json")
	f.StringVar(&ref, "ref", "", "Branch, tag, or commit SHA to install (overrides @ref in the URL)")
	f.StringVar(&dir, "dir", "", "Rules directory inside the repo (default .sigmashake/rules, else the one found in manifest.json or rulesets/*)")
	return cmd
}

func runInstall(rawURL, refFlag, dirFlag string, force bool) error {
	owner, repo, ref, err := installParseTarget(rawURL, refFlag)
	if err != nil {
		return err
	}

	token, err := installRequireToken()
	if err != nil {
		return err
	}

	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("ssg install: %w", err)
	}
	dotSigmaShakeDir := filepath.Join(cwd, ".sigmashake")
	targetRulesDir := filepath.Join(cwd, ".sigmashake", "rules")
	repoKey := owner + "/" + repo

	if !force && installAlreadyInstalled(dotSigmaShakeDir, repoKey) {
		return nil
	}

	sha, shortSHA, err := installResolveSource(owner, repo, ref, token, repoKey)
	if err != nil {
		return err
	}

	tmpDir, err := os.MkdirTemp("", "ssg-install-")
	if err != nil {
		return fmt.Errorf("ssg install: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	rulesSubdir, installed, err := installFetchAndCopy(owner, repo, sha, token, tmpDir, dirFlag, targetRulesDir)
	if err != nil {
		return err
	}

	entry := installSourceEntry{
		Owner:       owner,
		Repo:        repo,
		Ref:         ref,
		SHA:         sha,
		RulesDir:    rulesSubdir,
		InstalledAt: time.Now().UTC().Format(time.RFC3339),
	}
	if wErr := installRecordSource(dotSigmaShakeDir, repoKey, entry); wErr != nil {
		return fmt.Errorf("ssg install: %w", wErr)
	}

	fmt.Printf("\n✅ Installed %d rule(s) from %s@%s into %s/\n",
		len(installed), repoKey, shortSHA, ".sigmashake/rules")
	fmt.Printf("   Pinned to commit %s in .sigmashake/sources.json\n", shortSHA)
	fmt.Println("   Run `ssg list` to see active rules.")
	return nil
}

func installParseTarget(rawURL, refFlag string) (owner, repo, ref string, err error) {
	parsed := installParseGitHubURL(rawURL)
	if parsed == nil {
		return "", "", "", fmt.Errorf("ssg install: could not parse GitHub URL: %q\n"+
			"  Expected format: github.com/<owner>/<repo>[@ref]", rawURL)
	}

	owner, repo = parsed.Owner, parsed.Repo
	ref = parsed.Ref
	if refFlag != "" {
		ref = refFlag
	}
	return owner, repo, ref, nil
}

func installRequireToken() (string, error) {
	token, err := installResolveAuthToken()
	if err != nil || token == "" {
		if err == nil {
			err = fmt.Errorf("%s", installNoGitHubTokenHint)
		}
		return "", fmt.Errorf("ssg install: %w", err)
	}
	return token, nil
}

func installRunShortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func installAlreadyInstalled(dotSigmaShakeDir, repoKey string) bool {
	sources := installReadSources(dotSigmaShakeDir)
	existing, ok := sources.Sources[repoKey]
	if !ok {
		return false
	}
	fmt.Printf("%s is already installed (sha: %s).\n"+
		"  Run with --force to reinstall, or use `ssg update` to check for upstream changes.\n",
		repoKey, installRunShortSHA(existing.SHA))
	return true
}

func installResolveSource(owner, repo, ref, token, repoKey string) (sha, shortSHA string, err error) {
	_, err = installFetchRepoMeta(owner, repo, token)
	if err != nil {
		return "", "", fmt.Errorf("ssg install: %w", err)
	}

	fmt.Fprintf(os.Stdout, "Resolving %s@%s... ", repoKey, ref)
	sha, err = installResolveRef(owner, repo, ref, token)
	if err != nil {
		fmt.Fprint(os.Stdout, "\n")
		return "", "", fmt.Errorf("ssg install: %w", err)
	}
	shortSHA = installRunShortSHA(sha)
	fmt.Fprintf(os.Stdout, "%s\n", shortSHA)
	return sha, shortSHA, nil
}

func installFetchAndCopy(owner, repo, sha, token, tmpDir, dirFlag, targetRulesDir string) (string, []string, error) {
	fmt.Fprint(os.Stdout, "Downloading tarball... ")
	if dErr := installDownloadTarball(owner, repo, sha, token, tmpDir); dErr != nil {
		fmt.Fprint(os.Stdout, "\n")
		return "", nil, fmt.Errorf("ssg install: %w", dErr)
	}
	fmt.Fprint(os.Stdout, "done\n")

	extractedDir := filepath.Join(tmpDir, "extracted")
	rulesSubdir, rsErr := installResolveRulesSubdir(extractedDir, dirFlag)
	if rsErr != nil {
		return "", nil, fmt.Errorf("ssg install: %w", rsErr)
	}
	if !installPathIsPrintable(rulesSubdir) {
		return "", nil, fmt.Errorf("ssg install: the rules directory '%s' has a control or non-printable character in its name.\n"+
			"  Nothing was installed. Rename the directory in the repository.", installDisplayPath(rulesSubdir))
	}
	fmt.Fprintf(os.Stdout, "Installing rules from %s... ", installDisplayPath(rulesSubdir))
	installed, cErr := installCopyRulesFiles(extractedDir, rulesSubdir, targetRulesDir)
	if cErr != nil {
		fmt.Fprint(os.Stdout, "\n")
		return "", nil, fmt.Errorf("ssg install: %w", cErr)
	}
	fmt.Fprintf(os.Stdout, "%d file(s)\n", len(installed))
	return rulesSubdir, installed, nil
}

func installRecordSource(dotSigmaShakeDir, repoKey string, entry installSourceEntry) error {
	sources := installReadSources(dotSigmaShakeDir)
	if sources.Sources == nil {
		sources.Sources = map[string]installSourceEntry{}
	}
	sources.Sources[repoKey] = entry
	return installWriteSources(dotSigmaShakeDir, sources)
}

func installResolveRulesSubdir(extractedDir, dirFlag string) (string, error) {
	if dirFlag != "" {
		return dirFlag, nil
	}
	if _, err := installRealDirUnder(extractedDir, installDefaultRulesDir); err == nil {
		return installDefaultRulesDir, nil
	}
	found := installDiscoverRulesDirs(extractedDir)
	switch len(found) {
	case 0:
		return installDefaultRulesDir, nil
	case 1:
		return found[0], nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "this repository has no %s, but it has %d rules directories.\n"+
		"  Choose one and run the command again with --dir:\n", installDefaultRulesDir, len(found))
	for i, d := range found {
		if i == installDiscoveryMaxListed {
			fmt.Fprintf(&b, "    ... and %d more (see manifest.json or rulesets/ in the repository)\n", len(found)-i)
			break
		}
		fmt.Fprintf(&b, "    --dir=%s\n", installDisplayPath(d))
	}
	return "", fmt.Errorf("%s", strings.TrimRight(b.String(), "\n"))
}

func installDisplayPath(p string) string {
	if !installPathIsPrintable(p) {
		return strconv.Quote(p)
	}
	return p
}

func installPathIsPrintable(p string) bool {
	if !utf8.ValidString(p) {
		return false
	}
	for _, r := range p {
		if !strconv.IsPrint(r) {
			return false
		}
	}
	return true
}

func installDiscoverRulesDirs(extractedDir string) []string {
	if found := installDiscoverFromManifest(extractedDir); len(found) > 0 {
		return found
	}
	entries, err := os.ReadDir(filepath.Join(extractedDir, "rulesets"))
	if err != nil {
		return nil
	}
	var found []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if rel, ok := installUsableRulesDir(extractedDir, "rulesets/"+e.Name()+"/"+installDefaultRulesDir); ok {
			found = append(found, rel)
		}
	}
	sort.Strings(found)
	return found
}

func installDiscoverFromManifest(extractedDir string) []string {
	mp := filepath.Join(extractedDir, "manifest.json")
	fi, err := os.Lstat(mp)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > installManifestMaxBytes {
		return nil
	}
	data, err := os.ReadFile(mp)
	if err != nil {
		return nil
	}
	var m struct {
		Rulesets []struct {
			RulesPath string `json:"rules_path"`
		} `json:"rulesets"`
	}
	if json.Unmarshal(data, &m) != nil {
		return nil
	}
	seen := map[string]bool{}
	var found []string
	for _, r := range m.Rulesets {
		rel, ok := installUsableRulesDir(extractedDir, r.RulesPath)
		if !ok || seen[rel] {
			continue
		}
		seen[rel] = true
		found = append(found, rel)
	}
	sort.Strings(found)
	return found
}

func installUsableRulesDir(extractedDir, rel string) (string, bool) {
	if rel == "" || strings.ContainsAny(rel, "\\\x00:") || strings.HasPrefix(rel, "/") {
		return "", false
	}
	clean := path.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	cur, err := installRealDirUnder(extractedDir, clean)
	if err != nil || !installHasRulesFile(cur) {
		return "", false
	}
	return clean, true
}

var errInstallRulesDirUnsafe = errors.New("rules dir path is unsafe")

func installRealDirUnder(root, rel string) (string, error) {
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", errInstallRulesDirUnsafe
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if !filepath.IsLocal(clean) {
		return "", errInstallRulesDirUnsafe
	}
	cur := root
	for _, part := range strings.Split(clean, string(filepath.Separator)) {
		if part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			return "", err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", errInstallRulesDirUnsafe
		}
		if !fi.IsDir() {
			return "", fmt.Errorf("%s is not a directory", part)
		}
	}
	return cur, nil
}

func installHasRulesFile(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() && strings.HasSuffix(p, ".rules") {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

func installParseGitHubURL(raw string) *installParsedRef {
	stripped := raw
	stripped = strings.TrimPrefix(stripped, "https://")
	stripped = strings.TrimPrefix(stripped, "http://")
	stripped = strings.TrimPrefix(stripped, "git@github.com:")
	stripped = strings.TrimSuffix(stripped, ".git")
	stripped = strings.TrimPrefix(stripped, "github.com/")

	slashParts := strings.Split(stripped, "/")
	if len(slashParts) < 2 {
		return nil
	}
	owner := slashParts[0]
	repoPart := slashParts[1]
	if owner == "" || repoPart == "" {
		return nil
	}

	repo := repoPart
	refFromURL := ""
	if at := strings.IndexByte(repoPart, '@'); at >= 0 {
		repo = repoPart[:at]
		refFromURL = repoPart[at+1:]
	}
	if repo == "" {
		return nil
	}
	ref := refFromURL
	if ref == "" {
		ref = "HEAD"
	}
	return &installParsedRef{Owner: owner, Repo: repo, Ref: ref}
}

func installGitHubAccessError(owner, repo string, status int) error {
	switch status {
	case 401:
		return fmt.Errorf("GitHub token is invalid or expired. Set a new one in GITHUB_TOKEN, GH_TOKEN or SSG_GITHUB_TOKEN")
	case 403:
		return fmt.Errorf("Insufficient token scope to access this repository.\n" +
			"  Set a GitHub token in GITHUB_TOKEN, GH_TOKEN or SSG_GITHUB_TOKEN\n  (requires `repo` scope for private repos)")
	case 404:
		return fmt.Errorf("Repository %s/%s not found or not accessible with current token.\n"+
			"  Check the URL and ensure you have read access.", owner, repo)
	}
	return fmt.Errorf("GitHub API error: HTTP %d", status)
}

func installHTTPGet(url, token string, timeout time.Duration) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "ssg-cli")
	client := &http.Client{Timeout: timeout}
	return client.Do(req)
}

func installFetchRepoMeta(owner, repo, token string) (bool, error) {
	url := fmt.Sprintf("%s/repos/%s/%s", installGithubAPI, installPathEscape(owner), installPathEscape(repo))
	res, err := installHTTPGet(url, token, 30*time.Second)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return false, installGitHubAccessError(owner, repo, res.StatusCode)
	}
	var data map[string]any
	if dErr := json.NewDecoder(res.Body).Decode(&data); dErr != nil {
		return false, dErr
	}
	priv, _ := data["private"].(bool)
	return priv, nil
}

func installResolveRef(owner, repo, ref, token string) (string, error) {
	url := installRefURL(owner, repo, ref)
	res, err := installHTTPGet(url, token, 30*time.Second)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()

	if statusErr := installRefStatusError(res, owner, repo); statusErr != nil {
		return "", statusErr
	}

	var data map[string]any
	if dErr := json.NewDecoder(res.Body).Decode(&data); dErr != nil {
		return "", dErr
	}
	sha, ok := data["sha"].(string)
	if !ok || len(sha) < 7 {
		return "", fmt.Errorf("Unexpected response from GitHub API: missing commit sha")
	}
	return sha, nil
}

func installRefURL(owner, repo, ref string) string {
	if ref == "HEAD" {
		return fmt.Sprintf("%s/repos/%s/%s/commits/HEAD", installGithubAPI, installPathEscape(owner), installPathEscape(repo))
	}
	return fmt.Sprintf("%s/repos/%s/%s/commits/%s", installGithubAPI, installPathEscape(owner), installPathEscape(repo), installPathEscape(ref))
}

func installRefStatusError(res *http.Response, owner, repo string) error {
	switch {
	case res.StatusCode == 401:
		return fmt.Errorf("GitHub token is invalid or expired. Set a new one in GITHUB_TOKEN, GH_TOKEN or SSG_GITHUB_TOKEN")
	case res.StatusCode == 403:
		return fmt.Errorf("Insufficient token scope to access this repository.\n" +
			"  Set a GitHub token in GITHUB_TOKEN, GH_TOKEN or SSG_GITHUB_TOKEN\n  (requires `repo` scope for private repos)")
	case res.StatusCode == 404:
		return fmt.Errorf("Repository %s/%s not found or not accessible with current token.\n"+
			"  Check the URL and ensure you have read access.", owner, repo)
	case res.StatusCode < 200 || res.StatusCode >= 300:
		body, _ := io.ReadAll(io.LimitReader(res.Body, 200))
		return fmt.Errorf("GitHub API error resolving ref: HTTP %d — %s", res.StatusCode, string(body))
	}
	return nil
}

func installDownloadTarball(owner, repo, sha, token, destDir string) error {
	url := fmt.Sprintf("%s/repos/%s/%s/tarball/%s", installGithubAPI,
		installPathEscape(owner), installPathEscape(repo), installPathEscape(sha))
	res, err := installHTTPGet(url, token, 60*time.Second)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("Failed to download tarball: HTTP %d", res.StatusCode)
	}

	buf, err := installReadTarballBody(res)
	if err != nil {
		return err
	}
	return installExtractTarball(destDir, buf)
}

func installReadTarballBody(res *http.Response) ([]byte, error) {
	if cl := res.ContentLength; cl > installMaxTarballBytes {
		return nil, fmt.Errorf("Tarball exceeds the 100 MB size limit (Content-Length: %d bytes). "+
			"Use --dir=<subpath> to point at a smaller subtree.", cl)
	}

	limited := io.LimitReader(res.Body, installMaxTarballBytes+1)
	buf, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if int64(len(buf)) > installMaxTarballBytes {
		return nil, fmt.Errorf("Tarball exceeds the 100 MB size limit (actual: %d+ bytes).", len(buf))
	}
	return buf, nil
}

func installExtractTarball(destDir string, buf []byte) error {
	tarPath := filepath.Join(destDir, "repo.tar.gz")
	if wErr := os.WriteFile(tarPath, buf, 0o644); wErr != nil {
		return wErr
	}

	extractDir := filepath.Join(destDir, "extracted")
	if mkErr := os.MkdirAll(extractDir, 0o755); mkErr != nil {
		return mkErr
	}

	tarBin := installTarBinary()
	if tarBin == "" {
		return fmt.Errorf("tar binary not found on PATH (required to extract the repo tarball)")
	}
	cmd := exec.Command(tarBin, "--strip-components=1", "-xzf", filepath.Base(tarPath), "-C", filepath.Base(extractDir))
	cmd.Dir = destDir
	winhide.Hide(cmd)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if runErr := cmd.Run(); runErr != nil {
		msg := stderr.String()
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return fmt.Errorf("tar extraction failed: %s", msg)
	}
	return nil
}

func installTarBinary() string {
	if runtime.GOOS == "windows" {
		for _, c := range []string{"tar.exe", "bsdtar.exe", "tar"} {
			if p, err := exec.LookPath(c); err == nil {
				return p
			}
		}
		return ""
	}
	if p, err := exec.LookPath("tar"); err == nil {
		return p
	}
	return "tar"
}

func installCopyRulesFiles(extractedDir, rulesSubdir, targetRulesDir string) ([]string, error) {
	shown := installDisplayPath(rulesSubdir)
	srcRules, err := installRealDirUnder(extractedDir, rulesSubdir)
	if errors.Is(err, errInstallRulesDirUnsafe) {
		return nil, fmt.Errorf("The rules directory '%s' is not safe to use.\n"+
			"  The path goes out of the repository, or a part of the path is a symlink.\n"+
			"  ssg install does not follow symlinks in the repository.", shown)
	}
	if err != nil {
		return nil, fmt.Errorf("No rules directory found at '%s' inside the repository.\n"+
			"  Expected: .sigmashake/rules/*.rules\n"+
			"  Use --dir=<path> to specify a custom rules directory.", shown)
	}

	rulesFiles, walkErr := installWalkRulesFiles(srcRules)
	if walkErr != nil {
		return nil, walkErr
	}
	if len(rulesFiles) == 0 {
		return nil, fmt.Errorf("No .rules files found in '%s' of the repository.", shown)
	}

	if mkErr := os.MkdirAll(targetRulesDir, 0o755); mkErr != nil {
		return nil, mkErr
	}

	return installCopyRuleFiles(rulesFiles, targetRulesDir)
}

func installWalkRulesFiles(srcRules string) ([]string, error) {
	var rulesFiles []string
	walkErr := filepath.WalkDir(srcRules, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			fmt.Fprintf(os.Stderr, "  Warning: skipping symlink '%s' in tarball\n", installDisplayPath(d.Name()))
			return nil
		}
		if d.Type().IsRegular() && strings.HasSuffix(p, ".rules") {
			rulesFiles = append(rulesFiles, p)
		}
		return nil
	})
	return rulesFiles, walkErr
}

func installCopyRuleFiles(rulesFiles []string, targetRulesDir string) ([]string, error) {
	installed := []string{}
	for _, srcFile := range rulesFiles {
		base := filepath.Base(srcFile)
		destFile := filepath.Join(targetRulesDir, base)
		if cErr := installCopyFile(srcFile, destFile); cErr != nil {
			return nil, cErr
		}
		installed = append(installed, base)
	}
	return installed, nil
}

func installCopyFile(src, dest string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0o644)
}

func installReadSources(dotSigmaShakeDir string) installSourcesJSON {
	p := filepath.Join(dotSigmaShakeDir, "sources.json")
	out := installSourcesJSON{Sources: map[string]installSourceEntry{}}
	data, err := os.ReadFile(p)
	if err != nil {
		return out
	}
	var parsed installSourcesJSON
	if jErr := json.Unmarshal(data, &parsed); jErr != nil {
		return out
	}
	if parsed.Sources == nil {
		parsed.Sources = map[string]installSourceEntry{}
	}
	return parsed
}

func installWriteSources(dotSigmaShakeDir string, data installSourcesJSON) error {
	if mkErr := os.MkdirAll(dotSigmaShakeDir, 0o755); mkErr != nil {
		return mkErr
	}
	p := filepath.Join(dotSigmaShakeDir, "sources.json")
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, append(b, '\n'), 0o644)
}

func installPathEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if installIsPathSegmentSafe(r) {
			b.WriteRune(r)
			continue
		}
		for _, by := range []byte(string(r)) {
			b.WriteString(fmt.Sprintf("%%%02X", by))
		}
	}
	return b.String()
}

func installIsPathSegmentSafe(r rune) bool {
	if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
		return true
	}
	return strings.ContainsRune("-_.!~*'()", r)
}

const installNoGitHubTokenHint = "no GitHub token found for github.com.\n" +
	"  Set GITHUB_TOKEN (or GH_TOKEN or SSG_GITHUB_TOKEN) to a GitHub token, or add\n" +
	"  a [github.com] section with `oauth_token = \"...\"` to ~/.sigmashake/hosts.toml.\n" +
	"  (private repos need the `repo` scope; no other token is sent to GitHub)"

var installGitHubTokenPrefixes = []string{"gho_", "ghu_", "ghp_", "ghs_", "ghr_", "github_pat_"}

func installIsGitHubToken(tok string) bool {
	for _, p := range installGitHubTokenPrefixes {
		if strings.HasPrefix(tok, p) {
			return true
		}
	}
	return false
}

func installHostsSectionName(header string) string {
	name := strings.TrimSpace(header)
	name = strings.TrimPrefix(name, "hosts.")
	return strings.ToLower(strings.Trim(name, `"' `))
}

func installResolveAuthToken() (string, error) {
	if t := installEnvGitHubToken(); t != "" {
		return t, nil
	}
	hostsPath := config.Path("hosts.toml")
	data, err := os.ReadFile(hostsPath)
	if err != nil {
		return "", fmt.Errorf("%s (%w)", installNoGitHubTokenHint, err)
	}
	if tok := installHostsFileToken(string(data)); tok != "" {
		return tok, nil
	}
	return "", fmt.Errorf("%s", installNoGitHubTokenHint)
}

func installEnvGitHubToken() string {
	for _, k := range []string{"SSG_GITHUB_TOKEN", "GITHUB_TOKEN", "GH_TOKEN"} {
		if t := strings.TrimSpace(os.Getenv(k)); t != "" {
			return t
		}
	}
	return ""
}

func installHostsFileToken(data string) string {
	var section, hubFallback string
	for _, raw := range strings.Split(data, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = installHostsHeaderSection(line)
			continue
		}
		key, val, ok := installHostsTokenAssignment(line)
		if !ok {
			continue
		}
		if section == "github.com" || section == "github" {
			return val
		}
		if hubFallback == "" && installIsHubFallbackToken(section, key, val) {
			hubFallback = val
		}
	}
	return hubFallback
}

func installHostsHeaderSection(line string) string {
	end := strings.Index(line, "]")
	if end < 0 {
		return ""
	}
	return installHostsSectionName(line[1:end])
}

func installHostsTokenAssignment(line string) (key, val string, ok bool) {
	eq := strings.IndexByte(line, '=')
	if eq < 0 {
		return "", "", false
	}
	key = strings.TrimSpace(line[:eq])
	if key != "token" && key != "oauth_token" {
		return "", "", false
	}
	val = installHostsValue(strings.TrimSpace(line[eq+1:]))
	if val == "" {
		return "", "", false
	}
	return key, val, true
}

func installHostsValue(rawVal string) string {
	if m := authQuotedValRe().FindStringSubmatch(rawVal); m != nil {
		return m[2]
	}
	if h := strings.IndexByte(rawVal, '#'); h >= 0 {
		rawVal = rawVal[:h]
	}
	return strings.TrimSpace(rawVal)
}

func installIsHubFallbackToken(section, key, val string) bool {
	return section == hubHostsSection && key == "oauth_token" && installIsGitHubToken(val)
}
