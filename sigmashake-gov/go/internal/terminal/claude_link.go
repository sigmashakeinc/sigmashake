package terminal

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"sync"
)

var (
	claudeLinkFallback = claudeLinkFallbackDefault
	claudeJunction     = makeClaudeJunction
	claudeHardLink     = os.Link
	claudeCopyFile     = copyClaudeFile

	claudeCopyLogOnce sync.Once
)

func linkClaudeFallback(src, dst string) error {
	fi, err := os.Stat(src)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return claudeJunction(src, dst)
	}
	if err := claudeHardLink(src, dst); err == nil {
		return nil
	}
	if err := claudeCopyFile(src, dst); err != nil {
		return fmt.Errorf("hard link and copy both failed: %w", err)
	}
	claudeCopyLogOnce.Do(func() {
		log.Printf("[terminal/claude-accounts] symlink and hard link failed: %s is a COPY of %s; a later change of the source does not reach it", dst, src)
	})
	return nil
}

func copyClaudeFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if cerr := f.Close(); werr != nil || cerr != nil {
		_ = os.Remove(dst)
		return fmt.Errorf("write %s failed (%v / %v)", dst, werr, cerr)
	}
	return nil
}

func claudeSameFile(a, b string) bool {
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	if errA != nil || errB != nil || !fa.Mode().IsRegular() || !fb.Mode().IsRegular() {
		return false
	}
	if os.SameFile(fa, fb) {
		return true
	}
	da, errA := os.ReadFile(a)
	db, errB := os.ReadFile(b)
	return errA == nil && errB == nil && bytes.Equal(da, db)
}
