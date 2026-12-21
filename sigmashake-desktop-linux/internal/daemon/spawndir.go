package daemon

import (
	"os"
	"os/exec"
	"sync"
)

var (
	spawnDirMu sync.RWMutex
	spawnDir   string
)

func SetSpawnDir(dir string) {
	spawnDirMu.Lock()
	defer spawnDirMu.Unlock()
	spawnDir = dir
}

func SpawnDir() string {
	spawnDirMu.RLock()
	defer spawnDirMu.RUnlock()
	return spawnDir
}

func applySpawnDir(cmd *exec.Cmd) {
	dir := SpawnDir()
	if dir == "" {
		return
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		logLine("governed folder " + dir + " is not a folder now; the ssg child keeps the default directory")
		return
	}
	cmd.Dir = dir
}
