package monorepo

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

type Deps struct {
	RunInit    func(dir string) error
	PluginInit func(targetDir, name string) error
}

type NewOptions struct {
	Dir    string
	Name   string
	Module string
	NoGit  bool
	NoInit bool
}

var (
	lookPath = exec.LookPath
	runGit   = gitInit
)

func gitInit(dir string) error {
	cmd := exec.Command("git", "init")
	winhide.Hide(cmd)
	cmd.Dir = dir
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); k != "GIT_DIR" && k != "GIT_WORK_TREE" && k != "GIT_INDEX_FILE" {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git init: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

var (
	slugRunRE   = regexp.MustCompile(`[^a-z0-9]+`)
	modulePfxRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~/-]*$`)
)

func slugify(s string) string {
	return strings.Trim(slugRunRE.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

func validateDisplayName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("the repo name is empty. Pass --name <text>")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || strings.ContainsRune("\"\\`<>", r) {
			return fmt.Errorf("invalid repo name %q. Do not use quotes, backslashes, backticks, angle brackets, or control characters", name)
		}
	}
	return nil
}

func checkEmptyTarget(dir string) error {
	st, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s exists and is not a directory. Choose a new path", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s is not empty. Choose a new directory, or empty this one first. "+
			"To add a project to an existing repo, run `ssg mono add <kind> <name>`", dir)
	}
	return nil
}

const skillsPrefix = "shared/agent-config/skills/"

func mirrorSkills(files []outFile) []outFile {
	extra := make([]outFile, 0, len(files))
	for _, f := range files {
		rest, ok := strings.CutPrefix(f.Path, skillsPrefix)
		if !ok || rest == "" {
			continue
		}
		for _, mirror := range []string{".claude/skills/", ".agents/skills/"} {
			extra = append(extra, outFile{Path: mirror + rest, Data: f.Data, Mode: f.Mode})
		}
	}
	return mergeFiles(files, extra...)
}

func newResolve(opts NewOptions) (string, RepoData, error) {
	dir, err := filepath.Abs(opts.Dir)
	if err != nil {
		return "", RepoData{}, err
	}
	if err := checkEmptyTarget(dir); err != nil {
		return "", RepoData{}, err
	}
	base := filepath.Base(dir)
	name := opts.Name
	if name == "" {
		name = base
	}
	if err := validateDisplayName(name); err != nil {
		return "", RepoData{}, err
	}
	slug := slugify(base)
	if slug == "" {
		return "", RepoData{}, fmt.Errorf("cannot make a repo slug from the directory name %q. Use a directory name with letters or digits", base)
	}
	module := opts.Module
	if module == "" {
		module = "example.com/" + slug
	}
	if !modulePfxRE.MatchString(module) {
		return "", RepoData{}, fmt.Errorf("invalid --module %q. Use a Go module path such as github.com/acme/platform", module)
	}
	return dir, RepoData{Name: name, Slug: slug, ModulePrefix: module}, nil
}

func newRenderFiles(fsys fs.FS, repo RepoData) ([]outFile, error) {
	files, err := renderTree(fsys, "root", rootData{Repo: repo}, "")
	if err != nil {
		return nil, err
	}
	files = mirrorSkills(files)
	m := &Manifest{Schema: manifestSchema, Name: repo.Name, Slug: repo.Slug, ModulePrefix: repo.ModulePrefix}
	mdata, err := marshalManifest(m)
	if err != nil {
		return nil, err
	}
	return mergeFiles(files, outFile{Path: ManifestRel, Data: mdata, Mode: 0o644}), nil
}

func newInitGit(dir string, errOut io.Writer) {
	if _, err := lookPath("git"); err != nil {
		fmt.Fprintln(errOut, "warning: git is not on PATH, so no git repo was created. "+
			"Run `ssg mono doctor --install` to install it, then run `git init` in "+dir)
		return
	}
	if err := runGit(dir); err != nil {
		fmt.Fprintf(errOut, "warning: %v\n", err)
	}
}

func newRunInit(deps Deps, opts NewOptions, dir string, errOut io.Writer) error {
	if opts.NoInit || deps.RunInit == nil {
		return nil
	}
	err := deps.RunInit(dir)
	if err != nil {
		fmt.Fprintf(errOut, "warning: `ssg init` failed: %v\n", err)
	}
	return err
}

func NewRepo(fsys fs.FS, deps Deps, opts NewOptions, out, errOut io.Writer) error {
	dir, repo, err := newResolve(opts)
	if err != nil {
		return err
	}
	files, err := newRenderFiles(fsys, repo)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := writeFiles(dir, files); err != nil {
		return fmt.Errorf("writing %s: %w", dir, err)
	}
	fmt.Fprintf(out, "Created %s (%d files)\n", dir, len(files))

	if !opts.NoGit {
		newInitGit(dir, errOut)
	}
	initErr := newRunInit(deps, opts, dir, errOut)

	fmt.Fprintln(out, "\nNext steps:")
	fmt.Fprintf(out, "  cd %s\n", dir)
	fmt.Fprintln(out, "  ssg mono doctor --install")
	fmt.Fprintln(out, "  ssg mono add bun-service api")
	fmt.Fprintln(out, "  bun install")
	fmt.Fprintln(out, "  bun run test:all")
	fmt.Fprintln(out, "Then run `/mono <goal>` in Claude Code.")
	if initErr != nil {
		return fmt.Errorf("the repo is ready, but the agent hooks are not wired. Run `ssg init --project-only` in %s", dir)
	}
	return nil
}

func writeFiles(base string, files []outFile) error {
	for _, f := range files {
		if err := checkRelPath(f.Path); err != nil {
			return err
		}
		if p := filepath.Join(base, filepath.FromSlash(f.Path)); pathExists(p) {
			return fmt.Errorf("refusing to overwrite existing file %s", p)
		}
	}
	for _, f := range files {
		if err := writeAtomic(filepath.Join(base, filepath.FromSlash(f.Path)), f.Data, f.Mode, false); err != nil {
			return err
		}
	}
	return nil
}
