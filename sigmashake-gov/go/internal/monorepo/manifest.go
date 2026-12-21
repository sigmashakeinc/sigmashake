package monorepo

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/monorepo/toolchain"
)

const ManifestRel = ".sigmashake/mono.json"

const manifestSchema = 1

type Manifest struct {
	Schema       int               `json:"schema"`
	Name         string            `json:"name"`
	Slug         string            `json:"slug"`
	ModulePrefix string            `json:"modulePrefix"`
	Projects     []ManifestProject `json:"projects"`
}

type ManifestProject struct {
	Slug string `json:"slug"`
	Kind string `json:"kind"`
}

var nameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

func ValidateName(name string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("invalid name %q. Use 1 to 40 characters: a lowercase letter first, then lowercase letters, digits, or dashes", name)
	}
	return nil
}

func manifestPath(root string) string {
	return filepath.Join(root, filepath.FromSlash(ManifestRel))
}

func FindRoot(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if st, err := os.Stat(manifestPath(dir)); err == nil && !st.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no %s found in %s or any parent directory. "+
				"Run this command inside a repo that `ssg mono new <dir>` created", ManifestRel, start)
		}
		dir = parent
	}
}

func loadManifest(root string) (*Manifest, error) {
	data, err := os.ReadFile(manifestPath(root))
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", manifestPath(root), err)
	}
	if m.Schema != manifestSchema {
		return nil, fmt.Errorf("%s has schema %d. This ssg supports schema %d. Run `ssg update`", manifestPath(root), m.Schema, manifestSchema)
	}
	return &m, nil
}

func (m *Manifest) hasProject(slug string) bool {
	for _, p := range m.Projects {
		if p.Slug == slug {
			return true
		}
	}
	return false
}

func (m *Manifest) countKind(kind string) int {
	n := 0
	for _, p := range m.Projects {
		if p.Kind == kind {
			n++
		}
	}
	return n
}

func marshalManifest(m *Manifest) ([]byte, error) {
	if m.Projects == nil {
		m.Projects = []ManifestProject{}
	}
	b, err := marshalRaw(m)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, b, "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func editManifest(data []byte, p ManifestProject) ([]byte, error) {
	o, err := parseJobj(data)
	if err != nil {
		return nil, err
	}
	if _, err := o.appendToArray("projects", p); err != nil {
		return nil, err
	}
	return o.marshal()
}

type teamProduct struct {
	Slug              string `json:"slug"`
	Kind              string `json:"kind"`
	PrincipalEngineer string `json:"principalEngineer"`
	AgentFile         string `json:"agentFile"`
	Description       string `json:"description"`
}

const TeamRegistryRel = "shared/agent-config/team-registry.json"

const defaultTeamRegistry = `{"schema":1,"defaultDispatcher":"monorepo-team-lead","products":[]}`

func editTeamRegistry(data []byte, p teamProduct) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte(defaultTeamRegistry)
	}
	o, err := parseJobj(data)
	if err != nil {
		return nil, err
	}
	if _, err := o.appendToArray("products", p); err != nil {
		return nil, err
	}
	return o.marshal()
}

var scriptActions = []string{"test", "build", "dev", "typecheck"}

func rootScriptCommand(slug, action string) string {
	return "bun run --cwd " + slug + " " + action
}

func verifyScriptCommand(slug string) string {
	return "bun scripts/verify.ts " + slug
}

func editRootPackage(data []byte, slug string, workspace, hasVerify bool) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte(`{"private":true}`)
	}
	o, err := parseJobj(data)
	if err != nil {
		return nil, err
	}
	if workspace {
		if err := manifestAddWorkspace(o, slug); err != nil {
			return nil, err
		}
	}
	scripts, err := o.subObject("scripts")
	if err != nil {
		return nil, err
	}
	if err := manifestAddRootScripts(scripts, slug, hasVerify); err != nil {
		return nil, err
	}
	if err := o.setSub("scripts", scripts); err != nil {
		return nil, err
	}
	return o.marshal()
}

func manifestAddWorkspace(o *jobj, slug string) error {
	if raw, ok := o.get("workspaces"); ok && !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		return errors.New(`package.json "workspaces" must be an array of strings`)
	}
	_, err := o.appendToArray("workspaces", slug)
	return err
}

func manifestSetMissing(o *jobj, key, value string) error {
	if _, exists := o.get(key); exists {
		return nil
	}
	raw, err := marshalRaw(value)
	if err != nil {
		return err
	}
	o.set(key, raw)
	return nil
}

func manifestAddRootScripts(scripts *jobj, slug string, hasVerify bool) error {
	for _, a := range scriptActions {
		if err := manifestSetMissing(scripts, slug+":"+a, rootScriptCommand(slug, a)); err != nil {
			return err
		}
	}
	if !hasVerify {
		return nil
	}
	return manifestSetMissing(scripts, slug+":verify", verifyScriptCommand(slug))
}

