package usage

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	readChunk = 256 << 10
)

var maxLine = 32 << 20

type fileEntry struct {
	path    string
	rel     string
	harness string
	size    int64
	mtime   time.Time
}

func enumerate(claudeRoot, codexRoot string) []fileEntry {
	var out []fileEntry
	walk := func(root, harness string) {
		if root == "" {
			return
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
				return nil
			}
			info, ierr := d.Info()
			if ierr != nil || !info.Mode().IsRegular() {
				return nil
			}
			rel, rerr := filepath.Rel(root, p)
			if rerr != nil {
				rel = d.Name()
			}
			out = append(out, fileEntry{path: p, rel: filepath.ToSlash(rel), harness: harness, size: info.Size(), mtime: info.ModTime()})
			return nil
		})
	}
	walk(claudeRoot, HarnessClaude)
	walk(codexRoot, HarnessCodex)
	sort.SliceStable(out, func(i, j int) bool {
		si, sj := isSubagentPath(out[i].rel), isSubagentPath(out[j].rel)
		if si != sj {
			return sj
		}
		return out[i].path < out[j].path
	})
	return out
}

func isSubagentPath(rel string) bool {
	return strings.Contains("/"+rel, "/subagents/")
}

type limiter struct {
	rate  int64
	next  time.Time
	now   func() time.Time
	sleep func(time.Duration)
}

func (l *limiter) wait(n int) {
	if l.rate <= 0 {
		return
	}
	now := l.now()
	if l.next.Before(now) {
		l.next = now
	}
	l.next = l.next.Add(time.Duration(int64(n) * int64(time.Second) / l.rate))
	if d := l.next.Sub(now); d > 0 {
		l.sleep(d)
	}
}

type meterReader struct {
	ctx     context.Context
	r       io.Reader
	lim     *limiter
	onBytes func(int)
}

func (m *meterReader) Read(p []byte) (int, error) {
	if err := m.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) > readChunk {
		p = p[:readChunk]
	}
	n, err := m.r.Read(p)
	if n > 0 {
		m.onBytes(n)
		m.lim.wait(n)
	}
	return n, err
}

func readLine(br *bufio.Reader) (line []byte, n int, complete, tooLong bool, err error) {
	var acc []byte
	for {
		chunk, rerr := br.ReadSlice('\n')
		n += len(chunk)
		if !tooLong {
			if len(acc)+len(chunk) > maxLine {
				tooLong, acc = true, nil
			} else if rerr == nil && acc == nil {
				return bytes.TrimRight(chunk, "\r\n"), n, true, false, nil
			} else {
				acc = append(acc, chunk...)
			}
		}
		switch {
		case rerr == nil:
			return bytes.TrimRight(acc, "\r\n"), n, true, tooLong, nil
		case errors.Is(rerr, bufio.ErrBufferFull):
			continue
		case errors.Is(rerr, io.EOF):
			return acc, n, false, tooLong, nil
		default:
			return nil, n, false, tooLong, rerr
		}
	}
}

var (
	claudeHint = []byte(`"usage"`)
	codexHints = [][]byte{[]byte("token_count"), []byte("session_meta"), []byte("turn_context")}
)

func hasCodexHint(line []byte) bool {
	for _, h := range codexHints {
		if bytes.Contains(line, h) {
			return true
		}
	}
	return false
}

func (s *Service) ingestFile(ctx context.Context, ix *Index, f fileEntry, lim *limiter, cutoff time.Time) error {
	cur := ix.cursor(f.path)
	fh, err := os.Open(f.path)
	if err != nil {
		return err
	}
	defer func() { _ = fh.Close() }()
	if _, err := fh.Seek(cur.Offset, io.SeekStart); err != nil {
		return err
	}
	mr := &meterReader{ctx: ctx, r: io.LimitReader(fh, f.size-cur.Offset), lim: lim, onBytes: s.addBytes}
	br := bufio.NewReaderSize(mr, readChunk)

	project, role := fileProjectRole(f)
	fallbackSession := strings.TrimSuffix(filepath.Base(f.path), ".jsonl")
	st := codexStateCopy(cur)

	offset := cur.Offset
	for {
		line, n, complete, tooLong, rerr := readLine(br)
		if rerr != nil {
			return rerr
		}
		if !complete {
			break
		}
		offset += int64(n)
		if tooLong {
			ix.addParseError()
			continue
		}
		if len(line) == 0 {
			continue
		}
		ev, ok, err := parseIngestLine(f, st, line)
		if err != nil {
			ix.addParseError()
			continue
		}
		if !ok {
			continue
		}
		applyFileContext(&ev, f, project, role, fallbackSession)
		ix.add(ev, cutoff)
	}
	ix.setCursor(fileCursor(f, offset, st))
	return nil
}

func applyFileContext(ev *event, f fileEntry, project, role, fallbackSession string) {
	if f.harness == HarnessClaude {
		ev.project = project
		ev.role = role
		if ev.sidechain {
			ev.role = RoleSubagent
		}
	}
	if ev.sessionID == "" {
		ev.sessionID = fallbackSession
	}
}

func fileProjectRole(f fileEntry) (project, role string) {
	project, role = "", RoleMain
	if f.harness == HarnessClaude {
		project = claudeProject(f.rel)
		if isSubagentPath(f.rel) {
			role = RoleSubagent
		}
	}
	return project, role
}

func codexStateCopy(cur Cursor) *codexState {
	st := &codexState{}
	if cur.Codex != nil {
		*st = *cur.Codex
	}
	return st
}

func parseIngestLine(f fileEntry, st *codexState, line []byte) (ev event, ok bool, err error) {
	if f.harness == HarnessClaude {
		if !bytes.Contains(line, claudeHint) {
			return event{}, false, nil
		}
		return parseClaude(line)
	}
	if !hasCodexHint(line) {
		return event{}, false, nil
	}
	return parseCodex(line, st, f.mtime)
}

func fileCursor(f fileEntry, offset int64, st *codexState) Cursor {
	c := Cursor{Path: f.path, Size: f.size, MTimeNS: f.mtime.UnixNano(), Offset: offset}
	if f.harness == HarnessCodex {
		c.Codex = st
	}
	return c
}

func claudeProject(rel string) string {
	if i := strings.Index(rel, "/"); i > 0 {
		return rel[:i]
	}
	return "(root)"
}

func (ix *Index) cursor(path string) Cursor {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	if c := ix.files[path]; c != nil {
		return *c
	}
	return Cursor{Path: path}
}

func (ix *Index) setCursor(c Cursor) {
	ix.mu.Lock()
	ix.files[c.Path] = &c
	ix.mu.Unlock()
}
