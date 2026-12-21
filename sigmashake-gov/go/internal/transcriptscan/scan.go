package transcriptscan

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
)

var readerPool = sync.Pool{New: func() any { return bufio.NewReaderSize(nil, 1<<20) }}

var maxLine = 64 << 20

type Root struct {
	Agent string
	Dir   string
}

type Options struct {
	Roots     []Root
	Workers   int
	OnFinding func(Finding)
	Files     []string
}

type Finding struct {
	Agent          string `json:"agent"`
	Session        string `json:"session"`
	Time           string `json:"time"`
	Location       string `json:"location"`
	Tool           string `json:"tool,omitempty"`
	SentToProvider bool   `json:"sent_to_provider"`
	Type           string `json:"type"`
	Masked         string `json:"masked"`
	Count          int    `json:"count"`
	FixRule        string `json:"fix_rule,omitempty"`
	Fix            string `json:"fix"`
	File           string `json:"file"`
	Line           int    `json:"line"`
}

type Skip struct {
	Agent       string `json:"agent,omitempty"`
	Path        string `json:"path"`
	Reason      string `json:"reason"`
	ReadFailure bool   `json:"read_failure,omitempty"`
}

type ScannedRoot struct {
	Agent string `json:"agent"`
	Dir   string `json:"dir"`
	Files int    `json:"files"`
}

type Summary struct {
	Findings       int `json:"findings"`
	Sessions       int `json:"sessions"`
	Files          int `json:"files"`
	SentToProvider int `json:"sent_to_provider"`
}

type Result struct {
	Summary    Summary       `json:"summary"`
	Findings   []Finding     `json:"findings"`
	Scanned    []ScannedRoot `json:"scanned"`
	NotScanned []Skip        `json:"not_scanned"`
	FilesRead  []string      `json:"-"`
}

func (f Finding) LocationText() string {
	if f.Tool != "" && (f.Location == LocToolInput || f.Location == LocToolResult) {
		return f.Location + " " + f.Tool
	}
	return f.Location
}

type fileEntry struct {
	agent   string
	path    string
	real    string
	root    string
	viaLink bool
}

type fileResult struct {
	findings []Finding
	skips    []Skip
	read     bool
}

func Scan(ctx context.Context, opts Options) (*Result, error) {
	res := &Result{Findings: []Finding{}, Scanned: []ScannedRoot{}, NotScanned: []Skip{}}
	files, missing := onlyFiles(discover(opts.Roots, res), opts.Files)
	res.NotScanned = append(res.NotScanned, missing...)
	res.Summary.Files = len(files)

	done, wg := startScanWorkers(ctx, files, opts.Workers)

	sessions := map[string]bool{}
	err := collectScanResults(ctx, opts, res, files, done, sessions)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		go wg.Wait()
		return res, err
	}
	wg.Wait()
	res.Summary.Findings = len(res.Findings)
	res.Summary.Sessions = len(sessions)
	return res, nil
}

var scanFileHook func(path string)

func scanFileSafe(ctx context.Context, fe fileEntry) (fr fileResult) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("[transcriptscan] internal error while scanning a file (%T)", v)
			fr = fileResult{skips: []Skip{{Agent: fe.agent, Path: fe.path, Reason: "internal error", ReadFailure: true}}}
		}
	}()
	if scanFileHook != nil {
		scanFileHook(fe.path)
	}
	return scanFile(ctx, fe)
}

func onlyFiles(files []fileEntry, list []string) ([]fileEntry, []Skip) {
	if list == nil {
		return files, nil
	}
	found := make(map[string]bool, len(files))
	for _, fe := range files {
		found[filepath.Clean(fe.path)] = true
	}
	want := make(map[string]bool, len(list))
	var missing []Skip
	for _, p := range list {
		key := filepath.Clean(p)
		if want[key] {
			continue
		}
		want[key] = true
		if !found[key] {
			missing = append(missing, Skip{Path: p, Reason: "not found under the scan roots", ReadFailure: true})
		}
	}
	out := files[:0:0]
	for _, fe := range files {
		if want[filepath.Clean(fe.path)] {
			out = append(out, fe)
		}
	}
	return out, missing
}

