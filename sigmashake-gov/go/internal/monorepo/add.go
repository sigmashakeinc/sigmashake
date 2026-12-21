package monorepo

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type AddOptions struct {
	Start string
	Kind  string
	Name  string
}

const (
	rootPackageRel  = "package.json"
	verifyScriptRel = "scripts/verify.ts"
	structureRel    = "STRUCTURE.md"
	goWorkRel       = "go.work"
	agentTmplPath   = "agent/principal-engineer.md.tmpl"
)

var pluginScripts = map[string]string{
	"test":      "bun test",
	"build":     "ssg plugins build",
	"dev":       "ssg plugins build",
	"typecheck": "bun build ./src/app.js --target=browser --no-bundle --outdir=dist/.typecheck",
}

type regEdit struct {
	rel  string
	data []byte
}

func readOptional(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

func agentFileRel(slug string) string {
	return ".claude/agents/" + slug + "-principal-engineer.md"
}

type addPlan struct {
	k         Kind
	slug      string
	root      string
	target    string
	agentPath string
	data      projectTemplateData
	files     []outFile
	agent     []byte
	edits     []regEdit
}

func addCheckArgs(opts AddOptions) (Kind, error) {
	k, err := kindByID(opts.Kind)
	if err != nil {
		return k, err
	}
	if err := ValidateName(opts.Name); err != nil {
		return k, err
	}
	if k.ID == "ssg-plugin" && len(opts.Name) < 2 {
		return k, fmt.Errorf("invalid name %q. A plugin name needs 2 to 40 characters", opts.Name)
	}
	return k, nil
}

func addCheckFree(root string, m *Manifest, slug string) (string, string, error) {
	if m.hasProject(slug) {
		return "", "", fmt.Errorf("project %q is already in %s. Choose another name", slug, ManifestRel)
	}
	target := filepath.Join(root, slug)
	if pathExists(target) {
		return "", "", fmt.Errorf("%s already exists. Choose another name, or move that directory away", target)
	}
	agentPath := filepath.Join(root, filepath.FromSlash(agentFileRel(slug)))
	if pathExists(agentPath) {
		return "", "", fmt.Errorf("%s already exists. Choose another name, or move that file away", agentPath)
	}
	return target, agentPath, nil
}

func addTemplateData(m *Manifest, k Kind, slug string) projectTemplateData {
	repo := RepoData{Name: m.Name, Slug: m.Slug, ModulePrefix: m.ModulePrefix}
	if repo.ModulePrefix == "" {
		repo.ModulePrefix = "example.com/" + repo.Slug
	}
	port := 0
	if k.ID == "bun-service" {
		port = 7100 + m.countKind("bun-service")
	}
	return projectTemplateData{Repo: repo, Project: newProjectData(repo, k, slug, port)}
}

func addRenderKind(fsys fs.FS, k Kind, data projectTemplateData, slug string) ([]outFile, error) {
	if k.ID == "ssg-plugin" {
		return nil, nil
	}
	files, err := renderKindTree(fsys, k.ID, data, slug)
	if err != nil {
		return nil, err
	}
	if err := checkKindScripts(files, slug); err != nil {
		return nil, err
	}
	return files, nil
}

func addBuildPlan(fsys fs.FS, opts AddOptions) (*addPlan, error) {
	k, err := addCheckArgs(opts)
	if err != nil {
		return nil, err
	}
	slug := opts.Name
	root, err := FindRoot(opts.Start)
	if err != nil {
		return nil, err
	}
	m, err := loadManifest(root)
	if err != nil {
		return nil, err
	}
	target, agentPath, err := addCheckFree(root, m, slug)
	if err != nil {
		return nil, err
	}
	p := &addPlan{k: k, slug: slug, root: root, target: target, agentPath: agentPath}
	p.data = addTemplateData(m, k, slug)
	if p.files, err = addRenderKind(fsys, k, p.data, slug); err != nil {
		return nil, err
	}
	if p.agent, err = renderFile(fsys, agentTmplPath, p.data); err != nil {
		return nil, err
	}
	if p.edits, err = planRegistries(root, k, slug, agentFileRel(slug)); err != nil {
		return nil, err
	}
	return p, nil
}

func addWritePlan(fsys fs.FS, deps Deps, p *addPlan) error {
	if p.k.ID == "ssg-plugin" {
		if err := addPlugin(fsys, deps, p.target, p.slug, p.data); err != nil {
			return err
		}
	} else if err := writeFiles(p.target, p.files); err != nil {
		return fmt.Errorf("writing %s: %w", p.target, err)
	}
	if err := writeAtomic(p.agentPath, p.agent, 0o644, false); err != nil {
		return err
	}
	for _, e := range p.edits {
		path := filepath.Join(p.root, filepath.FromSlash(e.rel))
		if err := writeAtomic(path, e.data, existingMode(path), true); err != nil {
			return fmt.Errorf("updating %s: %w", path, err)
		}
	}
	return nil
}

func AddProject(fsys fs.FS, deps Deps, opts AddOptions, out, errOut io.Writer) error {
	p, err := addBuildPlan(fsys, opts)
	if err != nil {
		return err
	}
	if err := addWritePlan(fsys, deps, p); err != nil {
		return err
	}
	fmt.Fprintf(out, "Added %s %q at %s\n", p.k.ID, p.slug, p.target)
	fmt.Fprintln(out, "\nNext steps:")
	if p.k.Workspace {
		fmt.Fprintln(out, "  bun install")
	}
	fmt.Fprintf(out, "  bun run %s:test\n", p.slug)
	return nil
}

func existingMode(path string) fs.FileMode {
	if st, err := os.Stat(path); err == nil {
		return st.Mode().Perm()
	}
	return 0o644
}

func checkKindScripts(files []outFile, slug string) error {
	for _, f := range files {
		if f.Path != "package.json" {
			continue
		}
		missing, err := missingScripts(f.Data)
		if err != nil {
			return fmt.Errorf("the package.json of the kind template is not valid: %w", err)
		}
		if len(missing) > 0 {
			return fmt.Errorf("the package.json of the kind template lacks the scripts: %s", strings.Join(missing, ", "))
		}
		return nil
	}
	return fmt.Errorf("the kind template for %q has no package.json", slug)
}

func addReadRel(root, rel string) ([]byte, string, error) {
	p := filepath.Join(root, filepath.FromSlash(rel))
	b, err := readOptional(p)
	return b, p, err
}

func addPlanPackage(root string, k Kind, slug string) (regEdit, error) {
	pkg, p, err := addReadRel(root, rootPackageRel)
	if err != nil {
		return regEdit{}, err
	}
	_, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(verifyScriptRel)))
	newPkg, err := editRootPackage(pkg, slug, k.Workspace, statErr == nil)
	if err != nil {
		return regEdit{}, fmt.Errorf("%s: %w", p, err)
	}
	if newPkg, err = addRootDevDeps(newPkg, rootDevDeps[k.ID]); err != nil {
		return regEdit{}, fmt.Errorf("%s: %w", p, err)
	}
	if newPkg, err = addRootTrusted(newPkg, rootTrusted[k.ID]); err != nil {
		return regEdit{}, fmt.Errorf("%s: %w", p, err)
	}
	return regEdit{rootPackageRel, newPkg}, nil
}

