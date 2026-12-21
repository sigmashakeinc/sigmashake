package daemon

import (
	"os"
	"path/filepath"
	"time"
)

type stalenessResult struct {
	sourceTreePresent bool
	buildStale        bool
	binaryMTime       time.Time
	newestSourceMTime *time.Time
}

func computeStaleness(binaryPath, sourceDir string) stalenessResult {
	resolved, err := filepath.EvalSymlinks(sourceDir)
	if err != nil {
		return stalenessResult{}
	}

	binInfo, err := os.Stat(binaryPath)
	if err != nil {
		return stalenessResult{}
	}
	binMTime := binInfo.ModTime()

	var newest time.Time
	_ = filepath.WalkDir(resolved, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if filepath.Ext(name) != ".go" {
			return nil
		}
		if len(name) >= 8 && name[len(name)-8:] == "_test.go" {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		return nil
	})

	if newest.IsZero() {
		return stalenessResult{sourceTreePresent: true, binaryMTime: binMTime}
	}

	buildStale := newest.After(binMTime)
	return stalenessResult{
		sourceTreePresent: true,
		buildStale:        buildStale,
		binaryMTime:       binMTime,
		newestSourceMTime: &newest,
	}
}
