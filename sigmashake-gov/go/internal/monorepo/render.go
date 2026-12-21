package monorepo

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"text/template"
)

//go:embed all:templates
var embeddedFS embed.FS

var templateFS fs.FS = mustSub(embeddedFS, "templates")

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

type RepoData struct {
	Name         string
	Slug         string
	ModulePrefix string
}

type ProjectData struct {
	Slug      string
	Name      string
	Kind      string
	Title     string
	Module    string
	Ident     string
	EnvPrefix string
	Port      int
}

type rootData struct {
	Repo RepoData
}

type projectTemplateData struct {
	Repo    RepoData
	Project ProjectData
}

type outFile struct {
	Path string
	Data []byte
	Mode fs.FileMode
}

const (
	tmplSuffix = ".tmpl"
	slugToken  = "__slug__"

	claudeAliasDir = "_claude"
	claudeDir      = ".claude"
	aliasDir       = "_sigmashake"
	aliasReal      = ".sigmashake"
)

var firstSegmentAliases = map[string]string{
	aliasDir:       aliasReal,
	claudeAliasDir: claudeDir,
}

var nonIdentRE = regexp.MustCompile(`[^a-z0-9]`)

func newProjectData(repo RepoData, k Kind, slug string, port int) ProjectData {
	return ProjectData{
		Slug:      slug,
		Name:      slug,
		Kind:      k.ID,
		Title:     k.Title,
		Module:    repo.ModulePrefix + "/" + slug,
		Ident:     nonIdentRE.ReplaceAllString(slug, ""),
		EnvPrefix: strings.ToUpper(strings.ReplaceAll(slug, "-", "_")),
		Port:      port,
	}
}

func renderString(name, text string, data any) ([]byte, error) {
	t, err := template.New(name).Option("missingkey=error").Parse(text)
	if err != nil {
		return nil, fmt.Errorf("template %s: %w", name, err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("template %s: %w", name, err)
	}
	return buf.Bytes(), nil
}

func outPath(rel, slug string) (string, error) {
	segs := strings.Split(rel, "/")
	for i, s := range segs {
		if slug != "" {
			s = strings.ReplaceAll(s, slugToken, slug)
		}
		if i == 0 {
			if real, ok := firstSegmentAliases[s]; ok {
				s = real
			}
		}
		if i == len(segs)-1 {
			s = strings.TrimSuffix(s, tmplSuffix)
		}
		segs[i] = s
	}
	out := strings.Join(segs, "/")
	if err := checkRelPath(out); err != nil {
		return "", fmt.Errorf("template path %q: %w", rel, err)
	}
	return out, nil
}

func checkRelPath(p string) error {
	if p == "" || path.IsAbs(p) || strings.ContainsAny(p, "\\:") {
		return fmt.Errorf("unsafe output path %q", p)
	}
	for _, s := range strings.Split(p, "/") {
		if s == "" || s == "." || s == ".." {
			return fmt.Errorf("unsafe output path %q", p)
		}
	}
	return nil
}

func fileMode(data []byte) fs.FileMode {
	if bytes.HasPrefix(data, []byte("#!")) {
		return 0o755
	}
	return 0o644
}

func renderTree(fsys fs.FS, root string, data any, slug string) ([]outFile, error) {
	if st, err := fs.Stat(fsys, root); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("template tree %q is missing from this build of ssg", root)
	}
	var files []outFile
	err := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if d.IsDir() {
			return nil
		}
		f, err := renderTreeFile(fsys, root, p, data, slug)
		if err != nil {
			return err
		}
		files = append(files, f)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

func renderTreeFile(fsys fs.FS, root, p string, data any, slug string) (outFile, error) {
	out, err := outPath(strings.TrimPrefix(p, root+"/"), slug)
	if err != nil {
		return outFile{}, err
	}
	raw, err := fs.ReadFile(fsys, p)
	if err != nil {
		return outFile{}, err
	}
	if strings.HasSuffix(p, tmplSuffix) {
		if raw, err = renderString(p, string(raw), data); err != nil {
			return outFile{}, err
		}
	}
	return outFile{Path: out, Data: raw, Mode: fileMode(raw)}, nil
}

const kindSharedTree = "kind-shared"

func renderKindTree(fsys fs.FS, kindID string, data any, slug string) ([]outFile, error) {
	files, err := renderTree(fsys, "kinds/"+kindID, data, slug)
	if err != nil {
		return nil, err
	}
	if st, err := fs.Stat(fsys, kindSharedTree); err != nil || !st.IsDir() {
		return files, nil
	}
	shared, err := renderTree(fsys, kindSharedTree, data, slug)
	if err != nil {
		return nil, err
	}
	return mergeFiles(shared, files...), nil
}

func renderFile(fsys fs.FS, p string, data any) ([]byte, error) {
	raw, err := fs.ReadFile(fsys, p)
	if err != nil {
		return nil, fmt.Errorf("template %q is missing from this build of ssg", p)
	}
	return renderString(p, string(raw), data)
}

func mergeFiles(base []outFile, extra ...outFile) []outFile {
	idx := make(map[string]int, len(base))
	for i, f := range base {
		idx[f.Path] = i
	}
	for _, f := range extra {
		if i, ok := idx[f.Path]; ok {
			base[i] = f
			continue
		}
		idx[f.Path] = len(base)
		base = append(base, f)
	}
	return base
}
