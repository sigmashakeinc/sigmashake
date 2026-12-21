//go:build !windows

package cli

import "os"

func codexJournalPublish(tempPath, targetPath string) error {
	return os.Rename(tempPath, targetPath)
}

func codexJournalSyncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