func startScanWorkers(ctx context.Context, files []fileEntry, workers int) ([]chan fileResult, *sync.WaitGroup) {
	if workers <= 0 {
		workers = min(runtime.NumCPU(), 32)
	}
	done := make([]chan fileResult, len(files))
	for i := range done {
		done[i] = make(chan fileResult, 1)
	}
	jobs := make(chan int)
	wg := &sync.WaitGroup{}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				done[i] <- scanFileSafe(ctx, files[i])
			}
		}()
	}
	go func() {
		defer close(jobs)
		for i := range files {
			select {
			case jobs <- i:
			case <-ctx.Done():
				return
			}
		}
	}()
	return done, wg
}

func collectScanResults(ctx context.Context, opts Options, res *Result, files []fileEntry, done []chan fileResult, sessions map[string]bool) error {
	for i := range files {
		var fr fileResult
		select {
		case fr = <-done[i]:
		case <-ctx.Done():
			return ctx.Err()
		}
		res.NotScanned = append(res.NotScanned, fr.skips...)
		if fr.read && opts.Files != nil {
			res.FilesRead = append(res.FilesRead, files[i].path)
		}
		for _, f := range fr.findings {
			res.Findings = append(res.Findings, f)
			sessions[f.Agent+"/"+f.Session] = true
			if f.SentToProvider {
				res.Summary.SentToProvider++
			}
			if opts.OnFinding != nil {
				opts.OnFinding(f)
			}
		}
	}
	return nil
}

func discover(roots []Root, res *Result) []fileEntry {
	var files []fileEntry
	for _, r := range roots {
		//goperf:ignore GP003 each root yields a variable number of transcript files, so the count is not known before the loop
		files = append(files, discoverRoot(r, res)...)
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].path < files[j].path })
	return files
}

func discoverRoot(r Root, res *Result) []fileEntry {
	label := r.Agent
	if label == "" {
		label = "transcripts"
	}
	skip := func(path, reason string, failure bool) {
		res.NotScanned = append(res.NotScanned, Skip{Agent: r.Agent, Path: path, Reason: reason, ReadFailure: failure})
	}
	realDir, ok := resolveRootDir(r, skip)
	if !ok {
		return nil
	}
	found := walkTranscripts(r, realDir, skip)
	if len(found) == 0 {
		skip(r.Dir, "no .jsonl transcript files", false)
		return nil
	}
	res.Scanned = append(res.Scanned, ScannedRoot{Agent: label, Dir: r.Dir, Files: len(found)})
	return found
}

func resolveRootDir(r Root, skip func(path, reason string, failure bool)) (string, bool) {
	info, err := os.Stat(r.Dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		skip(r.Dir, "directory not found", false)
		return "", false
	case err != nil:
		skip(r.Dir, "cannot read: "+errText(err), true)
		return "", false
	case !info.IsDir():
		skip(r.Dir, "not a directory", true)
		return "", false
	}
	realDir, err := filepath.EvalSymlinks(r.Dir)
	if err != nil {
		skip(r.Dir, "cannot read: "+errText(err), true)
		return "", false
	}
	return realDir, true
}

func walkTranscripts(r Root, realDir string, skip func(path, reason string, failure bool)) []fileEntry {
	var found []fileEntry
	_ = filepath.WalkDir(realDir, func(p string, d fs.DirEntry, werr error) error {
		shown := shownPath(r.Dir, realDir, p)
		if werr != nil {
			skip(shown, "cannot read: "+errText(werr), true)
			return nil
		}
		if fe, ok := transcriptEntry(skip, r, realDir, shown, p, d); ok {
			found = append(found, fe)
		}
		return nil
	})
	return found
}

