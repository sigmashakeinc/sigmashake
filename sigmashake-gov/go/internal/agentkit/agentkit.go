package agentkit

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

//go:embed assets
var assets embed.FS

var starterFS fs.FS = func() fs.FS {
	sub, err := fs.Sub(assets, "assets")
	if err != nil {
		panic(err)
	}
	return sub
}()

const (
	SchemaVersion = 1

	TargetProject             = "project"
	TargetClaudeProjectMemory = "claude-project-memory"
	ModeAddIfMissing          = "add-if-missing"

	KindSkill   = "skill"
	MonoSkillID = "skill:mono"
)

const (
	StatusCreated     = "created"
	StatusKept        = "kept"
	StatusSkipped     = "skipped"
	StatusWouldCreate = "would-create"
	StatusError       = "error"
)

type Doc struct {
	SchemaVersion int         `json:"schemaVersion"`
	Components    []Component `json:"components"`
}

type Component struct {
	ID      string      `json:"id"`
	Kind    string      `json:"kind"`
	Title   string      `json:"title"`
	Starter string      `json:"starter"`
	Install InstallSpec `json:"install"`
	Track   Track       `json:"track"`
	Phases  []Phase     `json:"phases,omitempty"`
}

type InstallSpec struct {
	Target string `json:"target"`
	Path   string `json:"path"`
	Mode   string `json:"mode"`
}

type Track struct {
	Project             []string `json:"project,omitempty"`
	ClaudeProjectMemory bool     `json:"claudeProjectMemory,omitempty"`
}

type Phase struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

var (
	catOnce sync.Once
	catVal  *Doc
	catErr  error
)

func Catalog() (*Doc, error) {
	catOnce.Do(func() {
		sub, err := fs.Sub(assets, "assets")
		if err != nil {
			catErr = err
			return
		}
		catVal, catErr = parseCatalog(sub)
	})
	return catVal, catErr
}

func parseCatalog(fsys fs.FS) (*Doc, error) {
	raw, err := fs.ReadFile(fsys, "catalog.json")
	if err != nil {
		return nil, fmt.Errorf("agentkit: read catalog: %w", err)
	}
	var c Doc
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("agentkit: parse catalog: %w", err)
	}
	if err := validate(&c, fsys); err != nil {
		return nil, err
	}
	return &c, nil
}

func safeRel(p string) bool {
	if p == "" || strings.ContainsRune(p, '\\') || strings.ContainsRune(p, 0) {
		return false
	}
	if path.IsAbs(p) || path.Clean(p) != p {
		return false
	}
	return p != ".." && !strings.HasPrefix(p, "../") && !strings.Contains(p, ":")
}

func validate(c *Doc, fsys fs.FS) error {
	if c.SchemaVersion != SchemaVersion {
		return fmt.Errorf("agentkit: catalog schemaVersion %d is not supported", c.SchemaVersion)
	}
	if len(c.Components) == 0 {
		return errors.New("agentkit: catalog has no components")
	}
	ids := map[string]bool{}
	for _, comp := range c.Components {
		if comp.ID == "" {
			return errors.New("agentkit: component with an empty id")
		}
		if ids[comp.ID] {
			return fmt.Errorf("agentkit: duplicate component id %q", comp.ID)
		}
		ids[comp.ID] = true
		if err := validateComponent(comp, fsys); err != nil {
			return err
		}
	}
	return nil
}

func validateComponent(comp Component, fsys fs.FS) error {
	if err := validateInstall(comp); err != nil {
		return err
	}
	if !safeRel(comp.Starter) {
		return fmt.Errorf("agentkit: component %q has an unsafe starter path %q", comp.ID, comp.Starter)
	}
	if _, err := fs.Stat(fsys, comp.Starter); err != nil {
		return fmt.Errorf("agentkit: component %q starter file is missing: %w", comp.ID, err)
	}
	return validatePhases(comp)
}

func validateInstall(comp Component) error {
	if comp.Install.Target != TargetProject && comp.Install.Target != TargetClaudeProjectMemory {
		return fmt.Errorf("agentkit: component %q has an unknown install target %q", comp.ID, comp.Install.Target)
	}
	if comp.Install.Mode != ModeAddIfMissing {
		return fmt.Errorf("agentkit: component %q has an unknown install mode %q", comp.ID, comp.Install.Mode)
	}
	if !safeRel(comp.Install.Path) {
		return fmt.Errorf("agentkit: component %q has an unsafe install path %q", comp.ID, comp.Install.Path)
	}
	return nil
}

func validatePhases(comp Component) error {
	phases := map[string]bool{}
	for _, ph := range comp.Phases {
		if ph.ID == "" || ph.Title == "" {
			return fmt.Errorf("agentkit: component %q has a phase with an empty id or title", comp.ID)
		}
		if phases[ph.ID] {
			return fmt.Errorf("agentkit: component %q has a duplicate phase id %q", comp.ID, ph.ID)
		}
		phases[ph.ID] = true
	}
	return nil
}

func (c *Doc) Component(id string) (Component, bool) {
	for _, comp := range c.Components {
		if comp.ID == id {
			return comp, true
		}
	}
	return Component{}, false
}

func (c *Doc) Phases() []Phase {
	comp, ok := c.Component(MonoSkillID)
	if !ok {
		return nil
	}
	return append([]Phase(nil), comp.Phases...)
}

