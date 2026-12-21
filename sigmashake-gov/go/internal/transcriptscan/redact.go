package transcriptscan

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const DefaultMinIdle = 2 * time.Minute

const maxEscapeDepth = 3

const maskLabel = "[REDACTED]"

const (
	reasonInUse      = "in use, try again later"
	reasonChanged    = "changed during redact"
	reasonLink       = "link refused"
	reasonHardLink   = "hard link refused"
	reasonNotInRoots = "not a transcript file under the scan roots"
)

type RedactOptions struct {
	Roots   []Root
	Files   []string
	DryRun  bool
	MinIdle time.Duration
	Now     func() time.Time
}

type RedactResult struct {
	Files        int    `json:"files"`
	FilesChanged int    `json:"files_changed"`
	Redacted     int    `json:"redacted"`
	Unlocated    int    `json:"unlocated"`
	Skipped      []Skip `json:"skipped"`
}

type edit struct {
	off  int64
	old  []byte
	mask []byte
}

type filePlan struct {
	groups    [][]edit
	redacted  int
	unlocated int
}

type lineOutcome struct {
	edits     []edit
	unlocated int
}

type byteRange struct{ a, b int }

type redactConfig struct {
	dry     bool
	minIdle time.Duration
	now     func() time.Time
}

type fileOutcome struct {
	examined  bool
	changed   bool
	redacted  int
	unlocated int
	skip      *Skip
}

func (r *RedactResult) add(o fileOutcome) {
	if o.examined {
		r.Files++
	}
	if o.changed {
		r.FilesChanged++
	}
	r.Redacted += o.redacted
	r.Unlocated += o.unlocated
	if o.skip != nil {
		r.Skipped = append(r.Skipped, *o.skip)
	}
}

func Redact(ctx context.Context, opts RedactOptions) (*RedactResult, error) {
	res := &RedactResult{Skipped: []Skip{}}
	cfg := redactConfig{dry: opts.DryRun, minIdle: opts.MinIdle, now: opts.Now}
	if cfg.minIdle <= 0 {
		cfg.minIdle = DefaultMinIdle
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	for _, fe := range redactTargets(opts, res) {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		res.add(redactFile(ctx, fe, cfg))
	}
	return res, nil
}

func redactTargets(opts RedactOptions, res *RedactResult) []fileEntry {
	if opts.Files != nil && len(opts.Files) == 0 {
		return nil
	}
	found := discover(opts.Roots, &Result{})
	if opts.Files == nil {
		return found
	}
	byPath := make(map[string]fileEntry, len(found))
	for _, fe := range found {
		byPath[filepath.Clean(fe.path)] = fe
	}
	var out []fileEntry
	seen := map[string]bool{}
	for _, p := range opts.Files {
		key := filepath.Clean(p)
		if seen[key] {
			continue
		}
		seen[key] = true
		if fe, ok := byPath[key]; ok {
			out = append(out, fe)
		} else {
			res.Skipped = append(res.Skipped, Skip{Path: p, Reason: reasonNotInRoots})
		}
	}
	return out
}

func entryPath(fe fileEntry) string {
	if fe.real != "" {
		return fe.real
	}
	return fe.path
}

func skipOutcome(fe fileEntry, reason string) fileOutcome {
	return fileOutcome{skip: &Skip{Agent: fe.agent, Path: fe.path, Reason: reason}}
}

func refuseLink(fe fileEntry) string {
	if fe.viaLink {
		return reasonLink
	}
	fi, err := os.Lstat(entryPath(fe))
	if err != nil {
		return "cannot open: " + errText(err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return reasonLink
	}
	return ""
}

func redactFile(ctx context.Context, fe fileEntry, cfg redactConfig) fileOutcome {
	if reason := refuseLink(fe); reason != "" {
		return skipOutcome(fe, reason)
	}
	f, reason := openChecked(fe, openReadWrite)
	if f == nil {
		return skipOutcome(fe, reason)
	}
	defer f.Close()
	return redactOpen(ctx, f, fe, cfg)
}

func redactOpen(ctx context.Context, f *os.File, fe fileEntry, cfg redactConfig) fileOutcome {
	fi, err := f.Stat()
	if err != nil {
		return skipOutcome(fe, "cannot read: "+errText(err))
	}
	if linkCount(fi) > 1 {
		return skipOutcome(fe, reasonHardLink)
	}
	if cfg.now().Sub(fi.ModTime()) < cfg.minIdle {
		return skipOutcome(fe, reasonInUse)
	}
	plan, err := planFile(ctx, f, fi.Size())
	if err != nil {
		return skipOutcome(fe, "read error: "+errText(err))
	}
	out := fileOutcome{examined: true, unlocated: plan.unlocated}
	if len(plan.groups) == 0 {
		return out
	}
	if cfg.dry {
		out.changed, out.redacted = true, plan.redacted
		return out
	}
	done, reason := applyPlan(f, plan.groups)
	out.redacted, out.changed = done, done > 0
	if reason != "" {
		s := Skip{Agent: fe.agent, Path: fe.path, Reason: reason}
		out.skip = &s
	}
	return out
}

func planFile(ctx context.Context, f *os.File, size int64) (filePlan, error) {
	lr := &lineReader{br: bufio.NewReaderSize(io.NewSectionReader(f, 0, size), 1<<20)}
	var plan filePlan
	for {
		if err := ctx.Err(); err != nil {
			return plan, err
		}
		line, off, err := lr.next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return plan, nil
			}
			return plan, err
		}
		o := planLine(line, off)
		plan.unlocated += o.unlocated
		if len(o.edits) > 0 {
			plan.groups = append(plan.groups, o.edits)
			plan.redacted += len(o.edits)
		}
	}
}