func addRootDevDeps(data []byte, deps []devDep) ([]byte, error) {
	if len(deps) == 0 {
		return data, nil
	}
	o, err := parseJobj(data)
	if err != nil {
		return nil, err
	}
	dev, err := o.subObject("devDependencies")
	if err != nil {
		return nil, err
	}
	for _, d := range deps {
		if _, exists := dev.get(d.name); exists {
			continue
		}
		raw, err := marshalRaw(d.version)
		if err != nil {
			return nil, err
		}
		dev.set(d.name, raw)
	}
	if err := o.setSub("devDependencies", dev); err != nil {
		return nil, err
	}
	return o.marshal()
}

func addRootTrusted(data []byte, names []string) ([]byte, error) {
	if len(names) == 0 {
		return data, nil
	}
	o, err := parseJobj(data)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if _, err := o.appendToArray("trustedDependencies", name); err != nil {
			return nil, err
		}
	}
	return o.marshal()
}

func missingScripts(data []byte) ([]string, error) {
	o, err := parseJobj(data)
	if err != nil {
		return nil, err
	}
	scripts, err := o.subObject("scripts")
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, a := range scriptActions {
		if _, ok := scripts.get(a); !ok {
			missing = append(missing, a)
		}
	}
	return missing, nil
}

func addScripts(data []byte, cmds map[string]string) ([]byte, error) {
	o, err := parseJobj(data)
	if err != nil {
		return nil, err
	}
	scripts, err := o.subObject("scripts")
	if err != nil {
		return nil, err
	}
	for _, a := range scriptActions {
		if _, ok := scripts.get(a); ok {
			continue
		}
		raw, err := marshalRaw(cmds[a])
		if err != nil {
			return nil, err
		}
		scripts.set(a, raw)
	}
	if err := o.setSub("scripts", scripts); err != nil {
		return nil, err
	}
	return o.marshal()
}

func structureBullet(slug, title, name string) string {
	return "- `" + slug + "/` — " + title + ": " + name
}

const structureTemplate = "# Structure\n\nOne bullet for each project.\n\n<structure>\n</structure>\n"

func editStructure(data []byte, slug, title, name string) []byte {
	text := string(data)
	if strings.TrimSpace(text) == "" {
		text = structureTemplate
	}
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	bullet := structureBullet(slug, title, name)
	end := -1
	for from := 0; from < len(text); {
		i := strings.Index(text[from:], "</structure>")
		if i < 0 {
			break
		}
		closeAt := from + i
		if start := strings.LastIndex(text[:closeAt], "<structure>"); start >= 0 {
			end = closeAt
			if strings.Contains(text[start:end], "- `"+slug+"/` — ") {
				return []byte(text)
			}
			break
		}
		from = closeAt + len("</structure>")
	}
	if end < 0 {
		if !strings.HasSuffix(text, "\n") {
			text += nl
		}
		return []byte(text + nl + "<structure>" + nl + bullet + nl + "</structure>" + nl)
	}
	head := text[:end]
	trimmed := strings.TrimRight(head, " \t\r\n")
	tail := head[len(trimmed):]
	if !strings.Contains(tail, "\n") {
		tail = nl
	}
	return []byte(trimmed + nl + bullet + tail + text[end:])
}

func editGoWork(data []byte, slug string) []byte {
	text := string(data)
	if strings.TrimSpace(text) == "" {
		return []byte("go " + toolchain.GoMinVersion + "\n\nuse ./" + slug + "\n")
	}
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	use := "./" + slug
	if manifestGoWorkListed(text, use) {
		return []byte(text)
	}
	if out, ok := manifestGoWorkInsert(text, use); ok {
		return []byte(out)
	}
	if !strings.HasSuffix(text, "\n") {
		text += nl
	}
	return []byte(text + nl + "use " + use + nl)
}

func manifestGoWorkListed(text, use string) bool {
	for _, line := range strings.Split(text, "\n") {
		for _, w := range strings.Fields(strings.TrimSpace(line)) {
			if strings.Trim(w, `"`) == use {
				return true
			}
		}
	}
	return false
}

func manifestGoWorkInsert(text, use string) (string, bool) {
	lines := strings.Split(text, "\n")
	inUse := false
	for i, line := range lines {
		t := strings.TrimSpace(strings.TrimRight(line, "\r"))
		switch {
		case !inUse && strings.HasPrefix(t, "use") && strings.HasSuffix(t, "("):
			inUse = true
		case inUse && t == ")":
			ins := "\t" + use
			if strings.HasSuffix(line, "\r") {
				ins += "\r"
			}
			lines = append(lines[:i], append([]string{ins}, lines[i:]...)...)
			return strings.Join(lines, "\n"), true
		}
	}
	return "", false
}