func Starter(id string) ([]byte, error) {
	cat, err := Catalog()
	if err != nil {
		return nil, err
	}
	return starterOf(cat, id)
}

func starterOf(cat *Doc, id string) ([]byte, error) {
	comp, ok := cat.Component(id)
	if !ok {
		return nil, fmt.Errorf("agentkit: unknown component %q", id)
	}
	return fs.ReadFile(starterFS, comp.Starter)
}

func Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])[:12]
}

func StarterDigest(id string) (string, error) {
	b, err := Starter(id)
	if err != nil {
		return "", err
	}
	return Digest(b), nil
}

var goos = runtime.GOOS

func Home() string {
	if goos == "windows" && os.Getenv("SIGMASHAKE_TEST_DIR") == "" {
		if d := os.Getenv("USERPROFILE"); d != "" {
			return d
		}
	}
	return config.Home()
}

func TildePath(p string) string {
	home := Home()
	if home == "" {
		return p
	}
	rel, err := filepath.Rel(filepath.Clean(home), filepath.Clean(p))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return p
	}
	if rel == "." {
		return "~"
	}
	return "~/" + filepath.ToSlash(rel)
}

func ClaudeConfigDir() string {
	sandboxed := testing.Testing() || os.Getenv("SIGMASHAKE_TEST_DIR") != ""
	return claudeConfigDir(Home(), os.Getenv("CLAUDE_CONFIG_DIR"), sandboxed)
}

func ProjectSlug(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return config.ClaudeProjectSlug(dir)
}

func MemoryDir(dir string) string {
	return memoryDir(ClaudeConfigDir(), dir)
}

func memoryDir(cfg, dir string) string {
	if cfg == "" || dir == "" {
		return ""
	}
	return filepath.Join(cfg, "projects", ProjectSlug(dir), "memory")
}

func claudeConfigDir(home, envDir string, sandboxed bool) string {
	if envDir != "" && (!sandboxed || within(home, envDir)) {
		return envDir
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".claude")
}

func within(root, p string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(p))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

type Options struct {
	ProjectDir      string
	ClaudeConfigDir string
	SkipProject     bool
	DryRun          bool
}

type Result struct {
	ID     string
	Status string
	Path   string
	Rel    string
	Target string
	Err    error
}

func Install(opts Options) ([]Result, error) {
	cat, err := Catalog()
	if err != nil {
		return nil, err
	}
	return install(cat, opts), nil
}

func install(cat *Doc, opts Options) []Result {
	out := make([]Result, 0, len(cat.Components))
	for _, comp := range cat.Components {
		r := Result{ID: comp.ID, Rel: comp.Install.Path, Target: comp.Install.Target}
		target, ok := targetPath(comp, opts)
		if !ok {
			r.Status = StatusSkipped
			out = append(out, r)
			continue
		}
		r.Path = target
		body, err := starterOf(cat, comp.ID)
		if err != nil {
			r.Status, r.Err = StatusError, err
			out = append(out, r)
			continue
		}
		r.Status, r.Err = addIfMissing(target, body, opts.DryRun)
		out = append(out, r)
		if comp.Kind == KindSkill {
			out = append(out, installSkillTree(comp, target, opts.DryRun)...)
		}
	}
	return out
}

func installSkillTree(comp Component, target string, dryRun bool) []Result {
	root := path.Dir(comp.Starter)
	var out []Result
	err := fs.WalkDir(starterFS, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || p == comp.Starter {
			return err
		}
		rel := strings.TrimPrefix(p, root+"/")
		r := Result{ID: comp.ID + ":" + rel, Target: comp.Install.Target, Rel: path.Join(path.Dir(comp.Install.Path), rel)}
		if !safeRel(rel) {
			r.Status, r.Err = StatusError, fmt.Errorf("agentkit: unsafe skill file path %q", rel)
			out = append(out, r)
			return nil
		}
		r.Path = filepath.Join(filepath.Dir(target), filepath.FromSlash(rel))
		body, err := fs.ReadFile(starterFS, p)
		if err != nil {
			r.Status, r.Err = StatusError, err
		} else {
			r.Status, r.Err = addIfMissing(r.Path, body, dryRun)
		}
		out = append(out, r)
		return nil
	})
	if err != nil {
		out = append(out, Result{ID: comp.ID + ":tree", Status: StatusError, Err: err})
	}
	return out
}

func targetPath(comp Component, opts Options) (string, bool) {
	rel := filepath.FromSlash(comp.Install.Path)
	switch comp.Install.Target {
	case TargetProject:
		if opts.SkipProject || opts.ProjectDir == "" {
			return "", false
		}
		return filepath.Join(opts.ProjectDir, rel), true
	case TargetClaudeProjectMemory:
		if opts.ClaudeConfigDir == "" || opts.ProjectDir == "" {
			return "", false
		}
		return filepath.Join(memoryDir(opts.ClaudeConfigDir, opts.ProjectDir), rel), true
	}
	return "", false
}

func addIfMissing(target string, body []byte, dryRun bool) (string, error) {
	if _, err := os.Lstat(target); err == nil {
		return StatusKept, nil
	}
	if dryRun {
		return StatusWouldCreate, nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return StatusError, err
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return StatusKept, nil
		}
		return StatusError, err
	}
	if _, err := f.Write(body); err != nil {
		_ = f.Close()
		_ = os.Remove(target)
		return StatusError, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(target)
		return StatusError, err
	}
	return StatusCreated, nil
}