type lineReader struct {
	br  *bufio.Reader
	pos int64
	acc []byte
}

func (lr *lineReader) next() ([]byte, int64, error) {
	off := lr.pos
	chunk, err := lr.br.ReadSlice('\n')
	switch {
	case err == nil:
		lr.pos += int64(len(chunk))
		if len(chunk) > maxLine {
			return nil, off, nil
		}
		return trimEOL(chunk), off, nil
	case errors.Is(err, bufio.ErrBufferFull):
		return lr.nextLong(chunk, off)
	}
	return nil, off, err
}

func (lr *lineReader) nextLong(first []byte, off int64) ([]byte, int64, error) {
	if cap(lr.acc) > keepBuf {
		lr.acc = nil
	}
	lr.acc = append(lr.acc[:0], first...)
	n, over := len(first), false
	for {
		chunk, err := lr.br.ReadSlice('\n')
		n += len(chunk)
		if over = over || n > maxLine; !over {
			lr.acc = append(lr.acc, chunk...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			return nil, off, err
		}
		lr.pos += int64(n)
		if over {
			return nil, off, nil
		}
		return trimEOL(lr.acc), off, nil
	}
}

func planLine(line []byte, off int64) lineOutcome {
	if !lineMayMatch(line) {
		return lineOutcome{}
	}
	vals := lineSecretValues(line)
	if len(vals) == 0 {
		return lineOutcome{}
	}
	ranges, located := locateValues(line, vals)
	if len(ranges) == 0 {
		return lineOutcome{unlocated: len(vals)}
	}
	ranges = mergeRanges(ranges)
	if !redactionHolds(line, ranges, valueHashes(located)) {
		return lineOutcome{unlocated: len(vals)}
	}
	return lineOutcome{edits: makeEdits(line, ranges, off), unlocated: len(vals) - len(located)}
}

func lineSecretValues(line []byte) []string {
	var st fileState
	seen := map[string]bool{}
	var out []string
	for _, sp := range st.parseLine(line) {
		for _, vs := range findSecretValues(sp.text) {
			if v := sp.text[vs.start:vs.end]; !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}

func valueHashes(vals []string) map[uint64]bool {
	m := make(map[uint64]bool, len(vals))
	for _, v := range vals {
		m[hash64(v)] = true
	}
	return m
}

func locateValues(line []byte, vals []string) ([]byteRange, []string) {
	var ranges []byteRange
	var located []string
	for _, v := range vals {
		n := len(ranges)
		for _, form := range encodedForms(v) {
			ranges = appendOccurrences(ranges, line, []byte(form))
		}
		if len(ranges) > n {
			located = append(located, v)
		}
	}
	return ranges, located
}

func appendOccurrences(ranges []byteRange, line, form []byte) []byteRange {
	for pos := 0; pos < len(line); {
		i := bytes.Index(line[pos:], form)
		if i < 0 {
			break
		}
		a := pos + i
		ranges = append(ranges, byteRange{a, a + len(form)})
		pos = a + len(form)
	}
	return ranges
}

func encodedForms(v string) []string {
	seen := map[string]bool{}
	var out []string
	for _, html := range []bool{false, true} {
		for _, slash := range []bool{false, true} {
			s := v
			for depth := 0; depth < maxEscapeDepth; depth++ {
				s = jsonEscape(s, html, slash)
				if !seen[s] {
					seen[s] = true
					out = append(out, s)
				}
			}
		}
	}
	return out
}

func jsonEscape(s string, html, slash bool) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(html)
	_ = enc.Encode(s)
	b := buf.String()
	out := b[1 : len(b)-2]
	if slash {
		out = strings.ReplaceAll(out, "/", `\/`)
	}
	return out
}

func mergeRanges(rs []byteRange) []byteRange {
	sort.Slice(rs, func(i, j int) bool { return rs[i].a < rs[j].a })
	out := rs[:1]
	for _, r := range rs[1:] {
		last := &out[len(out)-1]
		if r.a <= last.b {
			last.b = max(last.b, r.b)
			continue
		}
		out = append(out, r)
	}
	return out
}

func maskFor(n int) []byte {
	b := bytes.Repeat([]byte{'*'}, n)
	if n >= len(maskLabel) {
		copy(b, maskLabel)
	}
	return b
}

func redactionHolds(line []byte, ranges []byteRange, hashes map[uint64]bool) bool {
	nl := append([]byte(nil), line...)
	for _, r := range ranges {
		copy(nl[r.a:r.b], maskFor(r.b-r.a))
	}
	if !json.Valid(nl) {
		return false
	}
	var st fileState
	for _, sp := range st.parseLine(nl) {
		for _, vs := range findSecretValues(sp.text) {
			if hashes[hash64(sp.text[vs.start:vs.end])] {
				return false
			}
		}
	}
	return true
}

func makeEdits(line []byte, ranges []byteRange, off int64) []edit {
	out := make([]edit, 0, len(ranges))
	for _, r := range ranges {
		out = append(out, edit{
			off:  off + int64(r.a),
			old:  append([]byte(nil), line[r.a:r.b]...),
			mask: maskFor(r.b - r.a),
		})
	}
	return out
}

func applyPlan(f *os.File, groups [][]edit) (int, string) {
	done, reason := writeGroups(f, groups)
	if done > 0 {
		if err := f.Sync(); err != nil && reason == "" {
			reason = "cannot sync: " + errText(err)
		}
	}
	return done, reason
}

func writeGroups(f *os.File, groups [][]edit) (int, string) {
	done := 0
	for _, g := range groups {
		if !groupUnchanged(f, g) {
			return done, reasonChanged
		}
		for _, e := range g {
			if _, err := f.WriteAt(e.mask, e.off); err != nil {
				return done, "cannot write: " + errText(err)
			}
			done++
		}
	}
	return done, ""
}

func groupUnchanged(f *os.File, g []edit) bool {
	for _, e := range g {
		buf := make([]byte, len(e.old))
		if n, _ := f.ReadAt(buf, e.off); n != len(buf) || !bytes.Equal(buf, e.old) {
			return false
		}
	}
	return true
}
