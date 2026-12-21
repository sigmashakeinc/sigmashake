//go:build linux

package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func codexRenameNoReplaceIn(parent *os.File, from, to string) error {
	return unix.Renameat2(int(parent.Fd()), filepath.Base(from), int(parent.Fd()), filepath.Base(to), unix.RENAME_NOREPLACE)
}

func codexRenameExchangeIn(parent *os.File, first, second string) error {
	return unix.Renameat2(int(parent.Fd()), filepath.Base(first), int(parent.Fd()), filepath.Base(second), unix.RENAME_EXCHANGE)
}

func codexAtomicBackupPath(tempPath, candidatePath string) string { return tempPath }

func codexAtomicMoveNoReplace(from, to string) error {
	parent, err := codexBindParent(from)
	if err != nil {
		return err
	}
	defer parent.Close()
	return codexAtomicMoveNoReplaceIn(parent, from, to)
}

func codexAtomicMoveNoReplaceIn(parent *os.File, from, to string) error {
	if filepath.Dir(from) != filepath.Dir(to) {
		return fmt.Errorf("atomic move crosses bound parent: %s -> %s", from, to)
	}
	if err := codexParentStillBound(parent, from); err != nil {
		return err
	}
	if err := codexRenameNoReplaceIn(parent, from, to); err != nil {
		return fmt.Errorf("atomic no-replace move %s -> %s: %w", from, to, err)
	}
	return nil
}

func codexAtomicInstall(parent *os.File, tempPath, targetPath, backupPath string, targetExists bool) error {
	if !targetExists {
		return codexAtomicMoveNoReplaceIn(parent, tempPath, targetPath)
	}
	if err := codexParentStillBound(parent, targetPath); err != nil {
		return err
	}
	if err := codexRenameExchangeIn(parent, tempPath, targetPath); err != nil {
		return fmt.Errorf("atomic exchange %s <-> %s: %w", tempPath, targetPath, err)
	}
	return nil
}

func codexAtomicRestoreBackup(targetPath, backupPath, quarantinePath string, targetExists bool) (string, error) {
	parent, err := codexBindParent(targetPath)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	return codexAtomicRestoreBackupIn(parent, targetPath, backupPath, quarantinePath, targetExists)
}

func codexAtomicRestoreBackupIn(parent *os.File, targetPath, backupPath, quarantinePath string, targetExists bool) (string, error) {
	if !targetExists {
		return "", codexAtomicMoveNoReplaceIn(parent, backupPath, targetPath)
	}
	if err := codexRenameExchangeIn(parent, targetPath, backupPath); err != nil {
		return "", fmt.Errorf("atomic rollback exchange %s <-> %s: %w", targetPath, backupPath, err)
	}
	return backupPath, nil
}