func transcriptEntry(skip func(path, reason string, failure bool), r Root, realDir, shown, p string, d fs.DirEntry) (fileEntry, bool) {
	if d.Type()&fs.ModeSymlink != 0 {
		fe, ok := followLink(skip, r.Agent, shown, p, d.Name())
		if ok {
			fe.root = realDir
		}
		return fe, ok
	}
	if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
		return fileEntry{}, false
	}
	if fi, ierr := d.Info(); ierr == nil && fi.Mode().IsRegular() {
		return fileEntry{agent: r.Agent, path: shown, real: p, root: realDir}, true
	}
	return fileEntry{}, false
}

func shownPath(orig, realDir, p string) string {
	rel, err := filepath.Rel(realDir, p)
	if err != nil || rel == "." {
		return orig
	}
	return filepath.Join(orig, rel)
}

func followLink(skip func(path, reason string, failure bool), agent, shown, p, name string) (fileEntry, bool) {
	isJSONL := strings.HasSuffix(name, ".jsonl")
	target, err := os.Stat(p)
	switch {
	case err != nil:
		if isJSONL {
			skip(shown, "broken link", true)
		}
	case target.IsDir():
		skip(shown, "directory link not followed", true)
	case !isJSONL:
	case !target.Mode().IsRegular():
		skip(shown, "link target is not a regular file", true)
	default:
		return fileEntry{agent: agent, path: shown, real: p, viaLink: true}, true
	}
	return fileEntry{}, false
}

func errText(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

type rawFinding struct {
	f         Finding
	target    string
	callID    string
	hash      uint64
	writeRule string
	echo      bool
}

func scanFile(ctx context.Context, fe fileEntry) fileResult {
	f, reason := openRegular(fe)
	if f == nil {
		return fileResult{skips: []Skip{{Agent: fe.agent, Path: fe.path, Reason: reason, ReadFailure: true}}}
	}
	defer f.Close()
	raw, skips := readFindings(ctx, f, fe)
	var tools map[string]toolUse
	if want := unresolvedCalls(raw); len(want) > 0 && ctx.Err() == nil {
		if _, err := f.Seek(0, io.SeekStart); err == nil {
			tools = lookupTools(ctx, f, fe, want)
		}
	}
	fr := finalize(raw, skips, tools)
	fr.read = !hasReadError(skips)
	return fr
}

func hasReadError(skips []Skip) bool {
	for _, s := range skips {
		if strings.HasPrefix(s.Reason, "read error after line") {
			return true
		}
	}
	return false
}

func openRegular(fe fileEntry) (*os.File, string) {
	return openChecked(fe, openNoBlock)
}

func openChecked(fe fileEntry, open func(string) (*os.File, error)) (*os.File, string) {
	p := fe.real
	if p == "" {
		p = fe.path
	}
	f, err := open(p)
	if err != nil {
		return nil, "cannot open: " + errText(err)
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, "not a regular file"
	}
	if fe.root != "" && !fe.viaLink {
		if reason := checkUnderRoot(fe.root, p, fi); reason != "" {
			f.Close()
			return nil, reason
		}
	}
	return f, ""
}

func checkUnderRoot(root, p string, opened os.FileInfo) string {
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "changed during the scan"
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "outside the scan root"
	}
	if cur, err := os.Stat(resolved); err != nil || !os.SameFile(opened, cur) {
		return "changed during the scan"
	}
	return ""
}

func scanReader(ctx context.Context, r io.Reader, fe fileEntry) fileResult {
	raw, skips := readFindings(ctx, r, fe)
	return finalize(raw, skips, nil)
}

