package accept

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	rejRoot     = "root-not-allowed"
	rejSymlink  = "symlink"
	rejGit      = "git-error"
	rejConfig   = "config-changed"
	rejManifest = "package-json"
	rejScripts  = "install-scripts"
	rejNoLock   = "no-lockfile"
	rejLock     = "lockfile-changed"
	rejDepName  = "new-dependency-name"
	rejDepSpec  = "dependency-spec"
	rejWorktree = "not-a-worktree"
)

const (
	installMaxFile    = 32 << 20
	installGitTimeout = 5 * time.Second
	originRef         = "origin/main"
)

type installIO interface {
	ReadFile(path string) (data []byte, exists bool, err error)
	RealPath(path string) (string, error)
	IsPlainDir(path string) bool
	Git(ctx context.Context, root string, args ...string) ([]byte, error)
}

func checkInstall(ctx context.Context, io installIO, root string, c installCmd) string {
	parent := filepath.Dir(c.dir)
	if r := checkInstallPlace(ctx, io, root, parent, c); r != "" {
		return r
	}
	for _, rel := range []string{c.slug + "/bunfig.toml", c.slug + "/.npmrc", "bunfig.toml", ".npmrc"} {
		if r := sameAsOrigin(ctx, io, parent, rel); r != "" {
			return r
		}
	}
	disk, r := readManifest(io, filepath.Join(c.dir, "package.json"))
	if r != "" {
		return r
	}
	if r := installScriptsMatchOrigin(ctx, io, parent, c.slug+"/package.json", disk); r != "" {
		return r
	}
	return checkManifestLock(ctx, io, parent, c, disk)
}

func checkInstallPlace(ctx context.Context, io installIO, root, parent string, c installCmd) string {
	if c.shape == "" || !installRootOK(root, parent) {
		return rejRoot
	}
	if !notSymlink(io, parent) || !notSymlink(io, c.dir) {
		return rejSymlink
	}
	top, err := io.Git(ctx, parent, "rev-parse", "--show-toplevel")
	if err != nil {
		return rejGit
	}
	resolved, err := io.RealPath(parent)
	if err != nil || nativeGitPath(strings.TrimSpace(string(top))) != resolved {
		return rejGit
	}
	if parent != cleanRoot(root) {
		return siblingIsWorktree(ctx, io, root, parent, resolved)
	}
	return ""
}

func nativeGitPath(p string) string {
	if filepath.Separator != '\\' {
		return p
	}
	return filepath.Clean(filepath.FromSlash(p))
}

func gitCommonDir(ctx context.Context, io installIO, dir string) (string, error) {
	out, err := io.Git(ctx, dir, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	p := strings.TrimSpace(string(out))
	if p == "" {
		return "", errors.New("no common dir")
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return io.RealPath(filepath.Clean(p))
}

func siblingIsWorktree(ctx context.Context, io installIO, root, parent, resolved string) string {
	want, err := gitCommonDir(ctx, io, root)
	if err != nil {
		return rejGit
	}
	got, err := gitCommonDir(ctx, io, parent)
	if err != nil {
		return rejGit
	}
	if got != want {
		return rejWorktree
	}
	out, err := io.Git(ctx, root, "worktree", "list", "--porcelain")
	if err != nil {
		return rejGit
	}
	for _, line := range strings.Split(string(out), "\n") {
		p, found := strings.CutPrefix(strings.TrimRight(line, "\r"), "worktree ")
		if !found {
			continue
		}
		p = filepath.Clean(p)
		if p == resolved {
			return ""
		}
		if rp, err := io.RealPath(p); err == nil && rp == resolved {
			return ""
		}
	}
	return rejWorktree
}

func notSymlink(io installIO, p string) bool {
	if !io.IsPlainDir(p) {
		return false
	}
	rp, err := io.RealPath(p)
	if err != nil {
		return false
	}
	rd, err := io.RealPath(filepath.Dir(p))
	if err != nil {
		return false
	}
	return rp == filepath.Join(rd, filepath.Base(p))
}

func isBlobRow(out []byte) bool {
	s := string(out)
	return strings.HasPrefix(s, "100644 blob ") || strings.HasPrefix(s, "100755 blob ")
}

func lsFile(ctx context.Context, io installIO, root, ref, rel string) (has bool, err error) {
	out, err := io.Git(ctx, root, "ls-tree", ref, "--", rel)
	if err != nil {
		return false, err
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return false, nil
	}
	if !isBlobRow(out) {
		return false, errors.New("not a plain file")
	}
	return true, nil
}

func catFile(ctx context.Context, io installIO, root, ref, rel string) ([]byte, error) {
	return io.Git(ctx, root, "cat-file", "blob", ref+":"+rel)
}

func sameAsOrigin(ctx context.Context, io installIO, root, rel string) string {
	disk, onDisk, err := io.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return rejGit
	}
	tracked, err := lsFile(ctx, io, root, originRef, rel)
	if err != nil {
		return rejGit
	}
	switch {
	case !onDisk && !tracked:
		return ""
	case onDisk != tracked:
		return rejConfig
	}
	want, err := catFile(ctx, io, root, originRef, rel)
	if err != nil {
		return rejGit
	}
	if !bytes.Equal(disk, want) {
		return rejConfig
	}
	return ""
}

func readManifest(io installIO, path string) (map[string]any, string) {
	b, ok, err := io.ReadFile(path)
	if err != nil || !ok {
		return nil, rejManifest
	}
	m, err := parseManifest(b)
	if err != nil {
		return nil, rejManifest
	}
	for _, k := range []string{"workspaces", "patchedDependencies"} {
		if _, has := m[k]; has {
			return nil, rejManifest
		}
	}
	return m, ""
}

func parseManifest(b []byte) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("not an object")
	}
	return m, nil
}

