package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

type fpStamp struct {
	kind  uint8
	size  int64
	mtime int64
}

func fpStampOf(fi os.FileInfo, err error) fpStamp {
	if err != nil || fi == nil {
		return fpStamp{}
	}
	s := fpStamp{kind: 3, size: fi.Size(), mtime: fi.ModTime().UnixNano()}
	switch {
	case fi.Mode().IsRegular():
		s.kind = 1
	case fi.IsDir():
		s.kind = 2
	}
	return s
}

type fpReadSet struct {
	mu sync.Mutex
	m  map[string]fpStamp
}

func (s *fpReadSet) add(key string, st fpStamp) {
	s.mu.Lock()
	if _, ok := s.m[key]; !ok {
		s.m[key] = st
	}
	s.mu.Unlock()
}

func (s *fpReadSet) Len() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}

func (s *fpReadSet) changed() bool { return s.changedKey() != "" }

func (s *fpReadSet) changedKey() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	keys := make([]string, 0, len(s.m))
	stamps := make([]fpStamp, 0, len(s.m))
	for k, v := range s.m {
		keys = append(keys, k)
		stamps = append(stamps, v)
	}
	s.mu.Unlock()
	for i, k := range keys {
		var now fpStamp
		switch k[0] {
		case 'L':
			now = fpStampOf(os.Lstat(k[2:]))
		case 'E':
			now = fpKindOnly(fpStampOf(os.Lstat(k[2:])))
		case 'K':
			now = fpKindOnly(fpStampOf(os.Stat(k[2:])))
		default:
			now = fpStampOf(os.Stat(k[2:]))
		}
		if now != stamps[i] {
			return k
		}
	}
	return ""
}

func fpKindOnly(st fpStamp) fpStamp {
	st.size, st.mtime = 0, 0
	return st
}

var (
	fpMu      sync.RWMutex
	fpSets    = map[*fpReadSet]struct{}{}
	fpRecords atomic.Int32
)

func fpRecord(build func()) *fpReadSet {
	set := &fpReadSet{m: map[string]fpStamp{}}
	fpMu.Lock()
	fpSets[set] = struct{}{}
	fpMu.Unlock()
	fpRecords.Add(1)
	defer func() {
		fpRecords.Add(-1)
		fpMu.Lock()
		delete(fpSets, set)
		fpMu.Unlock()
	}()
	build()
	return set
}

func fpNoteStamp(key string, st fpStamp) {
	fpMu.RLock()
	for s := range fpSets {
		s.add(key, st)
	}
	fpMu.RUnlock()
}

func fpOn() bool { return fpRecords.Load() != 0 }

func fpStat(p string) (os.FileInfo, error) {
	fi, err := os.Stat(p)
	if fpOn() {
		fpNoteStamp("S:"+p, fpStampOf(fi, err))
	}
	return fi, err
}

func fpLstat(p string) (os.FileInfo, error) {
	fi, err := os.Lstat(p)
	if fpOn() {
		fpNoteStamp("L:"+p, fpStampOf(fi, err))
	}
	return fi, err
}

func fpNote(p string) {
	if fpOn() {
		fi, err := os.Lstat(p)
		fpNoteStamp("L:"+p, fpStampOf(fi, err))
	}
}

func fpReadFile(p string) ([]byte, error) {
	if fpOn() {
		fi, err := os.Stat(p)
		fpNoteStamp("S:"+p, fpStampOf(fi, err))
	}
	return os.ReadFile(p)
}

func fpReadDir(p string) ([]os.DirEntry, error) {
	if fpOn() {
		fi, err := os.Stat(p)
		fpNoteStamp("S:"+p, fpStampOf(fi, err))
	}
	return os.ReadDir(p)
}

func fpStatKind(p string) (os.FileInfo, error) {
	fi, err := os.Stat(p)
	if fpOn() {
		fpNoteStamp("K:"+p, fpKindOnly(fpStampOf(fi, err)))
	}
	return fi, err
}

func fpLstatKind(p string) (os.FileInfo, error) {
	fi, err := os.Lstat(p)
	if fpOn() {
		fpNoteStamp("E:"+p, fpKindOnly(fpStampOf(fi, err)))
	}
	return fi, err
}

func fpNoteKind(p string) {
	if fpOn() {
		fi, err := os.Lstat(p)
		fpNoteStamp("E:"+p, fpKindOnly(fpStampOf(fi, err)))
	}
}

func fpPathExists(p string) bool {
	_, err := fpStatKind(p)
	return err == nil
}

func fpGitDirs(top string) (gitdir, common, link string) {
	gitdir = filepath.Join(top, ".git")
	common = gitdir
	fi, err := os.Lstat(gitdir)
	if err != nil || fi.IsDir() {
		return gitdir, common, ""
	}
	link = gitdir
	raw, err := os.ReadFile(link)
	rest, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir:")
	if err != nil || !ok {
		return gitdir, common, link
	}
	gitdir = fpAbsFrom(top, strings.TrimSpace(rest))
	common = gitdir
	if c, cerr := os.ReadFile(filepath.Join(gitdir, "commondir")); cerr == nil {
		common = fpAbsFrom(gitdir, strings.TrimSpace(string(c)))
	}
	return gitdir, common, link
}

func fpAbsFrom(base, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(base, p)
}

func fpGitPaths(dir string) []string {
	top := wscertGitTop(dir)
	if top == "" {
		return nil
	}
	gitdir, common, link := fpGitDirs(top)
	var out []string
	if link != "" {
		out = append(out, link, filepath.Join(gitdir, "commondir"))
	}
	out = append(out, filepath.Join(gitdir, "HEAD"))
	if head, err := os.ReadFile(filepath.Join(gitdir, "HEAD")); err == nil {
		if ref, ok := strings.CutPrefix(strings.TrimSpace(string(head)), "ref:"); ok {
			out = append(out, filepath.Join(common, strings.TrimSpace(ref)))
		}
	}
	return append(out,
		filepath.Join(common, "packed-refs"),
		filepath.Join(common, "refs", "remotes", "origin", "main"))
}

func fpNoteGit(dir string) {
	if !fpOn() {
		return
	}
	for _, p := range fpGitPaths(dir) {
		fpNote(p)
	}
}

func fpGitToken(dir string) string {
	var sb strings.Builder
	for _, p := range fpGitPaths(dir) {
		st := fpStampOf(os.Lstat(p))
		fmt.Fprintf(&sb, "%s|%d|%d|%d;", p, st.kind, st.size, st.mtime)
	}
	return sb.String()
}
