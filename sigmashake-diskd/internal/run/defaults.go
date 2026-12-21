package run

import "path/filepath"

const VarTmpDir = "/var/tmp"

func DefaultScratch(home string, isDir func(string) bool) string {
	dir := filepath.Join(home, "ssd", "tmp")
	if isDir(dir) {
		return dir
	}
	return ""
}

func runScratchPaths(goos, home string) (primary, fallback string) {
	if goos == "linux" {
		return filepath.Join(home, "ssd", "tmp"), filepath.Join(home, "tmp")
	}
	return filepath.Join(home, "tmp"), ""
}

func DefaultRunScratch(goos, home string, isDir func(string) bool) string {
	if primary, _ := runScratchPaths(goos, home); isDir(primary) {
		return primary
	}
	return ""
}

func DefaultVarTmp(goos string, isDir func(string) bool) string {
	if goos == "windows" || !isDir(VarTmpDir) {
		return ""
	}
	return VarTmpDir
}

func DefaultTempDirs(goos, osTemp string) []string {
	dirs := []string{osTemp}
	if goos != "windows" && filepath.Clean(osTemp) != "/tmp" {
		dirs = append(dirs, "/tmp")
	}
	return dirs
}

func DefaultOrphanArchive(home, runScratch string) string {
	base := home
	if runScratch != "" {
		base = filepath.Dir(runScratch)
	}
	return filepath.Join(base, "diskd-archive", "orphans")
}

func RunScopeScratch(goos, home string, isDir func(string) bool) string {
	primary, fallback := runScratchPaths(goos, home)
	if isDir(primary) {
		return primary
	}
	if fallback != "" && isDir(fallback) {
		return fallback
	}
	return ""
}

func LocalAppDataDir(home, env string) string {
	if env != "" && filepath.IsAbs(env) {
		return filepath.Clean(env)
	}
	return filepath.Join(home, "AppData", "Local")
}
