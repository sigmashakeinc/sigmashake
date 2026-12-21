package hostclip

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

var ErrNoTool = errors.New("no clipboard tool or display is available")

const waitDelay = 2 * time.Second

const psScript = "[Console]::InputEncoding=New-Object System.Text.UTF8Encoding $false;" +
	"Set-Clipboard -Value ([Console]::In.ReadToEnd())"

var (
	goos     = runtime.GOOS
	getenv   = os.Getenv
	getuid   = os.Getuid
	lookPath = exec.LookPath
	run      = runTool
)

func Write(ctx context.Context, text string) error {
	name, args, env, err := command()
	if err != nil {
		return err
	}
	if err := run(ctx, name, args, env, text); err != nil {
		return fmt.Errorf("clipboard tool failed: %w", err)
	}
	return nil
}

func command() (string, []string, []string, error) {
	switch goos {
	case "darwin":
		name, args, err := find(nil, "pbcopy")
		return name, args, nil, err
	case "windows":
		name, args, err := find([]string{"-NoProfile", "-NonInteractive", "-Command", psScript}, "powershell.exe", "pwsh.exe")
		return name, args, nil, err
	}
	var env []string
	display := getenv("WAYLAND_DISPLAY")
	if display == "" {
		if sock := waylandSocket(); sock != "" {
			display = sock
			env = []string{"WAYLAND_DISPLAY=" + sock}
		}
	}
	if display != "" {
		if name, args, err := find(nil, "wl-copy"); err == nil {
			return name, args, env, nil
		}
	}
	if getenv("DISPLAY") != "" {
		if name, args, err := find([]string{"-selection", "clipboard"}, "xclip"); err == nil {
			return name, args, nil, nil
		}
		if name, args, err := find([]string{"--clipboard", "--input"}, "xsel"); err == nil {
			return name, args, nil, nil
		}
	}
	return "", nil, nil, ErrNoTool
}

func waylandSocket() string { return waylandSocketIn(getenv("XDG_RUNTIME_DIR")) }

func waylandSocketIn(dir string) string {
	if dir == "" {
		return ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !isWaylandName(e.Name()) {
			continue
		}
		fi, err := os.Lstat(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		if ownedSocket(fi, getuid()) {
			return e.Name()
		}
	}
	return ""
}

func isWaylandName(name string) bool {
	digits, ok := strings.CutPrefix(name, "wayland-")
	if !ok || digits == "" {
		return false
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func ownedSocket(fi os.FileInfo, uid int) bool {
	if fi.Mode()&os.ModeSocket == 0 {
		return false
	}
	owner, ok := fileOwner(fi)
	return ok && uid >= 0 && owner == uint64(uid)
}

func find(args []string, names ...string) (string, []string, error) {
	for _, n := range names {
		if p, err := lookPath(n); err == nil {
			return p, args, nil
		}
	}
	return "", nil, fmt.Errorf("%w: %s not found", ErrNoTool, strings.Join(names, " or "))
}

func runTool(ctx context.Context, name string, args []string, env []string, text string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	winhide.Hide(cmd)
	cmd.Stdin = strings.NewReader(text)
	cmd.WaitDelay = waitDelay
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	return nil
}
