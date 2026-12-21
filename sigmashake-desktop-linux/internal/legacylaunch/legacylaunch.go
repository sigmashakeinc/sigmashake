package legacylaunch

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var goos = runtime.GOOS

const electrobunMarker = "/desktop/electrobun/"

type Dirs struct {
	DataHome  string
	Apps      string
	Autostart string
	BackupDir string
	Now       func() time.Time
}

type Result struct {
	Changed []string
	Backups []string
}

func DefaultDirs() (Dirs, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Dirs{}, err
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	conf := os.Getenv("XDG_CONFIG_HOME")
	if conf == "" {
		conf = filepath.Join(home, ".config")
	}
	return Dirs{
		DataHome:  data,
		Apps:      filepath.Join(data, "applications"),
		Autostart: filepath.Join(conf, "autostart"),
		BackupDir: filepath.Join(home, ".sigmashake", "desktop-legacy-backup"),
		Now:       time.Now,
	}, nil
}

func Migrate(dirs Dirs, exe string) (Result, error) {
	var res Result
	if goos != "linux" {
		return res, nil
	}
	if exe == "" || !filepath.IsAbs(exe) {
		return res, fmt.Errorf("legacylaunch: executable path %q is not absolute", exe)
	}
	if dirs.Now == nil {
		dirs.Now = time.Now
	}
	var errs []error
	for _, dir := range []string{dirs.Apps, dirs.Autostart} {
		if dir == "" {
			continue
		}
		matches, _ := filepath.Glob(filepath.Join(globEscape(dir), "*.desktop"))
		for _, p := range matches {
			backup, changed, err := migrateFile(dirs, p, exe, dir == dirs.Apps)
			if err != nil {
				errs = append(errs, err)
			}
			if changed {
				res.Changed = append(res.Changed, p)
				res.Backups = append(res.Backups, backup)
			}
		}
	}
	return res, errors.Join(errs...)
}

func globEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(s)
}

func migrateFile(dirs Dirs, p, exe string, menu bool) (backup string, changed bool, err error) {
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() {
		return "", false, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", false, err
	}
	out, hit := rewrite(string(data), dirs.DataHome, exe)
	if !hit {
		return "", false, nil
	}
	if menu && hasVisibleTwin(filepath.Dir(p), p, exe) {
		out = setNoDisplay(out)
	}
	backup, err = backupThenWrite(dirs, p, menu, data, []byte(out), info.Mode().Perm())
	if err != nil {
		return "", false, err
	}
	return backup, true, nil
}

func backupThenWrite(dirs Dirs, p string, menu bool, data, out []byte, mode os.FileMode) (string, error) {
	if err := os.MkdirAll(dirs.BackupDir, 0o700); err != nil {
		return "", err
	}
	_ = syncDir(filepath.Dir(dirs.BackupDir))
	source := "autostart"
	if menu {
		source = "apps"
	}
	backup, err := writeBackup(dirs.BackupDir, filepath.Base(p), source, dirs.Now().Unix(), data)
	if err != nil {
		return "", err
	}
	if err := writeAtomic(p, out, mode); err != nil {
		return "", err
	}
	return backup, nil
}

const maxBackupTries = 100

func writeBackup(dir, base, source string, unix int64, data []byte) (string, error) {
	stem := fmt.Sprintf("%s.%s.%d", base, source, unix)
	for n := 0; n < maxBackupTries; n++ {
		name := stem + ".bak"
		if n > 0 {
			name = fmt.Sprintf("%s.%d.bak", stem, n)
		}
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, werr := f.Write(data)
		var serr error
		if werr == nil {
			serr = syncFile(f)
		}
		cerr := f.Close()
		if err := errors.Join(werr, serr, cerr); err != nil {
			os.Remove(path)
			return "", err
		}
		_ = syncDir(dir)
		return path, nil
	}
	return "", fmt.Errorf("legacylaunch: no free backup name for %s after %d tries", base, maxBackupTries)
}

func rewrite(content, dataHome, exe string) (string, bool) {
	lines := strings.Split(content, "\n")
	hit := false
	for i, ln := range lines {
		key, rest, ok := splitKey(ln)
		if !ok {
			continue
		}
		first, tail := firstToken(rest)
		if !isLegacy(first, dataHome) {
			continue
		}
		hit = true
		if key == "TryExec" {
			lines[i] = "TryExec=" + escapeValue(exe)
		} else {
			lines[i] = "Exec=" + quoteExec(exe) + tail
		}
	}
	return strings.Join(lines, "\n"), hit
}

func splitKey(ln string) (key, rest string, ok bool) {
	for _, k := range []string{"Exec", "TryExec"} {
		if !strings.HasPrefix(ln, k) {
			continue
		}
		after := strings.TrimLeft(ln[len(k):], " \t")
		if strings.HasPrefix(after, "=") {
			return k, strings.TrimLeft(after[1:], " \t"), true
		}
	}
	return "", "", false
}

func stringChar(raw string, i int) (c byte, width int) {
	if raw[i] == '\\' && i+1 < len(raw) {
		switch raw[i+1] {
		case '\\':
			return '\\', 2
		case 's':
			return ' ', 2
		case 'n':
			return '\n', 2
		case 't':
			return '\t', 2
		case 'r':
			return '\r', 2
		}
	}
	return raw[i], 1
}

func firstToken(v string) (first, tail string) {
	if strings.HasPrefix(v, `"`) {
		return quotedToken(v)
	}
	if i := strings.IndexAny(v, " \t"); i >= 0 {
		return v[:i], v[i:]
	}
	return v, ""
}

