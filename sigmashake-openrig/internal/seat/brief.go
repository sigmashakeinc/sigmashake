package seat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const briefPrefix = "brief-"

const briefSuffix = ".md"

var ErrBlockedLaunchText = errors.New("seat: the launch line holds text that SSG tamper protect denies")

var ErrLaunchRefused = errors.New("seat: serve refused the launch line")

const codeLaunchBlocked = "SSG-TERM-0020"

var blockedLaunchText = regexp.MustCompile(`(?i)ssg|(?:^|[^a-z0-9])(?:dashboard|desktop|operator)(?:[^a-z0-9]|$)`)

func checkLaunchText(prompt string) error {
	if blockedLaunchText.MatchString(prompt) {
		return fmt.Errorf("%w: the brief file path or the fixed prompt holds ssg or a whole word dashboard, desktop or operator; set OPENRIG_HOME to a path without them", ErrBlockedLaunchText)
	}
	return nil
}

func newBriefName() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("seat: brief file name failed: %w", err)
	}
	return briefPrefix + hex.EncodeToString(b[:]) + briefSuffix, nil
}

func writeBriefFile(dir, path, text string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("seat: brief dir failed: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("seat: brief dir failed: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("seat: brief file failed: %w", err)
	}
	if _, err := f.WriteString(text); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return fmt.Errorf("seat: brief file failed: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("seat: brief file failed: %w", err)
	}
	return nil
}

func (c *Client) LaunchBrief(ctx context.Context, dir, title, briefText, cwd, model string, env map[string]string) (Launched, error) {
	if !filepath.IsAbs(dir) {
		return Launched{}, errors.New("seat: the brief dir must be an absolute path")
	}
	name, err := newBriefName()
	if err != nil {
		return Launched{}, err
	}
	path := filepath.Join(dir, name)
	prompt := "Read the seat brief file " + path + " and do what it says."
	if err := checkLaunchText(prompt); err != nil {
		return Launched{}, err
	}
	if err := writeBriefFile(dir, path, briefText); err != nil {
		return Launched{}, err
	}
	l, err := c.LaunchEnv(ctx, title, prompt, cwd, model, env)
	if err != nil {
		var le *LaunchError
		if !errors.As(err, &le) {
			_ = os.Remove(path)
		}
		return Launched{}, err
	}
	l.BriefPath = path
	return l, nil
}

func RemoveBrief(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("seat: brief file failed: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("seat: brief file failed: %w", err)
	}
	return nil
}

func isBriefName(name string) bool {
	return strings.HasPrefix(name, briefPrefix) && strings.HasSuffix(name, briefSuffix)
}

func isPrunable(dir string, e fs.DirEntry, now time.Time, maxAge time.Duration) bool {
	if !isBriefName(e.Name()) {
		return false
	}
	fi, err := os.Lstat(filepath.Join(dir, e.Name()))
	return err == nil && fi.Mode().IsRegular() && now.Sub(fi.ModTime()) > maxAge
}

func PruneBriefs(dir string, now time.Time, maxAge time.Duration) (int, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("seat: brief prune failed: %w", err)
	}
	removed := 0
	var first error
	for _, e := range entries {
		if !isPrunable(dir, e, now, maxAge) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			if first == nil && !errors.Is(err, fs.ErrNotExist) {
				first = fmt.Errorf("seat: brief prune failed: %w", err)
			}
			continue
		}
		removed++
	}
	return removed, first
}
