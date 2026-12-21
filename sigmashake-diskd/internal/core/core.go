package core

import (
	"context"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sigmashakeinc/diskd/internal/guard"
	"github.com/sigmashakeinc/diskd/internal/proc"
)

type Options struct {
	DryRun        bool
	Now           time.Time
	Home          string
	Mono          string
	TempDirs      []string
	Scratch       string
	RunScratch    string
	RunScratchAge time.Duration
	VarTmp        string
	VarTmpAge     time.Duration
	Log           io.Writer
	Debug         io.Writer
	StateDir      string
	VolumeRoots   []string
	Repos         []string
	OptIn         []string
	RunID         string
	OrphanArchive string
	LocalAppData  string
	MemFree       func() (uint64, bool)
	Holds         []Hold
}

type Hold struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

func (o Options) OptedIn(class string) bool { return slices.Contains(o.OptIn, class) }

func (o Options) InVolume(p string) bool {
	if len(o.VolumeRoots) == 0 {
		return true
	}
	for _, root := range o.VolumeRoots {
		if Under(root, p) {
			return true
		}
	}
	return false
}

func Under(root, p string) bool {
	for _, r := range proc.Roots(root) {
		for _, q := range proc.Roots(p) {
			rel, err := filepath.Rel(r, q)
			if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}

type Item struct {
	Class     string
	Path      string
	Reason    string
	Bytes     int64
	Archive   string
	SizeState string `json:",omitempty"`
}

const (
	SizeExact   = "exact"
	SizePartial = "partial"
	SizeUnknown = "unknown"
)

type Result struct {
	Class      string
	Removed    []Item
	Kept       []Item
	FreedBytes int64
	Errors     []string
}

type Class interface {
	Name() string
	Run(ctx context.Context, g *guard.Guard, o Options, enough func() bool) (Result, error)
}

func DirSize(path string) (int64, error) {
	var total int64
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			if p == path {
				return werr
			}
			return nil
		}
		if d.Type().IsRegular() {
			info, ierr := d.Info()
			if ierr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}
