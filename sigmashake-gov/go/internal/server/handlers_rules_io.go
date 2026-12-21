package server

import (
	"path/filepath"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/safefs"
)

const rulesFileReadCap int64 = 8 << 20

var rulesPreAccessHook func()

func rulesRunPreAccessHook() {
	if h := rulesPreAccessHook; h != nil {
		h()
	}
}

func rulesRootRel(dir, fullPath string) (string, string, error) {
	root := rulesResolveRoot(dir)
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", err
	}
	rel, err := filepath.Rel(root, fullPath)
	if err != nil {
		return "", "", err
	}
	if rel == "." || !filepath.IsLocal(rel) {
		return "", "", safefs.PathErr("access", rel, safefs.ErrBadPath)
	}
	return resolved, rel, nil
}

func rulesReadFile(dir, fullPath string) ([]byte, error) {
	rulesRunPreAccessHook()
	root, rel, err := rulesRootRel(dir, fullPath)
	if err != nil {
		return nil, err
	}
	return safefs.ReadUnderRoot(root, rel, rulesFileReadCap)
}

func rulesWriteFile(dir, fullPath string, data []byte) error {
	rulesRunPreAccessHook()
	root, rel, err := rulesRootRel(dir, fullPath)
	if err != nil {
		return err
	}
	return allowrule.WriteFileAtomicUnder(root, rel, data, 0o644)
}

func rulesRemoveFile(dir, fullPath string) error {
	rulesRunPreAccessHook()
	root, rel, err := rulesRootRel(dir, fullPath)
	if err != nil {
		return err
	}
	return safefs.RemoveUnderRoot(root, rel)
}
