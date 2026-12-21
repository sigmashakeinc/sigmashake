package run

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sigmashakeinc/diskd/internal/classes"
	"github.com/sigmashakeinc/diskd/internal/proc"
)

func buildRoots(c Config, goCache string, movedUV ...string) []string {
	cache := filepath.Join(c.Home, ".cache")
	local := LocalAppDataDir(c.Home, c.LocalAppData)
	roots := []string{
		filepath.Join(c.Home, ".sigmashake"),
		goCache,
		filepath.Join(c.Home, ".bun", "install", "cache"),
		filepath.Join(c.Home, ".npm", "_cacache"),
		filepath.Join(cache, "uv"),
		filepath.Join(local, "npm-cache", "_cacache"),
		filepath.Join(local, "uv", "cache"),
		c.Scratch,
		c.RunScratch,
		c.VarTmp,
		c.OrphanArchive,
	}
	roots = append(roots, classes.DockerGoCacheRoots(c.Home, goCache, c.Mono)...)
	for _, uv := range movedUV {
		if !slices.Contains(roots, uv) {
			roots = append(roots, uv)
		}
	}
	if c.Mono != "" {
		roots = append(roots,
			filepath.Join(c.Mono, ".git", "objects", "pack"),
			filepath.Join(c.Mono, "graphify-out"))
		roots = append(roots, subDirs(filepath.Dir(c.Mono), "sigmashake-mono.")...)
		if base := filepath.Base(c.Mono); base != "sigmashake-mono" {
			roots = append(roots, subDirs(filepath.Dir(c.Mono), base+".")...)
		}
	}
	for _, repo := range c.Repos {
		roots = append(roots, subDirs(filepath.Dir(repo), filepath.Base(repo)+".")...)
	}
	roots = append(roots, subDirs(cache, "mono-run-")...)
	roots = append(roots, c.TempDirs...)
	if slices.Contains(c.OptIn, classes.ClassClaudeTranscripts) {
		roots = append(roots, classes.ClaudeProjectsDirs(c.Home)...)
	}
	return slices.DeleteFunc(roots, func(p string) bool { return p == "" })
}

func safeTempDirs(c Config) (keep, dropped []string) {
	for _, dir := range c.TempDirs {
		why := tempDirProblem(dir, map[string]string{"Home": c.Home, "Mono": c.Mono})
		if why == "" {
			keep = append(keep, dir)
		} else {
			msg := fmt.Sprintf("skip the temp dir %q: %s", dir, why)
			dropped = append(dropped, msg)
			if c.Log != nil {
				fmt.Fprintf(c.Log, "diskd: %s\n", msg)
			}
		}
	}
	return keep, dropped
}

func safeVarTmp(c Config) (keep string, dropped []string) {
	why := tempDirProblem(c.VarTmp, map[string]string{"Home": c.Home, "Mono": c.Mono})
	if why == "" {
		return c.VarTmp, nil
	}
	msg := fmt.Sprintf("skip the var tmp dir %q: %s", c.VarTmp, why)
	if c.Log != nil {
		fmt.Fprintf(c.Log, "diskd: %s\n", msg)
	}
	return "", []string{msg}
}

func tempScopeDirs(c Config) (protect, temps []string) {
	protect = append(protect, proc.Roots(filepath.Join(c.Home, ".sigmashake"))...)
	if c.Mono != "" {
		protect = append(protect, proc.Roots(c.Mono)...)
	}
	for _, dir := range c.TempDirs {
		if dir != "" {
			temps = append(temps, proc.Roots(dir)...)
		}
	}
	return protect, temps
}

func tempDirProblem(dir string, guarded map[string]string) string {
	if dir == "" {
		return ""
	}
	if !filepath.IsAbs(dir) {
		return "it is not an absolute path"
	}
	dir = filepath.Clean(dir)
	if filepath.Dir(dir) == dir {
		return "it is the root of the file system"
	}
	for _, name := range []string{"Home", "Mono"} {
		if guarded[name] == "" {
			continue
		}
		for _, d := range proc.Roots(dir) {
			for _, g := range proc.Roots(guarded[name]) {
				if holds(d, g) {
					return "it equals or holds " + name + " (" + g + ")"
				}
			}
		}
	}
	return ""
}

func holds(dir, target string) bool {
	rel, err := filepath.Rel(dir, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func subDirs(dir, prefix string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsDir() && strings.HasPrefix(e.Name(), prefix) {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

func uvCacheDirs(ctx context.Context, c Config, goCache string) []string {
	local := LocalAppDataDir(c.Home, c.LocalAppData)
	def := []string{filepath.Join(c.Home, ".cache", "uv"), filepath.Join(local, "uv", "cache")}
	var out []string
	for _, d := range classes.UVCacheDirs(ctx, goCache, nil, c.Home, c.Mono) {
		if !slices.Contains(def, d) {
			out = append(out, d)
		}
	}
	return out
}

func goCacheDir(ctx context.Context, goos, localAppData string) string {
	dir, err := classes.GoCacheDirFor(ctx, goos, localAppData)
	if err != nil || dir == "off" || !filepath.IsAbs(dir) {
		return ""
	}
	return dir
}
