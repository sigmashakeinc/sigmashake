package classes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	wtArchivePrefix = "refs/archive/worktrees/"
	wtDirtyWhy      = "uncommitted changes or untracked files"
	wtNestedRepoWhy = "the tree holds a git repo that is not tracked, and a snapshot cannot hold its history"
	wtSnapshotIndex = "diskd-snapshot.index"
)

var wtArchiveMaxBytes = int64(256) << 20

var wtArchiveEnv = []string{
	"GIT_AUTHOR_NAME=diskd", "GIT_AUTHOR_EMAIL=diskd@localhost",
	"GIT_COMMITTER_NAME=diskd", "GIT_COMMITTER_EMAIL=diskd@localhost",
}

func wtRefName(base string) string {
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	name := b.String()
	for strings.Contains(name, "..") {
		name = strings.ReplaceAll(name, "..", ".-")
	}
	name = strings.TrimLeft(name, ".-")
	name = strings.TrimSuffix(name, ".lock")
	name = strings.TrimRight(name, ".")
	if len(name) > 100 {
		name = name[:100]
	}
	if name == "" {
		return "worktree"
	}
	return name
}

type wtArchived struct {
	label   string
	dirty   bool
	created bool
	commit  string
}

func (t *wtTick) archive(ctx context.Context, c *wtCand) (wtArchived, string) {
	dirty := t.dirty(ctx, c.path)
	switch {
	case dirty == "":
		return t.archiveClean(ctx, c)
	case dirty != wtDirtyWhy:
		return wtArchived{}, "archive failed: " + dirty
	}
	if why := t.untrackedProtected(ctx, c.path); why != "" {
		return wtArchived{}, why
	}
	snap, why := t.snapshot(ctx, c)
	if why != "" {
		return wtArchived{}, "archive failed: " + why
	}
	snap.dirty = true
	return snap, ""
}

func (t *wtTick) archiveClean(ctx context.Context, c *wtCand) (wtArchived, string) {
	if c.rule == "ancestor" {
		return wtArchived{}, ""
	}
	if c.branch != "" {
		got, why := t.resolve(ctx, c.path, "refs/heads/"+c.branch)
		if why != "" || got != c.head {
			return wtArchived{}, fmt.Sprintf("archive failed: the branch %s does not hold HEAD %s (%s)", c.branch, c.head, why)
		}
		return wtArchived{label: c.branch}, ""
	}
	ref, created, why := t.createRef(ctx, c.path, filepath.Base(c.path), c.head)
	if why != "" {
		return wtArchived{}, "archive failed: " + t.createRefFailed(ctx, c, ref, created, c.head, why)
	}
	return wtArchived{label: ref, created: created, commit: c.head}, ""
}