func readFindings(ctx context.Context, r io.Reader, fe fileEntry) ([]rawFinding, []Skip) {
	var raw []rawFinding
	var skips []Skip
	st := &fileState{agent: fe.agent}
	tooLong := 0
	lineNo := 0
	rerr := eachLine(r, func(line []byte, over bool) bool {
		lineNo++
		if ctx.Err() != nil {
			return false
		}
		if over {
			tooLong++
			return true
		}
		if lineNo > 1 && !needsParse(line) {
			return true
		}
		raw = appendLine(raw, st, fe, st.parseLine(line), lineNo)
		return true
	})
	if rerr != nil && ctx.Err() == nil {
		skips = append(skips, Skip{Agent: fe.agent, Path: fe.path, Reason: "read error after line " + strconv.Itoa(lineNo), ReadFailure: true})
	}
	if tooLong > 0 {
		skips = append(skips, Skip{Agent: fe.agent, Path: fe.path, Reason: strconv.Itoa(tooLong) + " line(s) over the size limit skipped", ReadFailure: true})
	}
	return raw, skips
}

type lineKey struct {
	loc  string
	typ  string
	hash uint64
}

func appendLine(raw []rawFinding, st *fileState, fe fileEntry, spans []span, lineNo int) []rawFinding {
	if !hasEchoSpan(spans) {
		for _, sp := range spans {
			raw = appendRaw(raw, st, fe, sp, lineNo)
		}
		return raw
	}
	return appendEchoLine(raw, st, fe, spans, lineNo)
}

func hasEchoSpan(spans []span) bool {
	for _, sp := range spans {
		if sp.echo {
			return true
		}
	}
	return false
}

func appendEchoLine(raw []rawFinding, st *fileState, fe fileEntry, spans []span, lineNo int) []rawFinding {
	seen := map[lineKey]bool{}
	for _, sp := range spans {
		if sp.echo {
			continue
		}
		n := len(raw)
		raw = appendRaw(raw, st, fe, sp, lineNo)
		for _, r := range raw[n:] {
			seen[lineKey{r.f.Location, r.f.Type, r.hash}] = true
		}
	}
	for _, sp := range spans {
		if !sp.echo {
			continue
		}
		raw = appendEchoSpan(raw, seen, st, fe, sp, lineNo)
	}
	return raw
}

func appendEchoSpan(raw []rawFinding, seen map[lineKey]bool, st *fileState, fe fileEntry, sp span, lineNo int) []rawFinding {
	n := len(raw)
	raw = appendRaw(raw, st, fe, sp, lineNo)
	kept := raw[:n]
	for _, r := range raw[n:] {
		k := lineKey{r.f.Location, r.f.Type, r.hash}
		if !seen[k] {
			seen[k] = true
			kept = append(kept, r)
		}
	}
	return kept
}

func appendRaw(raw []rawFinding, st *fileState, fe fileEntry, sp span, lineNo int) []rawFinding {
	for _, m := range FindSecrets(sp.text) {
		session := st.sessionID
		if session == "" {
			session = strings.TrimSuffix(filepath.Base(fe.path), ".jsonl")
		}
		raw = append(raw, rawFinding{
			f: Finding{
				Agent: st.agent, Session: session, Time: st.time, Location: sp.loc, Tool: sp.tool,
				SentToProvider: sentToProvider(sp.loc), Type: m.Type, Masked: m.Masked, Count: 1,
				File: fe.path, Line: lineNo,
			},
			target: sp.target, callID: sp.callID, hash: m.Hash, writeRule: m.WriteRule, echo: sp.echo,
		})
	}
	return raw
}

func unresolvedCalls(raw []rawFinding) map[string]bool {
	var want map[string]bool
	for _, r := range raw {
		if r.f.Location == LocToolResult && r.f.Tool == "" && r.callID != "" {
			if want == nil {
				want = map[string]bool{}
			}
			want[r.callID] = true
		}
	}
	return want
}