var installLifecycle = []string{"preinstall", "install", "postinstall", "prepare", "preprepare", "postprepare", "prepublish"}

func installScriptsMatchOrigin(ctx context.Context, io installIO, root, rel string, disk map[string]any) string {
	want, r := originManifest(ctx, io, root, rel)
	if r != "" {
		return r
	}
	if !reflect.DeepEqual(want["trustedDependencies"], disk["trustedDependencies"]) {
		return rejScripts
	}
	ws, wsOK := scriptsTable(want)
	ds, dsOK := scriptsTable(disk)
	if !wsOK || !dsOK {
		return rejManifest
	}
	for _, k := range installLifecycle {
		if !reflect.DeepEqual(ws[k], ds[k]) {
			return rejScripts
		}
	}
	return ""
}

func originManifest(ctx context.Context, io installIO, root, rel string) (map[string]any, string) {
	has, err := lsFile(ctx, io, root, originRef, rel)
	if err != nil {
		return nil, rejGit
	}
	if !has {
		return nil, rejManifest
	}
	raw, err := catFile(ctx, io, root, originRef, rel)
	if err != nil {
		return nil, rejGit
	}
	m, err := parseManifest(raw)
	if err != nil {
		return nil, rejManifest
	}
	return m, ""
}

func scriptsTable(m map[string]any) (table map[string]any, ok bool) {
	v, has := m["scripts"]
	if !has || v == nil {
		return nil, true
	}
	table, ok = v.(map[string]any)
	return table, ok
}

func checkManifestLock(ctx context.Context, io installIO, root string, c installCmd, manifest map[string]any) string {
	committed, r := committedLock(ctx, io, root, c)
	if r != "" {
		return r
	}
	known, err := lockNames(committed)
	if err != nil {
		return rejNoLock
	}
	for _, p := range c.pkgs {
		known[lockPackageName(p)] = true
	}
	names, r := manifestNames(manifest)
	if r != "" {
		return r
	}
	for _, n := range names {
		if !known[n] {
			return rejDepName
		}
	}
	return ""
}

func committedLock(ctx context.Context, io installIO, root string, c installCmd) ([]byte, string) {
	lockRel := c.slug + "/bun.lock"
	disk, onDisk, err := io.ReadFile(filepath.Join(c.dir, "bun.lock"))
	if err != nil {
		return nil, rejGit
	}
	has, err := lsFile(ctx, io, root, originRef, lockRel)
	if err != nil {
		return nil, rejGit
	}
	if !has || !onDisk {
		return nil, rejNoLock
	}
	committed, err := catFile(ctx, io, root, originRef, lockRel)
	if err != nil {
		return nil, rejGit
	}
	if !bytes.Equal(disk, committed) {
		return nil, rejLock
	}
	return committed, ""
}

func lockPackageName(p string) string {
	if i := strings.LastIndexByte(p, '@'); i > 0 {
		return p[:i]
	}
	return p
}

var installDepSections = []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies", "overrides", "resolutions"}