func (t *wtTick) resolve(ctx context.Context, dir, rev string) (id, why string) {
	r, err := t.git(ctx, dir, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if f := wtFailure(r, err); f != "" {
		return "", f
	}
	id = strings.TrimSpace(string(r.Stdout))
	if !wtIsObjectID(id) {
		return "", "git rev-parse gave an unexpected answer"
	}
	return id, ""
}

func (t *wtTick) createRef(ctx context.Context, dir, base, commit string) (ref string, created bool, why string) {
	name := wtRefName(base)
	for _, candidate := range []string{name, name + "-" + commit[:8]} {
		ref := wtArchivePrefix + candidate
		if cur, _ := t.resolve(ctx, dir, ref); cur == commit {
			return ref, false, ""
		} else if cur != "" {
			continue
		}
		r, err := t.git(ctx, dir, "update-ref", ref, commit, "")
		if f := wtFailure(r, err); f != "" {
			return "", false, "update-ref " + ref + " failed: " + f
		}
		if got, why := t.resolve(ctx, dir, ref); why != "" || got != commit {
			return ref, true, "the ref " + ref + " does not resolve to " + commit
		}
		return ref, true, ""
	}
	return "", false, "both archive ref names of " + name + " are taken by other commits"
}

func (t *wtTick) dropSnapshotRef(ctx context.Context, c *wtCand, arch wtArchived) string {
	if !arch.created || arch.commit == "" || !strings.HasPrefix(arch.label, wtArchivePrefix) {
		return "the snapshot is on " + arch.label
	}
	r, err := t.git(ctx, c.path, "update-ref", "-d", arch.label, arch.commit)
	if f := wtFailure(r, err); f != "" {
		t.res.Errors = append(t.res.Errors, fmt.Sprintf("worktrees: this pass kept %s, but the delete of the archive ref %s failed: %s", c.path, arch.label, f))
		return "the archive is on " + arch.label + ", the delete of the ref failed"
	}
	return "the archive ref " + arch.label + " was deleted"
}

func (t *wtTick) createRefFailed(ctx context.Context, c *wtCand, ref string, created bool, commit, why string) string {
	if !created || ref == "" {
		return why
	}
	return why + " (" + t.dropSnapshotRef(ctx, c, wtArchived{label: ref, created: true, commit: commit}) + ")"
}

func (t *wtTick) snapshot(ctx context.Context, c *wtCand) (arch wtArchived, why string) {
	if why := t.snapshotSize(ctx, c.path); why != "" {
		return wtArchived{}, why
	}
	idx := filepath.Join(c.admin, wtSnapshotIndex)
	_ = os.Remove(idx)
	defer func() { _ = os.Remove(idx) }()
	sctx := wtWithEnv(ctx, append([]string{"GIT_INDEX_FILE=" + idx}, wtArchiveEnv...)...)
	if why := t.seedIndex(sctx, c, idx); why != "" {
		return wtArchived{}, why
	}
	r, err := t.git(sctx, c.path, "add", "-A")
	if f := wtFailure(r, err); f != "" {
		return wtArchived{}, "git add failed: " + f
	}
	if bytes.Contains(r.Stderr, []byte("embedded git repository")) {
		return wtArchived{}, wtNestedRepoWhy
	}
	tree, why := t.gitLine(sctx, c.path, "write-tree")
	if why != "" {
		return wtArchived{}, why
	}
	msg := fmt.Sprintf("diskd archive of the worktree %s at %s", filepath.Base(c.path), t.o.Now.UTC().Format(time.RFC3339))
	commit, why := t.gitLine(sctx, c.path, "commit-tree", tree, "-p", c.head, "-m", msg)
	if why != "" {
		return wtArchived{}, why
	}
	ref, created, why := t.createRef(ctx, c.path, filepath.Base(c.path), commit)
	if why != "" {
		return wtArchived{}, t.createRefFailed(ctx, c, ref, created, commit, why)
	}
	arch = wtArchived{label: ref, created: created, commit: commit}
	if why := t.verifySnapshot(sctx, c, ref, commit, tree); why != "" {
		return wtArchived{}, why + " (" + t.dropSnapshotRef(ctx, c, arch) + ")"
	}
	return arch, ""
}

func (t *wtTick) seedIndex(ctx context.Context, c *wtCand, idx string) string {
	src, err := os.Open(filepath.Join(c.admin, "index"))
	if err == nil {
		defer func() { _ = src.Close() }()
		dst, cerr := os.OpenFile(idx, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if cerr != nil {
			return "temp index: " + cerr.Error()
		}
		_, werr := io.Copy(dst, src)
		if cerr := dst.Close(); werr != nil || cerr != nil {
			return fmt.Sprintf("temp index: %v %v", werr, cerr)
		}
		return ""
	}
	r, gerr := t.git(ctx, c.path, "read-tree", "HEAD")
	if f := wtFailure(r, gerr); f != "" {
		return "git read-tree failed: " + f
	}
	return ""
}

func (t *wtTick) gitLine(ctx context.Context, dir string, args ...string) (string, string) {
	r, err := t.git(ctx, dir, args...)
	if f := wtFailure(r, err); f != "" {
		return "", "git " + args[0] + " failed: " + f
	}
	id := strings.TrimSpace(strings.SplitN(string(r.Stdout), "\n", 2)[0])
	if !wtIsObjectID(id) {
		return "", "git " + args[0] + " gave an unexpected answer"
	}
	return id, ""
}

func (t *wtTick) verifySnapshot(sctx context.Context, c *wtCand, ref, commit, tree string) string {
	got, why := t.resolve(sctx, c.path, ref)
	if why != "" || got != commit {
		return "the ref " + ref + " does not resolve to the snapshot commit"
	}
	if gt, why := t.gitLine(sctx, c.path, "rev-parse", "--verify", ref+"^{tree}"); why != "" || gt != tree {
		return "the tree of " + ref + " is not the tree of the snapshot"
	}
	if gp, why := t.gitLine(sctx, c.path, "rev-parse", "--verify", ref+"^"); why != "" || gp != c.head {
		return "the parent of " + ref + " is not HEAD"
	}
	r, err := t.git(sctx, c.path, "diff-files", "--quiet")
	if f := wtFailure(r, err); f != "" {
		return "the snapshot does not match the files of the worktree: " + f
	}
	r, err = t.git(sctx, c.path, "ls-files", "--others", "--exclude-standard", "-z")
	if f := wtFailure(r, err); f != "" {
		return "git ls-files failed: " + f
	}
	if len(bytes.Trim(r.Stdout, "\x00")) > 0 {
		return "the snapshot misses an untracked file"
	}
	return ""
}

func (t *wtTick) snapshotSize(ctx context.Context, dir string) string {
	r, err := t.git(ctx, dir, "status", "--porcelain", "-z", "--untracked-files=all")
	if f := wtFailure(r, err); f != "" {
		return "git status failed: " + f
	}
	total := snapshotSizeTotal(dir, r.Stdout)
	if total > wtArchiveMaxBytes {
		return fmt.Sprintf("the uncommitted changes hold %d bytes, more than the limit of %d bytes for an archive", total, wtArchiveMaxBytes)
	}
	return ""
}

func snapshotSizeTotal(dir string, status []byte) int64 {
	var total int64
	fields := bytes.Split(bytes.TrimRight(status, "\x00"), []byte{0})
	for i := 0; i < len(fields); i++ {
		ent := string(fields[i])
		if len(ent) < 4 {
			continue
		}
		if snapshotSizeTwoPaths(ent) {
			i++
		}
		total += snapshotSizeFile(dir, ent[3:])
	}
	return total
}

func snapshotSizeTwoPaths(ent string) bool {
	return ent[0] == 'R' || ent[0] == 'C' || ent[1] == 'R' || ent[1] == 'C'
}

func snapshotSizeFile(dir, rel string) int64 {
	if fi, serr := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel))); serr == nil && fi.Mode().IsRegular() {
		return fi.Size()
	}
	return 0
}