func quotedToken(v string) (first, tail string) {
	var out []byte
	for i := 1; i < len(v); {
		c, w := stringChar(v, i)
		i += w
		if c == '"' {
			return string(out), v[i:]
		}
		if c == '\\' {
			if n, nw, ok := quotingEscape(v, i); ok {
				out = append(out, n)
				i += nw
				continue
			}
		}
		out = append(out, c)
	}
	return string(out), ""
}

func quotingEscape(v string, i int) (c byte, width int, ok bool) {
	if i >= len(v) {
		return 0, 0, false
	}
	n, nw := stringChar(v, i)
	switch n {
	case '"', '`', '$', '\\':
		return n, nw, true
	}
	return 0, 0, false
}

func escapeValue(v string) string {
	return strings.NewReplacer(`\`, `\\`, " ", `\s`, "\n", `\n`, "\t", `\t`, "\r", `\r`).Replace(v)
}

func quoteExec(exe string) string {
	if strings.ContainsAny(exe, " \t\n\r\"'\\$`&;|()<>*?#~=%") {
		r := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", `$`, `\\$`, `%`, `%%`, "\n", `\n`, "\t", `\t`, "\r", `\r`)
		return `"` + r.Replace(exe) + `"`
	}
	return exe
}

func isLegacy(prog, dataHome string) bool {
	if !filepath.IsAbs(prog) || !strings.HasSuffix(prog, "/bin/launcher") {
		return false
	}
	ver := filepath.Join(filepath.Dir(filepath.Dir(prog)), "Resources", "version.json")
	if raw, err := os.ReadFile(ver); err == nil {
		var v struct {
			BaseURL string `json:"baseUrl"`
		}
		if json.Unmarshal(raw, &v) == nil {
			return strings.Contains(v.BaseURL, electrobunMarker)
		}
	}
	return dataHome != "" &&
		prog == filepath.Join(dataHome, "SigmaShakeDesktop", "bin", "launcher")
}

var (
	syncFile = func(f *os.File) error { return f.Sync() }
	syncDir  = func(dir string) error {
		d, err := os.Open(dir)
		if err != nil {
			return err
		}
		serr := d.Sync()
		return errors.Join(serr, d.Close())
	}
)

func writeAtomic(p string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(p), ".legacylaunch-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	var merr, serr error
	if werr == nil {
		merr = tmp.Chmod(mode)
	}
	if werr == nil && merr == nil {
		serr = syncFile(tmp)
	}
	cerr := tmp.Close()
	if err := errors.Join(werr, merr, serr, cerr); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, p); err != nil {
		os.Remove(name)
		return err
	}
	_ = syncDir(filepath.Dir(p))
	return nil
}

func inEntryGroup(lines []string, fn func(i int, ln string)) {
	in := false
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "[") {
			in = t == "[Desktop Entry]"
			continue
		}
		if in {
			fn(i, ln)
		}
	}
}

func resolvePath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

func boolKey(ln, key string) (match, hidden bool) {
	t := strings.TrimSpace(ln)
	if !strings.HasPrefix(t, key) {
		return false, false
	}
	after := t[len(key):]
	if after == "" || after[0] == ' ' || after[0] == '\t' || after[0] == '=' {
		rest := strings.TrimLeft(after, " \t")
		if strings.HasPrefix(rest, "=") {
			return true, strings.TrimSpace(rest[1:]) != "false"
		}
		return true, true
	}
	return false, false
}

func hasVisibleTwin(dir, self, exe string) bool {
	want := resolvePath(exe)
	matches, _ := filepath.Glob(filepath.Join(globEscape(dir), "*.desktop"))
	for _, m := range matches {
		if m == self {
			continue
		}
		if runs, hidden := scanEntry(m, want); runs && !hidden {
			return true
		}
	}
	return false
}

func scanEntry(path, want string) (runs, hidden bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, false
	}
	inEntryGroup(strings.Split(string(data), "\n"), func(_ int, ln string) {
		if execStarts(ln, want) {
			runs = true
		}
		if lineHidden(ln) {
			hidden = true
		}
	})
	return runs, hidden
}

func execStarts(ln, want string) bool {
	k, rest, ok := splitKey(ln)
	if !ok || k != "Exec" {
		return false
	}
	first, _ := firstToken(rest)
	return first != "" && resolvePath(first) == want
}

func lineHidden(ln string) bool {
	for _, key := range []string{"NoDisplay", "Hidden"} {
		if match, h := boolKey(ln, key); match && h {
			return true
		}
	}
	return false
}

func setNoDisplay(content string) string {
	lines := strings.Split(content, "\n")
	set, header := false, -1
	for i, ln := range lines {
		if strings.TrimSpace(ln) == "[Desktop Entry]" && header < 0 {
			header = i
		}
	}
	inEntryGroup(lines, func(i int, ln string) {
		if match, _ := boolKey(ln, "NoDisplay"); match && !set {
			lines[i] = "NoDisplay=true"
			set = true
		}
	})
	if set || header < 0 {
		return strings.Join(lines, "\n")
	}
	out := append([]string{}, lines[:header+1]...)
	out = append(out, "NoDisplay=true")
	out = append(out, lines[header+1:]...)
	return strings.Join(out, "\n")
}

func OneLine(err error) string {
	if err == nil {
		return ""
	}
	return strings.NewReplacer("\r\n", "; ", "\n", "; ", "\r", "; ").Replace(err.Error())
}
