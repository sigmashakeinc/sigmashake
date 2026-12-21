package classes

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	wtProofChunk   = 200
	wtProofFileMax = 16 << 20
	wtScionTrailer = "Scion-Changeset:"
	wtScionSlack   = 24 * time.Hour
)

type wtStatus struct {
	tracked              []string
	untracked, generated []string
}

func (s *wtStatus) dirty() bool { return len(s.tracked)+len(s.untracked)+len(s.generated) > 0 }

func (t *wtTick) status(ctx context.Context, dir string) (*wtStatus, string) {
	r, err := t.git(ctx, dir, "status", "--porcelain", "-z", "--untracked-files=all")
	if f := wtFailure(r, err); f != "" {
		return nil, "git status failed: " + f
	}
	if w := wtWarning(r); w != "" {
		return nil, w
	}
	return wtParseStatus(dir, r.Stdout), ""
}

func wtParseStatus(dir string, out []byte) *wtStatus {
	st := &wtStatus{}
	fields := bytes.Split(bytes.TrimRight(out, "\x00"), []byte{0})
	for i := 0; i < len(fields); i++ {
		ent := string(fields[i])
		if len(ent) < 4 {
			continue
		}
		rel := ent[3:]
		switch {
		case ent[:2] == "??" && wtGenerated(dir, rel):
			st.generated = append(st.generated, rel)
		case ent[:2] == "??":
			st.untracked = append(st.untracked, rel)
		default:
			st.tracked = append(st.tracked, rel)
			if snapshotSizeTwoPaths(ent) && i+1 < len(fields) {
				i++
				st.tracked = append(st.tracked, string(fields[i]))
			}
		}
	}
	return st
}

func wtGenerated(dir, rel string) bool {
	if strings.HasPrefix(rel, ".bun/") || strings.HasPrefix(rel, "graphify-out/") {
		return true
	}
	segs := strings.Split(rel, "/")
	for i, s := range segs {
		if s != "node_modules" {
			continue
		}
		return wtIsLink(dir, strings.Join(segs[:i+1], "/")) || wtIsLink(dir, rel)
	}
	return false
}

