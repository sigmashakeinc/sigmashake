package server

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const pluginSeedDistName = "dist"

func pluginSeedRoot(pluginDir string) (string, error) {
	parent, err := filepath.EvalSymlinks(filepath.Dir(pluginDir))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(pluginDir)), nil
}

func pluginSeedWriteIn(pluginDir, rel string, data []byte, mode fs.FileMode) error {
	root, err := pluginSeedRoot(pluginDir)
	if err != nil {
		return err
	}
	if fi, statErr := safeStatUnderRoot(root, rel); statErr == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o200 == 0 {
		return safePathErr("write", rel, fs.ErrPermission)
	}
	return safeWriteUnderRoot(root, rel, data, mode)
}

func pluginSeedWriteTop(path string, data []byte, mode fs.FileMode) error {
	return pluginSeedWriteIn(filepath.Dir(path), filepath.Base(path), data, mode)
}

func pluginSeedWriteDist(path string, data []byte, mode fs.FileMode) error {
	distDir := filepath.Dir(path)
	return pluginSeedWriteIn(filepath.Dir(distDir), filepath.Join(filepath.Base(distDir), filepath.Base(path)), data, mode)
}

func pluginSeedMkdirDist(pluginDir string) error {
	if err := os.MkdirAll(filepath.Dir(pluginDir), 0o755); err != nil {
		return err
	}
	root, err := pluginSeedRoot(pluginDir)
	if err != nil {
		return err
	}
	if err = pluginSeedMkdirPluginDir(root); err != nil {
		return err
	}
	if _, err = safeDirUnderRoot(root, "."); err != nil {
		return pluginSeedWrapDirLink(err)
	}
	return pluginSeedEnsureDist(root)
}

var errPluginSeedDirLink = errors.New("plugin dir is a symbolic link")

func pluginSeedWrapDirLink(err error) error {
	if errors.Is(err, errSafeSymlink) {
		return fmt.Errorf("%w: %w", errPluginSeedDirLink, err)
	}
	return err
}

func pluginSeedMkdirPluginDir(root string) error {
	fi, err := os.Lstat(root)
	switch {
	case err == nil && safeIsLink(fi.Mode()):
		return pluginSeedWrapDirLink(safePathErr("mkdir", ".", errSafeSymlink))
	case err == nil && fi.IsDir():
		return nil
	case err == nil:
		return safePathErr("mkdir", ".", errSafeNotRegular)
	case !os.IsNotExist(err):
		return err
	}
	if err = os.Mkdir(root, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

func pluginSeedEnsureDist(root string) error {
	fi, err := safeStatUnderRoot(root, pluginSeedDistName)
	switch {
	case err == nil && safeIsLink(fi.Mode()):
		return safePathErr("mkdir", pluginSeedDistName, errSafeSymlink)
	case err == nil && fi.IsDir():
		return nil
	case err == nil:
		return safePathErr("mkdir", pluginSeedDistName, errSafeNotRegular)
	case !os.IsNotExist(err):
		return err
	}
	if err = os.Mkdir(filepath.Join(root, pluginSeedDistName), 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	_, err = safeDirUnderRoot(root, pluginSeedDistName)
	return err
}

func pluginSeedPrepareDirs(label, pluginDir string) bool {
	err := pluginSeedMkdirDist(pluginDir)
	if err == nil {
		return true
	}
	distDir := filepath.Join(pluginDir, pluginSeedDistName)
	if errors.Is(err, errPluginSeedDirLink) {
		fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: WARNING symlink at plugin dir %s, seed stopped: %v\n", label, pluginDir, err)
		return false
	}
	if errors.Is(err, errSafeSymlink) {
		fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: WARNING symlink in %s, refusing to write through it: %v\n", label, pluginDir, err)
		return true
	}
	fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: MkdirAll %s: %v\n", label, distDir, err)
	return false
}
