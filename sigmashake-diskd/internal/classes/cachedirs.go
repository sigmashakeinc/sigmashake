package classes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const uvSignature = "Signature: 8a477f597d28d172789f06886806bc55"

func DockerGoCacheRoots(home, goCache string, guarded ...string) []string {
	var cands []string
	if d := os.Getenv("DOCKER_GO_CACHE_DIR"); filepath.IsAbs(d) {
		cands = append(cands, d)
	}
	if usableGoCache(goCache) {
		cands = append(cands, filepath.Join(filepath.Dir(goCache), "docker-go"))
	}
	cands = append(cands, DockerGoCacheRoot(home))
	var out []string
	for _, c := range cands {
		c = filepath.Clean(c)
		if !containsPath(out, c) && safeCacheRoot(c, append(guarded, home)...) {
			out = append(out, c)
		}
	}
	return out
}

func usableGoCache(goCache string) bool {
	return goCache != "" && goCache != "off" && filepath.IsAbs(goCache)
}

func DefaultUVCacheDir(ctx context.Context) (string, error) {
	if d := os.Getenv("UV_CACHE_DIR"); d != "" {
		if !filepath.IsAbs(d) {
			return "", fmt.Errorf("UV_CACHE_DIR %q is not an absolute path", d)
		}
		return d, nil
	}
	d, err := uvToolCacheDir(ctx)
	if err == nil && filepath.IsAbs(d) {
		return d, nil
	}
	if x := os.Getenv("XDG_CACHE_HOME"); runtime.GOOS != "windows" && filepath.IsAbs(x) {
		return filepath.Join(x, "uv"), nil
	}
	if err == nil {
		err = fmt.Errorf("uv cache dir gave %q", d)
	}
	return "", err
}

func uvToolCacheDir(ctx context.Context) (string, error) {
	uvBin, err := exec.LookPath("uv")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, goEnvTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, uvBin, "cache", "dir").Output()
	if err != nil {
		return "", fmt.Errorf("uv cache dir: %w", err)
	}
	line, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(line), nil
}

func UVCacheDirs(ctx context.Context, goCache string, find func(context.Context) (string, error), guarded ...string) []string {
	if find == nil {
		find = DefaultUVCacheDir
	}
	var cands []string
	if d, err := find(ctx); err == nil {
		cands = append(cands, d)
	}
	if usableGoCache(goCache) {
		cands = append(cands, filepath.Join(filepath.Dir(goCache), "uv"))
	}
	var out []string
	for _, c := range cands {
		if !filepath.IsAbs(c) {
			continue
		}
		c = filepath.Clean(c)
		if !containsPath(out, c) && safeCacheRoot(c, guarded...) && IsUVCacheDir(c) {
			out = append(out, c)
		}
	}
	return out
}

func IsUVCacheDir(dir string) bool {
	tag := filepath.Join(dir, "CACHEDIR.TAG")
	fi, err := os.Lstat(tag)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(tag)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, len(uvSignature))
	if _, err := io.ReadFull(f, buf); err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return false
	}
	return bytes.Equal(buf, []byte(uvSignature))
}

func uvTarget(root string) target {
	return target{root: root, age: pkgCacheAge, label: "package cache entries", unit: unitNewest, match: entryName}
}

func safeCacheRoot(dir string, guarded ...string) bool {
	if !filepath.IsAbs(dir) || filepath.Dir(dir) == dir {
		return false
	}
	for _, g := range guarded {
		if g == "" {
			continue
		}
		rel, err := filepath.Rel(dir, filepath.Clean(g))
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return false
		}
	}
	return true
}

func containsPath(list []string, p string) bool {
	for _, x := range list {
		if x == p {
			return true
		}
	}
	return false
}
