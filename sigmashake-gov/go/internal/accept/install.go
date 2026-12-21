package accept

import (
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

const ReasonInstall = "sigmashake-install"

const (
	installMaxCmd  = 1024
	installMaxPkgs = 16
	maxInstallText = 240
)

const (
	installShapeA = "A"
	installShapeB = "B"
)

var (
	installDirRe    = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`)
	installWinDirRe = regexp.MustCompile(`^/[a-z](?:/[A-Za-z0-9._-]+)+$`)
	installSlugRe   = regexp.MustCompile(`^sigmashake-[a-z0-9][a-z0-9-]*$`)
	installWtRe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	installPkgRe    = regexp.MustCompile(`^@sigmashake/[a-z0-9][a-z0-9._-]*(?:@[0-9A-Za-z.^~*+-]+)?$`)
	installDescRe   = regexp.MustCompile(`^(?:Install|Reinstall|Add|Update|Sync|Refresh|Restore|Check|Download|Load|Verify)(?: [A-Za-z0-9,]+)+$`)
)

var installFlags = map[string]bool{"-d": true, "--dev": true, "-D": true, "-E": true, "--exact": true}

type installCmd struct {
	shape string
	dir   string
	slug  string
	pkgs  []string
	text  string
}

func parseInstall(cmd string) (installCmd, bool) {
	return parseInstallFor(cmd, runtime.GOOS == "windows")
}

func parseInstallFor(cmd string, windows bool) (installCmd, bool) {
	tok, ok := installTokens(cmd)
	if !ok {
		return installCmd{}, false
	}
	dir, slug, ok := installDirOf(tok[1], windows)
	if !ok {
		return installCmd{}, false
	}
	shape, pkgs, ok := installShapeOf(tok[4:])
	if !ok {
		return installCmd{}, false
	}
	return installCmd{shape: shape, dir: dir, slug: slug, pkgs: pkgs, text: cmd}, true
}

func installTokens(cmd string) ([]string, bool) {
	if cmd == "" || len(cmd) > installMaxCmd || !printableASCII(cmd) {
		return nil, false
	}
	tok := strings.Split(cmd, " ")
	if slices.Contains(tok, "") {
		return nil, false
	}
	if len(tok) < 5 || tok[0] != "cd" || tok[2] != "&&" || tok[3] != "bun" {
		return nil, false
	}
	return tok, true
}

func printableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

func installDirOf(dir string, windows bool) (canon, slug string, ok bool) {
	if windows {
		return installDirWindows(dir)
	}
	if !installDirRe.MatchString(dir) || path.Clean(dir) != dir {
		return "", "", false
	}
	slug = path.Base(dir)
	return dir, slug, installSlugRe.MatchString(slug)
}

func installDirWindows(dir string) (canon, slug string, ok bool) {
	if !installWinDirRe.MatchString(dir) {
		return "", "", false
	}
	parts := strings.Split(dir[3:], "/")
	for _, p := range parts {
		if p == "." || p == ".." || strings.HasSuffix(p, ".") || winReservedName(p) {
			return "", "", false
		}
	}
	slug = parts[len(parts)-1]
	if !installSlugRe.MatchString(slug) {
		return "", "", false
	}
	return strings.ToUpper(dir[1:2]) + `:\` + strings.Join(parts, `\`), slug, true
}

func winReservedName(part string) bool {
	base, _, _ := strings.Cut(part, ".")
	switch b := strings.ToUpper(base); b {
	case "CON", "PRN", "AUX", "NUL":
		return true
	default:
		return len(b) == 4 && (strings.HasPrefix(b, "COM") || strings.HasPrefix(b, "LPT")) && b[3] >= '1' && b[3] <= '9'
	}
}

func installShapeOf(rest []string) (shape string, pkgs []string, ok bool) {
	if isBareInstall(rest) {
		return installShapeA, nil, true
	}
	if rest[0] != "add" && rest[0] != "install" {
		return "", nil, false
	}
	i := 1
	for i < len(rest) && installFlags[rest[i]] {
		i++
	}
	pkgs = rest[i:]
	if len(pkgs) == 0 || len(pkgs) > installMaxPkgs || !allInstallPkgs(pkgs) {
		return "", nil, false
	}
	return installShapeB, pkgs, true
}

func isBareInstall(rest []string) bool {
	if len(rest) == 0 || rest[0] != "install" {
		return false
	}
	return len(rest) == 1 || (len(rest) == 2 && rest[1] == "--frozen-lockfile")
}

func allInstallPkgs(pkgs []string) bool {
	for _, p := range pkgs {
		if !installPkgRe.MatchString(p) {
			return false
		}
	}
	return true
}

func installRootOK(root, parent string) bool {
	root = cleanRoot(root)
	if root == "" || !filepath.IsAbs(root) || !filepath.IsAbs(parent) || filepath.Clean(parent) != parent {
		return false
	}
	if parent == root {
		return true
	}
	if filepath.Dir(parent) != filepath.Dir(root) {
		return false
	}
	fam := filepath.Base(root)
	if i := strings.IndexByte(fam, '.'); i > 0 {
		fam = fam[:i]
	}
	name := filepath.Base(parent)
	if name == fam {
		return true
	}
	wt, found := strings.CutPrefix(name, fam+".")
	return found && installWtRe.MatchString(wt)
}

func cleanRoot(root string) string {
	root = filepath.Clean(root)
	if v := filepath.VolumeName(root); len(v) == 2 && v[1] == ':' {
		return strings.ToUpper(v) + root[2:]
	}
	return root
}

func installCommandOf(d Decision) (string, bool) {
	if !egressKindOK(d) {
		return "", false
	}
	rows := strings.Split(d.Text, "\n")
	q, width := questionRow(rows)
	if d.Cols > 0 {
		if width > d.Cols {
			return "", false
		}
		width = d.Cols
	}
	if q < 0 || width < minWidth {
		return "", false
	}
	header, body, _, ok := dialogBody(rows, q, plainHookText)
	if !ok || !shellHeaderRe.MatchString(header) {
		return "", false
	}
	return bashLine(body, width, installDescRe)
}

type installPass struct {
	keys   string
	label  string
	detail string
}

func (w *acceptWork) tryInstall(d Decision) (passed, ok bool) {
	e := w.e
	pass := w.installCandidate(d)
	if pass == nil {
		return false, true
	}
	d2, ok := e.look(w.ctx, w.t, w.v, w.start)
	if !ok {
		return false, false
	}
	if dialogChanged(d, d2) {
		e.skip(w.ctx, w.v, skipInfo{reason: SkipDialogChanged, label: d.Label, excerpt: d.Excerpt, retry: retryShort,
			path: d.AskPath, marker: d.AskMarker})
		return false, false
	}
	w.install = pass
	return true, true
}

func (w *acceptWork) installEligible(d Decision) bool {
	return w.e.cfg.InstallRoot != nil && !d.Risky && !d.rescued && plainYesDialog(d) && !riskyText(d.Text)
}

func (w *acceptWork) installCandidate(d Decision) *installPass {
	if !w.installEligible(d) {
		return nil
	}
	keys, label, plain := plainYes(d)
	if !plain {
		return nil
	}
	root := w.e.cfg.InstallRoot()
	cmd, readable := installCommandOf(d)
	if root == "" || !readable {
		return nil
	}
	c, isInstall := parseInstall(cmd)
	if !isInstall || checkInstall(w.ctx, w.e.installIO, root, c) != "" {
		return nil
	}
	return &installPass{keys: keys, label: label, detail: "shape " + c.shape + ": " + truncate(c.text, maxInstallText)}
}

func plainHookText(squeezed string, _ bool) bool {
	if squeezed == "" || len(squeezed) > 4*installMaxCmd {
		return false
	}
	for i := 0; i < len(squeezed); i++ {
		if c := squeezed[i]; c < 0x21 || c > 0x7e {
			return false
		}
	}
	return true
}
