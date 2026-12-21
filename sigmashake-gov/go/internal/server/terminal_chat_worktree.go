package server

import (
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	chatGitFileMax     = 4096
	chatWorktreeMax    = 64
	chatGitWalkMax     = 64
	chatFileRefsMax    = 64
	chatGitDirPrefix   = "gitdir:"
	chatWorktreesEntry = "worktrees"
)

func chatReadSmall(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	b, err := io.ReadAll(io.LimitReader(f, chatGitFileMax))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

func chatAbsFrom(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(base, p))
}

func chatGitTop(start string) (string, os.FileInfo, bool) {
	p := start
	for i := 0; i < chatGitWalkMax; i++ {
		if st, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
			return p, st, true
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", nil, false
		}
		p = parent
	}
	return "", nil, false
}

func chatSameDir(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

func chatPlainDir(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.IsDir()
}

func chatPlainFile(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.Mode().IsRegular()
}

func chatGitFileTarget(base, path string) (string, bool) {
	if !chatPlainFile(path) {
		return "", false
	}
	body, ok := chatReadSmall(path)
	if !ok {
		return "", false
	}
	rest, ok := strings.CutPrefix(body, chatGitDirPrefix)
	if !ok {
		return "", false
	}
	return chatAbsFrom(base, strings.TrimSpace(rest)), true
}

func chatGitCommonDir(top string, dotGit os.FileInfo) (string, bool) {
	gitPath := filepath.Join(top, ".git")
	if dotGit.IsDir() {
		common, err := filepath.EvalSymlinks(gitPath)
		return common, err == nil
	}
	gitdir, ok := chatGitFileTarget(top, gitPath)
	if !ok {
		return "", false
	}
	realGitdir, err := filepath.EvalSymlinks(gitdir)
	if err != nil {
		return "", false
	}
	pointer, ok := chatReadSmall(filepath.Join(realGitdir, "gitdir"))
	if !ok || !chatSameDir(chatAbsFrom(realGitdir, pointer), gitPath) {
		return "", false
	}
	commonRaw := filepath.Dir(filepath.Dir(realGitdir))
	if c, ok := chatReadSmall(filepath.Join(realGitdir, "commondir")); ok && c != "" {
		commonRaw = chatAbsFrom(realGitdir, c)
	}
	common, err := filepath.EvalSymlinks(commonRaw)
	if err != nil || filepath.Dir(realGitdir) != filepath.Join(common, chatWorktreesEntry) {
		return "", false
	}
	return common, true
}

func chatLinkedEntryRoot(common, entry string) (string, bool) {
	entryDir := filepath.Join(common, chatWorktreesEntry, entry)
	if !chatPlainDir(entryDir) {
		return "", false
	}
	if real, err := filepath.EvalSymlinks(entryDir); err != nil || real != entryDir {
		return "", false
	}
	pointer, ok := chatReadSmall(filepath.Join(entryDir, "gitdir"))
	if !ok || pointer == "" || !filepath.IsAbs(pointer) || filepath.Base(pointer) != ".git" {
		return "", false
	}
	wt := filepath.Dir(filepath.Clean(pointer))
	if !chatPlainDir(wt) {
		return "", false
	}
	target, ok := chatGitFileTarget(wt, filepath.Join(wt, ".git"))
	if !ok || !chatSameDir(target, entryDir) {
		return "", false
	}
	return wt, true
}

func chatWorktreeEntryNames(common string) []string {
	f, err := os.Open(filepath.Join(common, chatWorktreesEntry))
	if err != nil {
		return nil
	}
	defer f.Close()
	entries, err := f.ReadDir(chatWorktreeMax * 2)
	if err != nil && len(entries) == 0 {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func chatCandidateWorktrees(common string) []string {
	var out []string
	if filepath.Base(common) == ".git" {
		main := filepath.Dir(common)
		if chatPlainDir(filepath.Join(main, ".git")) && chatSameDir(filepath.Join(main, ".git"), common) {
			out = append(out, main)
		}
	}
	for _, name := range chatWorktreeEntryNames(common) {
		if len(out) >= chatWorktreeMax {
			break
		}
		if wt, ok := chatLinkedEntryRoot(common, name); ok {
			out = append(out, wt)
		}
	}
	return out
}

func chatLinkedWorktrees(root string) []string {
	top, dotGit, ok := chatGitTop(root)
	if !ok {
		return nil
	}
	common, ok := chatGitCommonDir(top, dotGit)
	if !ok {
		return nil
	}
	var roots []string
	for _, wt := range chatCandidateWorktrees(common) {
		real, err := filepath.EvalSymlinks(wt)
		if err != nil || !chatPlainDir(real) {
			continue
		}
		if within, cmp, _ := chatRelWithin(real, root); cmp && within {
			continue
		}
		if chatUnsafeRoot(real) {
			continue
		}
		roots = append(roots, real)
	}
	return roots
}

type chatRootsFn func(root string) []string

func chatPickRoot(root, given, raw string, extras chatRootsFn) (string, string, bool) {
	if rel, ok := chatRelUnderRoot(root, given, raw); ok {
		return root, rel, true
	}
	if extras == nil {
		return "", "", false
	}
	abs := chatAbsFrom(root, raw)
	for _, er := range extras(root) {
		if rel, ok := chatRelUnderRoot(er, er, abs); ok {
			return er, rel, true
		}
	}
	return "", "", false
}

func chatMemoRoots() chatRootsFn {
	var cached []string
	done := false
	return func(root string) []string {
		if !done {
			cached = chatLinkedWorktrees(root)
			done = true
		}
		return cached
	}
}

var (
	chatMdLink    = lazyRe(`!?\[[^\]\n]*\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"\n]*")?\s*\)`)
	chatBareToken = lazyRe("[^\\s\"'`<>()\\[\\]{}|,;]+")
	chatLeadEmph  = lazyRe(`^[*_]+`)
	chatTrailPunc = lazyRe(`[.:!?*_~]+$`)
	chatScheme    = lazyRe(`(?i)^[a-z][a-z0-9+.-]*:`)
	chatExplicit  = lazyRe(`^(/|\./|\.\./)`)
)

var chatRefExts = map[string]bool{
	"png": true, "jpg": true, "jpeg": true, "gif": true, "webp": true, "svg": true, "bmp": true, "avif": true, "ico": true,
	"mp4": true, "webm": true, "mov": true, "m4v": true, "ogv": true,
	"mp3": true, "wav": true, "ogg": true, "oga": true, "m4a": true, "flac": true, "aac": true, "opus": true,
	"html": true, "htm": true,
	"pdf": true, "txt": true, "md": true, "markdown": true, "json": true, "csv": true, "log": true,
}

func chatRefFrom(raw string, needSeparator bool) (string, bool) {
	p := chatTrailPunc().ReplaceAllString(chatLeadEmph().ReplaceAllString(raw, ""), "")
	if p == "" || chatScheme().MatchString(p) || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "~") {
		return "", false
	}
	if needSeparator {
		first, _, hasSep := strings.Cut(p, "/")
		if !hasSep || !(chatExplicit().MatchString(p) || !strings.Contains(first, ".")) {
			return "", false
		}
	}
	dot := strings.LastIndexByte(p, '.')
	if dot < 0 || !chatRefExts[strings.ToLower(p[dot+1:])] {
		return "", false
	}
	return p, true
}

func chatFileRefsOf(text string, add func(string) bool) {
	masked := []byte(text)
	for _, m := range chatMdLink().FindAllStringSubmatchIndex(text, -1) {
		target := text[m[2]:m[3]]
		if cut := strings.IndexAny(target, "?#"); cut >= 0 {
			target = target[:cut]
		}
		if p, ok := chatRefFrom(target, false); ok && !add(p) {
			return
		}
		for i := m[0]; i < m[1]; i++ {
			masked[i] = ' '
		}
	}
	for _, tok := range chatBareToken().FindAllString(string(masked), -1) {
		if p, ok := chatRefFrom(tok, true); ok && !add(p) {
			return
		}
	}
}

func chatBlockTexts(blocks []chatBlock) []string {
	var out []string
	for i := range blocks {
		switch blocks[i].Kind {
		case "text", "tool_result":
			out = append(out, blocks[i].Text)
		case "tool":
			out = append(out, blocks[i].Summary)
		}
	}
	return out
}

func chatFileServed(cwd, path string, extras chatRootsFn) bool {
	_, status, _ := chatResolvePolicy(cwd, path, chatFileType, extras)
	return status == 0
}

func annotateChatFiles(msgs []chatMessage, cwd string) {
	extras := chatMemoRoots()
	verdict := map[string]bool{}
	for i := range msgs {
		files := map[string]bool{}
		add := func(p string) bool {
			if _, seen := files[p]; seen {
				return true
			}
			served, known := verdict[p]
			if !known {
				served = chatFileServed(cwd, p, extras)
				verdict[p] = served
			}
			files[p] = served
			return len(files) < chatFileRefsMax
		}
		for _, text := range chatBlockTexts(msgs[i].Blocks) {
			chatFileRefsOf(text, add)
		}
		if len(files) > 0 {
			msgs[i].Files = files
		}
	}
}