func wtIsLink(dir, rel string) bool {
	fi, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

func wtClock(dir string, adminNewest time.Time, st *wtStatus) (time.Time, error) {
	newest := adminNewest
	for _, list := range [][]string{st.tracked, st.untracked} {
		for _, rel := range list {
			fi, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
			switch {
			case err == nil:
				if fi.ModTime().After(newest) {
					newest = fi.ModTime()
				}
			case !wtMissing(err):
				return newest, err
			}
		}
	}
	return newest, nil
}

func (t *wtTick) landedDirt(ctx context.Context, dir string, st *wtStatus) (rule, why string) {
	ok, why := t.contentProof(ctx, dir, st)
	switch {
	case why != "":
		return "", why
	case ok:
		return "content-proof", ""
	}
	ok, why = t.scionProof(ctx, dir, st)
	switch {
	case why != "":
		return "", why
	case ok:
		return "scion", ""
	}
	return "", ""
}

func wtLiteralPathspecs(ctx context.Context) context.Context {
	return wtWithEnv(ctx, "GIT_LITERAL_PATHSPECS=1")
}

func (t *wtTick) contentProof(ctx context.Context, dir string, st *wtStatus) (bool, string) {
	commit, _, why := t.origin(ctx)
	if why != "" {
		return false, why
	}
	base, why := t.mergeBase(ctx, dir, commit)
	if why != "" || base == "" {
		return false, why
	}
	tracked, why := t.proofPaths(ctx, dir, base, st)
	if why != "" {
		return false, why
	}
	ok, why := t.trackedEqual(ctx, dir, commit, tracked)
	if !ok || why != "" {
		return false, why
	}
	return t.untrackedEqual(wtLiteralPathspecs(ctx), dir, commit, st.untracked)
}

func (t *wtTick) proofPaths(ctx context.Context, dir, base string, st *wtStatus) ([]string, string) {
	r, err := t.git(ctx, dir, "diff", "--name-only", "-z", "--no-renames", base, "HEAD")
	if f := wtFailure(r, err); f != "" {
		return nil, "git diff failed: " + f
	}
	loose := map[string]bool{}
	for _, p := range slices.Concat(st.untracked, st.generated) {
		loose[p] = true
	}
	set := map[string]bool{}
	for _, p := range slices.Concat(wtSplitZ(r.Stdout), st.tracked) {
		if !loose[p] {
			set[p] = true
		}
	}
	tracked := make([]string, 0, len(set))
	for p := range set {
		tracked = append(tracked, p)
	}
	sort.Strings(tracked)
	return tracked, ""
}

func (t *wtTick) trackedEqual(ctx context.Context, dir, commit string, tracked []string) (bool, string) {
	ictx, drop, why := wtPrivateIndex(ctx, dir)
	if why != "" {
		return false, why
	}
	defer drop()
	for part := range slices.Chunk(tracked, wtProofChunk) {
		r, err := t.git(ictx, dir, append([]string{"diff", "--quiet", commit, "--"}, part...)...)
		switch {
		case err != nil:
			return false, "git diff failed: " + err.Error()
		case r.Code == 1:
			return false, ""
		case r.Code != 0:
			return false, "git diff failed: " + wtFailure(r, nil)
		}
	}
	return true, ""
}

func wtPrivateIndex(ctx context.Context, dir string) (context.Context, func(), string) {
	admin := wtAdminDir(dir)
	if admin == "" {
		return ctx, func() {}, "the git admin dir of the tree is unknown"
	}
	data, err := os.ReadFile(filepath.Join(admin, "index"))
	missing := wtMissing(err)
	if err != nil && !missing {
		return ctx, func() {}, "the index of the tree is unreadable: " + err.Error()
	}
	scratch, err := os.MkdirTemp("", "diskd-wt-index-")
	if err != nil {
		return ctx, func() {}, "scratch index dir failed: " + err.Error()
	}
	drop := func() { _ = os.RemoveAll(scratch) }
	file := filepath.Join(scratch, "index")
	if !missing {
		if err := os.WriteFile(file, data, 0o600); err != nil {
			drop()
			return ctx, func() {}, "scratch index failed: " + err.Error()
		}
	}
	return wtWithEnv(ctx, "GIT_LITERAL_PATHSPECS=1", "GIT_INDEX_FILE="+file), drop, ""
}

func (t *wtTick) mergeBase(ctx context.Context, dir, commit string) (string, string) {
	r, err := t.git(ctx, dir, "merge-base", "HEAD", commit)
	switch {
	case err != nil:
		return "", "merge-base failed: " + err.Error()
	case r.Code == 1:
		return "", ""
	case r.Code != 0:
		return "", "merge-base failed: " + wtFailure(r, nil)
	}
	id := strings.TrimSpace(string(r.Stdout))
	if !wtIsObjectID(id) {
		return "", "merge-base gave an unexpected answer"
	}
	return id, ""
}

func wtSplitZ(out []byte) []string {
	var list []string
	for _, f := range bytes.Split(out, []byte{0}) {
		if len(f) > 0 {
			list = append(list, string(f))
		}
	}
	return list
}

func (t *wtTick) untrackedEqual(ctx context.Context, dir, commit string, files []string) (bool, string) {
	for part := range slices.Chunk(files, wtProofChunk) {
		if ok, why := t.chunkEqual(ctx, dir, commit, part); !ok || why != "" {
			return false, why
		}
	}
	return true, ""
}

func wtProofFile(dir, rel string) bool {
	fi, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil && fi.Mode().IsRegular() && fi.Size() <= wtProofFileMax
}

func (t *wtTick) chunkEqual(ctx context.Context, dir, commit string, part []string) (bool, string) {
	for _, rel := range part {
		if !wtProofFile(dir, rel) {
			return false, ""
		}
	}
	want, why := t.treeBlobs(ctx, dir, commit, part)
	if why != "" {
		return false, why
	}
	r, err := t.git(ctx, dir, append([]string{"hash-object", "--no-filters", "--"}, part...)...)
	if f := wtFailure(r, err); f != "" {
		return false, "git hash-object failed: " + f
	}
	got := strings.Fields(string(r.Stdout))
	if len(got) != len(part) {
		return false, "git hash-object gave an unexpected answer"
	}
	for i, rel := range part {
		if want[rel] == "" || want[rel] != got[i] {
			return false, ""
		}
	}
	return true, ""
}

func (t *wtTick) treeBlobs(ctx context.Context, dir, commit string, paths []string) (map[string]string, string) {
	r, err := t.git(ctx, dir, append([]string{"ls-tree", "-z", commit, "--"}, paths...)...)
	if f := wtFailure(r, err); f != "" {
		return nil, "git ls-tree failed: " + f
	}
	blobs := map[string]string{}
	for _, ent := range wtSplitZ(r.Stdout) {
		meta, name, ok := strings.Cut(ent, "\t")
		f := strings.Fields(meta)
		if ok && len(f) == 3 && f[1] == "blob" && wtIsObjectID(f[2]) {
			blobs[name] = f[2]
		}
	}
	return blobs, ""
}

func (t *wtTick) scionProof(ctx context.Context, dir string, st *wtStatus) (bool, string) {
	if len(st.tracked)+len(st.untracked) > 0 {
		return false, ""
	}
	commit, _, why := t.origin(ctx)
	if why != "" {
		return false, why
	}
	r, err := t.git(ctx, dir, "log", "--format=%ct%x09%s", commit+"..HEAD")
	if f := wtFailure(r, err); f != "" {
		return false, "git log failed: " + f
	}
	subjects, oldest, ok := wtLocalSubjects(string(r.Stdout))
	if !ok {
		return false, ""
	}
	if len(subjects) == 0 {
		return true, ""
	}
	landed, why := t.scionSubjects(ctx, dir, commit, oldest)
	if why != "" {
		return false, why
	}
	for _, s := range subjects {
		if s == "" || !landed[s] {
			return false, ""
		}
	}
	return true, ""
}

func (t *wtTick) scionSubjects(ctx context.Context, dir, commit string, oldest time.Time) (map[string]bool, string) {
	since := strconv.FormatInt(oldest.Add(-wtScionSlack).Unix(), 10)
	r, err := t.git(ctx, dir, "log", "--format=%s", "--max-age="+since, "--grep=^"+wtScionTrailer, commit)
	if f := wtFailure(r, err); f != "" {
		return nil, "git log failed: " + f
	}
	landed := map[string]bool{}
	for _, s := range strings.Split(string(r.Stdout), "\n") {
		landed[s] = true
	}
	return landed, ""
}

func wtLocalSubjects(out string) (subjects []string, oldest time.Time, ok bool) {
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if line == "" {
			continue
		}
		sec, subject, found := strings.Cut(line, "\t")
		n, err := strconv.ParseInt(sec, 10, 64)
		if !found || err != nil {
			return nil, time.Time{}, false
		}
		ts := time.Unix(n, 0)
		if oldest.IsZero() || ts.Before(oldest) {
			oldest = ts
		}
		subjects = append(subjects, subject)
	}
	return subjects, oldest, true
}