var specRe = regexp.MustCompile(`^[0-9A-Za-z.^~*<>=|, -]*$`)

func manifestNames(m map[string]any) ([]string, string) {
	var names []string
	bad := ""
	for _, sec := range installDepSections {
		if v, ok := m[sec]; ok {
			collectNames(v, &names, &bad)
		}
	}
	if p, ok := m["pnpm"]; ok {
		pm, isObj := p.(map[string]any)
		if !isObj {
			return nil, rejManifest
		}
		if v, ok := pm["overrides"]; ok {
			collectNames(v, &names, &bad)
		}
	}
	return names, bad
}

func collectNames(v any, names *[]string, bad *string) {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			if k != "." {
				name := k
				if i := strings.LastIndexByte(k, '@'); i > 0 {
					name = k[:i]
				}
				*names = append(*names, name)
			}
			collectNames(child, names, bad)
		}
	case string:
		if !specRe.MatchString(t) {
			*bad = rejDepSpec
		}
	default:
		*bad = rejManifest
	}
}

func lockNames(b []byte) (map[string]bool, error) {
	var lock struct {
		Packages map[string][]json.RawMessage `json:"packages"`
	}
	if err := json.Unmarshal(stripJSONC(b), &lock); err != nil {
		return nil, err
	}
	if len(lock.Packages) == 0 {
		return nil, errors.New("lockfile has no packages")
	}
	names := map[string]bool{}
	for key, tuple := range lock.Packages {
		names[key] = true
		if len(tuple) == 0 {
			continue
		}
		var id string
		if err := json.Unmarshal(tuple[0], &id); err != nil {
			continue
		}
		if i := strings.LastIndexByte(id, '@'); i > 0 {
			names[id[:i]] = true
		}
	}
	return names, nil
}

func stripJSONC(src []byte) []byte {
	noComments, ok := stripComments(src)
	if !ok {
		return nil
	}
	return stripTrailingCommas(noComments)
}

func stripComments(src []byte) (out []byte, ok bool) {
	out = make([]byte, 0, len(src))
	for i := 0; i < len(src); i++ {
		switch kind := commentKind(src, i); {
		case src[i] == '"':
			end := jsonStringEnd(src, i)
			out = append(out, src[i:end]...)
			i = end - 1
		case kind == '/':
			i = lineCommentEnd(src, i)
			out = append(out, '\n')
		case kind == '*':
			end := bytes.Index(src[i+2:], []byte("*/"))
			if end < 0 {
				return nil, false
			}
			i += 2 + end + 1
			out = append(out, ' ')
		default:
			out = append(out, src[i])
		}
	}
	return out, true
}

func commentKind(b []byte, i int) byte {
	if b[i] != '/' || i+1 >= len(b) {
		return 0
	}
	if k := b[i+1]; k == '/' || k == '*' {
		return k
	}
	return 0
}

func lineCommentEnd(b []byte, i int) int {
	if n := bytes.IndexByte(b[i:], '\n'); n >= 0 {
		return i + n
	}
	return len(b)
}

func jsonStringEnd(b []byte, open int) int {
	for i := open + 1; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return len(b)
}

func stripTrailingCommas(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		switch c := b[i]; {
		case c == '"':
			end := jsonStringEnd(b, i)
			out = append(out, b[i:end]...)
			i = end - 1
		case c == ',' && closesAfterSpace(b, i+1):
		default:
			out = append(out, c)
		}
	}
	return out
}

func closesAfterSpace(b []byte, j int) bool {
	for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\n' || b[j] == '\r') {
		j++
	}
	return j < len(b) && (b[j] == '}' || b[j] == ']')
}

type realInstallIO struct{}

func (realInstallIO) ReadFile(path string) ([]byte, bool, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > installMaxFile {
		return nil, true, errors.New("accept: not a plain file, or too big: " + filepath.Base(path))
	}
	b, err := os.ReadFile(path)
	return b, true, err
}

func (realInstallIO) RealPath(path string) (string, error) { return filepath.EvalSymlinks(path) }

func (realInstallIO) IsPlainDir(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode().IsDir()
}

func (realInstallIO) Git(ctx context.Context, root string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, installGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "-C", root}, args...)...)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
		"HOME=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C",
	}
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	if len(out) > installMaxFile {
		return nil, errors.New("accept: git output is too big")
	}
	return out, nil
}
