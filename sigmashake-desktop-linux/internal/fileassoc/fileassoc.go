package fileassoc

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const MimeType = "application/x-sigmashake-rules"

const SchemeMimeType = "x-scheme-handler/sigmashake"

var handledTypes = []string{MimeType, SchemeMimeType}

const DesktopFileName = "sigmashake-desktop.desktop"

const OptOutEnv = "SSG_DESKTOP_NO_FILE_ASSOC"

const (
	xmlName     = "sigmashake-rules.xml"
	mimeCache   = "mime.cache"
	toolTimeout = 5 * time.Second
)

//go:embed sigmashake-rules.xml
var mimeXML []byte

var (
	goos        = runtime.GOOS
	getenv      = os.Getenv
	userHomeDir = os.UserHomeDir
	flatpakInfo = "/.flatpak-info"
	executable  = os.Executable
	runner      = runTool
)

func runTool(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

func run(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), toolTimeout)
	defer cancel()
	return runner(ctx, name, args...)
}

func EnsureRegistered() (changed bool, err error) {
	if goos != "linux" || getenv(OptOutEnv) == "1" {
		return false, nil
	}
	if _, serr := os.Stat(flatpakInfo); serr == nil {
		return false, nil
	}
	dataHome, err := resolveDataHome()
	if err != nil {
		return false, err
	}
	exe, err := executable()
	if err != nil {
		return false, fmt.Errorf("fileassoc: find executable: %w", err)
	}
	changed, err = writeAssocFiles(dataHome, exe)
	if err != nil {
		return changed, err
	}
	if err := refreshDatabases(dataHome, changed); err != nil {
		return changed, err
	}
	if err := ensureDefaultHandler(); err != nil {
		return changed, err
	}
	return changed, nil
}

func resolveDataHome() (string, error) {
	if dataHome := getenv("XDG_DATA_HOME"); dataHome != "" {
		return dataHome, nil
	}
	home, herr := userHomeDir()
	if herr != nil || home == "" {
		return "", fmt.Errorf("fileassoc: no data home: HOME is not set")
	}
	return filepath.Join(home, ".local", "share"), nil
}

func writeAssocFiles(dataHome, exe string) (changed bool, err error) {
	xmlChanged, err := writeIfDifferent(filepath.Join(dataHome, "mime", "packages", xmlName), mimeXML)
	if err != nil {
		return false, err
	}
	deskChanged, err := writeIfDifferent(filepath.Join(dataHome, "applications", DesktopFileName), []byte(desktopEntry(exe)))
	if err != nil {
		return xmlChanged, err
	}
	return xmlChanged || deskChanged, nil
}

func refreshDatabases(dataHome string, changed bool) error {
	if !changed && fileExists(filepath.Join(dataHome, "mime", mimeCache)) {
		return nil
	}
	if _, terr := run("update-mime-database", filepath.Join(dataHome, "mime")); terr != nil {
		return fmt.Errorf("fileassoc: update-mime-database: %w", terr)
	}
	if _, terr := run("update-desktop-database", filepath.Join(dataHome, "applications")); terr != nil {
		return fmt.Errorf("fileassoc: update-desktop-database: %w", terr)
	}
	return nil
}

func ensureDefaultHandler() error {
	var errs []error
	for _, mt := range handledTypes {
		if err := ensureDefaultFor(mt); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func ensureDefaultFor(mimeType string) error {
	out, terr := run("xdg-mime", "query", "default", mimeType)
	if terr != nil {
		return fmt.Errorf("fileassoc: xdg-mime query default %s: %w", mimeType, terr)
	}
	if strings.TrimSpace(string(out)) != "" {
		return nil
	}
	if _, terr := run("xdg-mime", "default", DesktopFileName, mimeType); terr != nil {
		return fmt.Errorf("fileassoc: xdg-mime default %s: %w", mimeType, terr)
	}
	return nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func desktopEntry(exe string) string {
	return strings.Join([]string{
		"[Desktop Entry]",
		"Type=Application",
		"Name=SigmaShake Desktop",
		"Exec=" + desktopExecQuote(exe) + " %u",
		"Icon=SigmaShakeDesktop",
		"MimeType=" + MimeType + ";" + SchemeMimeType + ";",
		"Categories=Development;Utility;",
	}, "\n") + "\n"
}

func desktopExecQuote(path string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range path {
		switch r {
		case '"', '`', '$':
			b.WriteString(`\\`)
			b.WriteRune(r)
		case '\\':
			b.WriteString(`\\\\`)
		case '%':
			b.WriteString("%%")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func writeIfDifferent(path string, data []byte) (bool, error) {
	if cur, rerr := os.ReadFile(path); rerr == nil && bytes.Equal(cur, data) {
		return false, nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, fmt.Errorf("fileassoc: create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return false, fmt.Errorf("fileassoc: temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmpName, 0o644)
	}
	if werr == nil {
		werr = os.Rename(tmpName, path)
	}
	if werr != nil {
		_ = os.Remove(tmpName)
		return false, fmt.Errorf("fileassoc: write %s: %w", path, werr)
	}
	return true, nil
}
