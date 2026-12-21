package classes

import (
	"context"
	"io/fs"
	"os"
	"strings"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
)

const tmpScratchName = "tmp-scratch"

const ClassTmpScratch = tmpScratchName

var tsKeepPrefixes = []string{
	vsPrivatePrefix, "tmux-", "ssh-", "snap-private", "claude", "ssg-", "bun-node-", "diskd-",
}

func NewTmpScratch() core.Class { return tmpScratch{} }

type tmpScratch struct{}

func (tmpScratch) Name() string { return tmpScratchName }

func (tmpScratch) Run(ctx context.Context, g *guard.Guard, o core.Options, enough func() bool) (core.Result, error) {
	r, err := newSlRun(tmpScratchName, ctx, g, o, enough)
	if err != nil {
		return core.Result{Class: tmpScratchName}, err
	}
	if !o.OptedIn(tmpScratchName) || len(o.TempDirs) == 0 {
		return r.finish()
	}
	root := slBase(o.TempDirs[0])
	if root == "" || !o.InVolume(root) {
		return r.finish()
	}
	if why := tsRootOwner(root, o); why != "" {
		r.logf("tmp-scratch: skip %s: %s", root, why)
		r.keep(root, why)
		return r.finish()
	}
	(&vsRun{slRun: r, root: root, label: tmpScratchName, nameWhy: tsNameWhy}).run()
	return r.finish()
}

func tsRootOwner(root string, o core.Options) string {
	for _, other := range []struct{ name, dir string }{
		{"the run scratch dir", o.RunScratch}, {"the agent scratch dir", o.Scratch}, {"the var tmp dir", o.VarTmp},
	} {
		if other.dir == "" {
			continue
		}
		if core.Under(other.dir, root) || core.Under(root, other.dir) {
			return "the temp dir is, or holds, " + other.name + ", and another class owns it"
		}
	}
	return ""
}

func tsNameWhy(p, name string) string {
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, ".") {
		return "a dot entry"
	}
	for _, pre := range tsKeepPrefixes {
		if strings.HasPrefix(lower, pre) {
			return "its name starts with " + pre + ", so a program may use it"
		}
	}
	fi, err := os.Lstat(p)
	switch {
	case err != nil:
		return "cannot read it: " + err.Error()
	case fi.Mode()&fs.ModeSocket != 0:
		return "a unix socket"
	case fi.Mode()&fs.ModeSymlink != 0:
		return "a link"
	case !fi.Mode().IsRegular() && !fi.IsDir():
		return "a special file"
	}
	return ""
}