func addPlanTeam(root string, k Kind, slug, agentRel string) (regEdit, error) {
	tr, p, err := addReadRel(root, TeamRegistryRel)
	if err != nil {
		return regEdit{}, err
	}
	newTr, err := editTeamRegistry(tr, teamProduct{
		Slug:              slug,
		Kind:              k.ID,
		PrincipalEngineer: slug + "-principal-engineer",
		AgentFile:         agentRel,
		Description:       k.Title + ": " + slug,
	})
	if err != nil {
		return regEdit{}, fmt.Errorf("%s: %w", p, err)
	}
	return regEdit{TeamRegistryRel, newTr}, nil
}

func addPlanManifest(root string, k Kind, slug string) (regEdit, error) {
	mf, p, err := addReadRel(root, ManifestRel)
	if err != nil {
		return regEdit{}, err
	}
	newMf, err := editManifest(mf, ManifestProject{Slug: slug, Kind: k.ID})
	if err != nil {
		return regEdit{}, fmt.Errorf("%s: %w", p, err)
	}
	return regEdit{ManifestRel, newMf}, nil
}

func planRegistries(root string, k Kind, slug, agentRel string) ([]regEdit, error) {
	pkg, err := addPlanPackage(root, k, slug)
	if err != nil {
		return nil, err
	}
	edits := []regEdit{pkg}

	if k.GoWork {
		gw, _, err := addReadRel(root, goWorkRel)
		if err != nil {
			return nil, err
		}
		edits = append(edits, regEdit{goWorkRel, editGoWork(gw, slug)})
	}

	st, _, err := addReadRel(root, structureRel)
	if err != nil {
		return nil, err
	}
	edits = append(edits, regEdit{structureRel, editStructure(st, slug, k.Title, slug)})

	team, err := addPlanTeam(root, k, slug, agentRel)
	if err != nil {
		return nil, err
	}
	mf, err := addPlanManifest(root, k, slug)
	if err != nil {
		return nil, err
	}
	return append(edits, team, mf), nil
}

func addPlugin(fsys fs.FS, deps Deps, target, slug string, data projectTemplateData) error {
	if deps.PluginInit == nil {
		return errors.New("the plugin scaffold is not available in this build of ssg")
	}
	if err := deps.PluginInit(target, slug); err != nil {
		return err
	}
	if st, err := fs.Stat(fsys, "kinds/ssg-plugin"); err == nil && st.IsDir() {
		files, err := renderKindTree(fsys, "ssg-plugin", data, slug)
		if err != nil {
			return err
		}
		for _, f := range files {
			p := filepath.Join(target, filepath.FromSlash(f.Path))
			if pathExists(p) {
				continue
			}
			if err := writeAtomic(p, f.Data, f.Mode, false); err != nil {
				return err
			}
		}
	}
	return ensurePluginScripts(target, slug)
}

func ensurePluginScripts(target, slug string) error {
	p := filepath.Join(target, "package.json")
	raw, err := readOptional(p)
	if err != nil {
		return err
	}
	if raw == nil {
		raw = []byte(`{"name":"` + slug + `","version":"0.1.0","private":true}`)
	}
	out, err := addScripts(raw, pluginScripts)
	if err != nil {
		return fmt.Errorf("%s: %w", p, err)
	}
	return writeAtomic(p, out, 0o644, true)
}
