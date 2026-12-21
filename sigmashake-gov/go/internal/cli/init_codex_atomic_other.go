//go:build !linux && !darwin && !windows

package cli

import (
	"fmt"
	"os"
)

func codexAtomicBackupPath(tempPath, candidatePath string) string { return candidatePath }

func codexAtomicMoveNoReplace(from, to string) error {
	return fmt.Errorf("native Codex config transactions are unsupported on this operating system")
}

func codexAtomicMoveNoReplaceIn(parent *os.File, from, to string) error {
	return fmt.Errorf("native Codex config transactions are unsupported on this operating system")
}

func codexAtomicInstall(parent *os.File, tempPath, targetPath, backupPath string, targetExists bool) error {
	return fmt.Errorf("native Codex config transactions are unsupported on this operating system")
}

func codexAtomicRestoreBackup(targetPath, backupPath, quarantinePath string, targetExists bool) (string, error) {
	return "", fmt.Errorf("native Codex config transactions are unsupported on this operating system")
}

func codexAtomicRestoreBackupIn(parent *os.File, targetPath, backupPath, quarantinePath string, targetExists bool) (string, error) {
	return "", fmt.Errorf("native Codex config transactions are unsupported on this operating system")
}