func lookupTools(ctx context.Context, r io.Reader, fe fileEntry, want map[string]bool) map[string]toolUse {
	st := &fileState{agent: fe.agent}
	ids := make([][]byte, 0, len(want))
	for id := range want {
		ids = append(ids, []byte(id))
	}
	_ = eachLine(r, func(line []byte, over bool) bool {
		if ctx.Err() != nil {
			return false
		}
		if over || !hasToolMarker(line) || !mentionsAny(line, ids) {
			return true
		}
		st.parseLine(line)
		for id := range want {
			if _, ok := st.tools[id]; !ok {
				return true
			}
		}
		return false
	})
	return st.tools
}

func finalize(raw []rawFinding, skips []Skip, tools map[string]toolUse) fileResult {
	fr := fileResult{skips: skips}
	merge := map[mergeKey]int{}
	echoOnly := map[int]bool{}
	for _, r := range raw {
		f, target := r.f, r.target
		if f.Tool == "" && r.callID != "" {
			if u, ok := tools[r.callID]; ok {
				f.Tool, target = u.name, u.target
			}
		}
		rule, fix := Fix(f.Location, f.Tool, target, r.writeRule)
		f.Session, f.Tool = safeText(f.Session), safeText(f.Tool)
		k := mergeKey{f.Session, f.Location, f.Tool, f.Type, r.hash}
		f.FixRule, f.Fix = rule, fix
		if i, ok := merge[k]; ok {
			switch {
			case r.echo:
			case echoOnly[i]:
				fr.findings[i] = f
				delete(echoOnly, i)
			default:
				fr.findings[i].Count++
			}
			continue
		}
		merge[k] = len(fr.findings)
		if r.echo {
			echoOnly[len(fr.findings)] = true
		}
		fr.findings = append(fr.findings, f)
	}
	return fr
}

const maxName = 80

func safeText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == 0x2028 || r == 0x2029 {
			return '?'
		}
		return r
	}, s)
	if Guard(s) != s {
		return secretmask.Redacted
	}
	return cutAtRune(s, maxName)
}

func cutAtRune(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

type mergeKey struct {
	session, loc, tool, typ string
	hash                    uint64
}

func eachLine(r io.Reader, fn func(line []byte, over bool) bool) error {
	br := readerPool.Get().(*bufio.Reader)
	br.Reset(r)
	defer func() {
		br.Reset(nil)
		readerPool.Put(br)
	}()
	var lr lineCollector
	for {
		chunk, err := br.ReadSlice('\n')
		if lr.isWholeLine(chunk, err) {
			if !fn(trimEOL(chunk), false) {
				return nil
			}
			continue
		}
		lr.take(chunk)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if lr.lineEnded(err) && !lr.emit(fn) {
			return nil
		}
		if err != nil {
			return lineReadEnd(err)
		}
	}
}

type lineCollector struct {
	acc  lineAcc
	over bool
}

func (lr *lineCollector) isWholeLine(chunk []byte, err error) bool {
	return err == nil && len(lr.acc.buf) == 0 && !lr.over && len(chunk) <= maxLine
}

func (lr *lineCollector) take(chunk []byte) {
	if lr.over {
		return
	}
	if len(lr.acc.buf)+len(chunk) > maxLine {
		lr.over = true
		lr.acc.reset()
		return
	}
	lr.acc.buf = append(lr.acc.buf, chunk...)
}

func (lr *lineCollector) lineEnded(err error) bool {
	return err == nil || (errors.Is(err, io.EOF) && (len(lr.acc.buf) > 0 || lr.over))
}

func (lr *lineCollector) emit(fn func(line []byte, over bool) bool) bool {
	line := lr.acc.buf
	if lr.over {
		line = nil
	}
	if !fn(trimEOL(line), lr.over) {
		return false
	}
	lr.acc.reset()
	lr.over = false
	return true
}

func lineReadEnd(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

const keepBuf = 1 << 20

type lineAcc struct{ buf []byte }

func (a *lineAcc) reset() {
	if cap(a.buf) > keepBuf {
		a.buf = nil
		return
	}
	a.buf = a.buf[:0]
}

func trimEOL(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}