func (t *wtTick) cleanForRemoval(ctx context.Context, c *wtCand) string {
	if r, err := t.git(ctx, c.path, "reset", "--hard", "--quiet", "HEAD"); wtFailure(r, err) != "" {
		return "git reset failed: " + wtFailure(r, err)
	}
	if r, err := t.git(ctx, c.path, "clean", "-f", "-d", "--quiet"); wtFailure(r, err) != "" {
		return "git clean failed: " + wtFailure(r, err)
	}
	if d := t.dirty(ctx, c.path); d != "" {
		return "the tree is not clean after the reset: " + d
	}
	return ""
}

type ArchiveEntry struct {
	Name    string
	Commit  string
	Time    time.Time
	Subject string
}

func ListArchives(ctx context.Context, run WtRunner, mono string) ([]ArchiveEntry, error) {
	if run == nil {
		run = ExecWtRunner
	}
	r, err := run(ctx, mono, "git", "-C", mono, "--no-optional-locks", "for-each-ref",
		"--format=%(objectname)%09%(committerdate:unix)%09%(refname)%09%(contents:subject)", wtArchivePrefix)
	if f := wtFailure(r, err); f != "" {
		return nil, fmt.Errorf("list the archives: %s", f)
	}
	var out []ArchiveEntry
	for _, line := range strings.Split(string(r.Stdout), "\n") {
		f := strings.SplitN(strings.TrimSpace(line), "\t", 4)
		if len(f) < 3 {
			continue
		}
		var sec int64
		_, _ = fmt.Sscan(f[1], &sec)
		e := ArchiveEntry{Commit: f[0], Time: time.Unix(sec, 0).UTC(), Name: strings.TrimPrefix(f[2], wtArchivePrefix)}
		if len(f) == 4 {
			e.Subject = f[3]
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out, nil
}

func RestoreArchive(ctx context.Context, run WtRunner, mono, home, wtBin, name string) (string, error) {
	if run == nil {
		run = ExecWtRunner
	}
	if name == "" || name != wtRefName(name) {
		return "", fmt.Errorf("%q is not an archive name. Use a name from \"diskd archives\"", name)
	}
	r, err := run(ctx, mono, "git", "-C", mono, "--no-optional-locks", "rev-parse", "--verify", "--quiet", wtArchivePrefix+name+"^{commit}")
	if f := wtFailure(r, err); f != "" {
		return "", fmt.Errorf("no archive named %q: %s", name, f)
	}
	commit := strings.TrimSpace(string(r.Stdout))
	if !wtIsObjectID(commit) {
		return "", fmt.Errorf("git gave an unexpected answer for the archive %q", name)
	}
	if err := restoreRefuseLive(ctx, run, mono, name, commit); err != nil {
		return "", err
	}
	bin := wtResolveBin(wtBin, home, exec.LookPath)
	if bin == "" {
		return "", fmt.Errorf("wt not found in ~/.local/bin or PATH")
	}
	branch := "restore-" + name
	out, err := run(ctx, mono, bin, "switch", "-c", branch, "-b", commit, "--full", "--reason",
		"restore of the archive "+name, "--no-hooks", "--no-cd")
	text := strings.TrimSpace(string(out.Stdout) + "\n" + string(out.Stderr))
	if f := wtFailure(out, err); f != "" {
		return text, fmt.Errorf("wt switch failed: %s", f)
	}
	return text, nil
}

func restoreRefuseLive(ctx context.Context, run WtRunner, mono, name, commit string) error {
	sibling := filepath.Join(filepath.Dir(mono), name)
	if _, err := os.Lstat(sibling); err == nil {
		return fmt.Errorf("the path %s exists and has the name of this archive. It can be live work of another session. The restore refuses, so that it cannot hide or confuse that work. Do not remove it for the restore. Finish or land that work first, then run the restore again", sibling)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("cannot check the worktree path %s: %v", sibling, err)
	}
	r, err := run(ctx, mono, "git", "-C", mono, "--no-optional-locks", "worktree", "list", "--porcelain")
	if f := wtFailure(r, err); f != "" {
		return fmt.Errorf("cannot list the worktrees: %s", f)
	}
	for _, line := range strings.Split(string(r.Stdout), "\n") {
		path, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "worktree ")
		if !ok {
			continue
		}
		ref := wtRefName(filepath.Base(path))
		if name != ref && name != ref+"-"+commit[:8] {
			continue
		}
		if _, serr := os.Lstat(path); serr == nil {
			return fmt.Errorf("the live worktree %s has the name of this archive. It can be the work of another session. The restore refuses, so that it cannot hide or confuse that work. Do not remove it for the restore. Finish or land that work first, then run the restore again", path)
		}
	}
	return nil
}
