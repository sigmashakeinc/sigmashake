package rovolume

import (
	"os"
	"path/filepath"
	"strings"
)

const OverrideEnv = "SSG_ALLOW_READONLY_VOLUME"

var systemRoots = []string{"/usr/", "/app/", "/nix/store/", "/snap/", "/var/lib/flatpak/", "/run/current-system/"}

type Result struct {
	Blocked bool
	Exe     string
	Message string
}

type Deps struct {
	Getenv    func(string) string
	InFlatpak func() bool
	ReadOnly  func(path string) (bool, error)
}

func DefaultDeps() Deps {
	return Deps{
		Getenv: os.Getenv,
		InFlatpak: func() bool {
			_, err := os.Stat("/.flatpak-info")
			return err == nil
		},
		ReadOnly: volumeIsReadOnly,
	}
}

func Check(exe string, d Deps) Result {
	ok := Result{Exe: exe}
	switch {
	case exe == "":
		return ok
	case d.Getenv(OverrideEnv) == "1":
		return ok
	case d.Getenv("APPIMAGE") != "" || d.InFlatpak():
		return ok
	}
	resolved := exe
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		resolved = p
	}
	for _, root := range systemRoots {
		if strings.HasPrefix(resolved, root) {
			return ok
		}
	}
	readOnly, err := d.ReadOnly(filepath.Dir(resolved))
	if err != nil || !readOnly {
		return ok
	}
	return Result{
		Blocked: true,
		Exe:     resolved,
		Message: "SigmaShake Desktop is running from a read-only volume:\n" + resolved + "\n\n" +
			"A copy on a read-only volume cannot update itself. It can also start a second ssg that conflicts with your installed copy, so governance can stop working on this machine.\n\n" +
			"Copy the folder to a place that you can write to (for example ~/.local/share/SigmaShakeDesktop), then start it from there.\n\n" +
			"To run from this volume anyway, set " + OverrideEnv + "=1.",
	}
}