func (t *wtTick) landedClean(ctx context.Context, c *wtCand) (arch wtArchived, why string, fatal error) {
	arch, why = t.archiveClean(ctx, c)
	if why != "" {
		return wtArchived{}, why, nil
	}
	if why := t.cleanLanded(ctx, c); why != "" {
		if arch.label != "" {
			why += " (the commits are kept on " + arch.label + ")"
		}
		return wtArchived{}, why, nil
	}
	t.logf("cleaned the dirt of the landed tree %s", c.path)
	return arch, "", nil
}

func (t *wtTick) cleanLanded(ctx context.Context, c *wtCand) string {
	st, commit, why := t.proveAgain(ctx, c)
	if why != "" {
		return why
	}
	lctx := wtLiteralPathspecs(ctx)
	if why := t.gitCleanPaths(lctx, c.path, st.untracked); why != "" {
		return why
	}
	if len(st.tracked) > 0 {
		if r, err := t.git(ctx, c.path, "add", "-u"); wtFailure(r, err) != "" {
			return "git add -u failed: " + wtFailure(r, err)
		}
	}
	if r, err := t.git(ctx, c.path, "switch", "--detach", "--quiet", commit); wtFailure(r, err) != "" {
		return "git switch failed: " + wtFailure(r, err)
	}
	if why := t.gitCleanPaths(lctx, c.path, st.generated); why != "" {
		return why
	}
	if d := t.dirty(ctx, c.path); d != "" {
		return "the tree is not clean after the clean-up: " + d
	}
	return ""
}

func (t *wtTick) proveAgain(ctx context.Context, c *wtCand) (st *wtStatus, commit, why string) {
	st, why = t.status(ctx, c.path)
	if why != "" {
		return nil, "", why
	}
	rule, why := t.landedDirt(ctx, c.path, st)
	switch {
	case why != "":
		return nil, "", why
	case rule == "":
		return nil, "", "the proof that the dirt is landed does not hold any more"
	}
	if why := t.untrackedProtected(ctx, c.path); why != "" {
		return nil, "", why
	}
	commit, _, why = t.origin(ctx)
	if why != "" {
		return nil, "", why
	}
	return st, commit, ""
}

func (t *wtTick) gitCleanPaths(ctx context.Context, dir string, paths []string) string {
	for part := range slices.Chunk(paths, wtProofChunk) {
		r, err := t.git(ctx, dir, append([]string{"clean", "-f", "-d", "--quiet", "--"}, part...)...)
		if f := wtFailure(r, err); f != "" {
			return "git clean failed: " + f
		}
	}
	return ""
}
