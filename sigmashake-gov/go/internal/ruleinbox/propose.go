package ruleinbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

const (
	ProposeCreated   = "created"
	ProposeAppended  = "appended"
	ProposeInstalled = "installed"
)

type ProposeOptions struct {
	Cfg        Config
	StagingDir string
	Name       string
	Content    []byte
	Reason     string
	Evidence   []string
	Run        string
	Author     string
	Target     string
	Now        time.Time
}

type ProposeResult struct {
	Outcome string
	File    string
	Target  string
}

func ValidateRuleText(name string, content []byte) error {
	if e := validateFull(name, content); e != nil {
		return e
	}
	return nil
}

type sidecarOut struct {
	Author   string   `json:"author"`
	Run      string   `json:"run"`
	Ts       string   `json:"ts"`
	Text     string   `json:"text"`
	Evidence []string `json:"evidence"`
	SHA      string   `json:"sha"`
}

var slugBad = regexp.MustCompile(`[^a-z0-9]+`)

func Propose(o ProposeOptions) (ProposeResult, error) {
	reason, e := proposeInputs(&o)
	if e != nil {
		return ProposeResult{}, e
	}
	name, staged, pf, e := proposeFile(o)
	if e != nil {
		return ProposeResult{}, e
	}
	scope := newScopeIndex(listScope(o.Cfg.ScopeDirs))
	if holder, ok := holdersOf(scope, pf, ruleLines); ok {
		return ProposeResult{Outcome: ProposeInstalled, File: holder, Target: name}, nil
	}
	if e := proposeGuard(o, scope, staged); e != nil {
		return ProposeResult{}, e
	}
	key := dupKeyOf(o.Name, pf)
	if path, data, ok := findStagedCopy(o, key); ok {
		if err := appendThread(path, threadLine(o, reason, shaHex(data))); err != nil {
			return ProposeResult{}, err
		}
		return ProposeResult{Outcome: ProposeAppended, File: path, Target: name}, nil
	}
	path, err := writeStaged(o, pf, staged)
	if err != nil {
		return ProposeResult{}, err
	}
	if err := appendThread(path, threadLine(o, reason, shaHex(staged))); err != nil {
		return ProposeResult{}, err
	}
	return ProposeResult{Outcome: ProposeCreated, File: path, Target: name}, nil
}

func proposeGuard(o ProposeOptions, scope *scopeIndex, staged []byte) *Error {
	under, resolved := underAnyChecked(o.StagingDir, o.Cfg.ScopeDirs)
	if under {
		return errf(CodeInvalid, "the staging dir %s is a rules dir", o.StagingDir)
	}
	if !resolved {
		return errf(CodeInvalid, "cannot tell whether the staging dir %s is a rules dir: a path does not resolve", o.StagingDir)
	}
	probe := filepath.Join(o.StagingDir, "proposal.rules.staged")
	if askItem(probe, buildPlan(o.Cfg, scope, probe, staged, 0)) {
		return errf(CodeInvalid, "ASK rules do not show in the rule inbox, so this proposal would never reach the operator")
	}
	return nil
}

func proposeInputs(o *ProposeOptions) (string, *Error) {
	reason := cleanText(o.Reason, 1<<20)
	switch {
	case reason == "":
		return "", errf(CodeBadBody, "a reason is required")
	case utf8.RuneCountInString(reason) > MaxMessageRunes:
		return "", errf(CodeBadBody, "the reason is longer than %d characters", MaxMessageRunes)
	case len(o.Evidence) > MaxEvidenceItems:
		return "", errf(CodeBadBody, "at most %d evidence items are allowed", MaxEvidenceItems)
	case len(o.Content) > MaxFileBytes:
		return "", errf(CodeInvalid, "file exceeds %d bytes", MaxFileBytes)
	}
	for _, ev := range o.Evidence {
		if utf8.RuneCountInString(ev) > MaxEvidenceRunes {
			return "", errf(CodeBadBody, "an evidence item is longer than %d characters", MaxEvidenceRunes)
		}
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	return reason, nil
}

func proposeFile(o ProposeOptions) (string, []byte, *parsedFile, *Error) {
	if rules.HeaderVersion(string(o.Content)) == 2 {
		return "", nil, nil, errf(CodeInvalid, "a version 2 rules file cannot be proposed yet: the rule inbox stages version 1 files only")
	}
	if e := validateFull(filepath.Join(o.Cfg.RulesDir, o.Name), o.Content); e != nil {
		return "", nil, nil, e
	}
	src := parseText(o.Name, string(o.Content))
	name, e := proposeTarget(o, src)
	if e != nil {
		return "", nil, nil, e
	}
	text := stagedText(name, o.Reason, src.lines)
	if len(text) > MaxFileBytes {
		return "", nil, nil, errf(CodeInvalid, "the staged file (header and rule text) is %d bytes, over the limit of %d", len(text), MaxFileBytes)
	}
	pf := parseText(o.Name, text)
	if pf.err != nil || len(pf.spans) == 0 {
		return "", nil, nil, errf(CodeInvalid, "the staged text does not parse: %v", pf.err)
	}
	return name, []byte(text), pf, nil
}

func proposeTarget(o ProposeOptions, src *parsedFile) (string, *Error) {
	name := o.Target
	if name == "" {
		var err error
		if name, err = targetNameFor(o.Name, src); err != nil {
			return "", errf(CodeInvalid, "%v. Use --target", err)
		}
	}
	if !targetNameRE.MatchString(name) || strings.Contains(name, "..") {
		return "", errf(CodeInvalid, "target name %q is not a bare *.rules file name", name)
	}
	return name, nil
}

func stagedText(name, reason string, lines []string) string {
	var body []string
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if targetHeaderRE.MatchString(t) || strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(t, "#")), stagedMarker) {
			continue
		}
		body = append(body, strings.TrimRight(ln, "\r"))
	}
	head := []string{"# " + stagedMarker, "# ssg-target: " + name}
	first, _, _ := strings.Cut(strings.TrimSpace(reason), "\n")
	if s := cleanLine(first, maxSummary); s != "" {
		head = append(head, "# "+s)
	}
	text := strings.Join(head, "\n") + "\n\n" + strings.TrimLeft(strings.Join(body, "\n"), "\n")
	return strings.TrimRight(text, "\n") + "\n"
}

func findStagedCopy(o ProposeOptions, key string) (string, []byte, bool) {
	if key == "" {
		return "", nil, false
	}
	var dismissed map[string]int64
	if o.Cfg.StateDir != "" {
		dismissed = loadState(o.Cfg.StateDir).Dismissed
	}
	files, _ := listStaged(copyDirs(o))
	sort.Slice(files, func(i, j int) bool {
		if files[i].mtime != files[j].mtime {
			return files[i].mtime < files[j].mtime
		}
		return files[i].path < files[j].path
	})
	for _, f := range files {
		if data, ok := readCopy(f, key, dismissed); ok {
			return f.path, data, true
		}
	}
	return "", nil, false
}

func copyDirs(o ProposeOptions) []string {
	dirs := stagingDirs(o.Cfg)
	if fi, err := os.Stat(o.StagingDir); err == nil && fi.IsDir() && !containsStr(dirs, o.StagingDir) {
		dirs = append(dirs, o.StagingDir)
	}
	return dirs
}

func readCopy(f fileStat, key string, dismissed map[string]int64) ([]byte, bool) {
	if f.size > MaxFileBytes {
		return nil, false
	}
	data, _, err := readSafe(f.path, MaxFileBytes)
	if err != nil || len(data) > MaxFileBytes {
		return nil, false
	}
	if _, gone := dismissed[proposalID(f.path, data)]; gone {
		return nil, false
	}
	return data, dupKeyOf(f.path, parseText(f.path, string(data))) == key
}

func threadLine(o ProposeOptions, reason, sha string) []byte {
	l := sidecarOut{
		Author: cleanLine(o.Author, MaxNameRunes), Run: cleanLine(o.Run, MaxNameRunes),
		Ts: o.Now.UTC().Format(time.RFC3339), Text: reason, Evidence: []string{}, SHA: sha,
	}
	if l.Author == "" {
		l.Author = defaultActor
	}
	for _, ev := range o.Evidence {
		if ev = cleanLine(ev, MaxEvidenceRunes); ev != "" {
			l.Evidence = append(l.Evidence, ev)
		}
	}
	b, _ := json.Marshal(l)
	return append(b, '\n')
}

func appendThread(staged string, line []byte) *Error {
	path := sidecarPath(staged)
	f, e := openSidecar(path, int64(len(line)))
	if e != nil {
		return e
	}
	_, werr := f.Write(line)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return errf(CodeIO, "cannot write the thread file: %v", werr)
	}
	return nil
}

var afterSidecarLstat = func(string) {}

func openSidecar(path string, n int64) (*os.File, *Error) {
	fi, err := os.Lstat(path)
	afterSidecarLstat(path)
	if err != nil {
		f, cerr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if cerr != nil {
			return nil, errf(CodeIO, "cannot write the thread file: %v", cerr)
		}
		return f, nil
	}
	if !fi.Mode().IsRegular() {
		return nil, errf(CodeInvalid, "the thread file %s is not a regular file", path)
	}
	f, err := openAppendNoBlock(path)
	if err != nil {
		if now, lerr := os.Lstat(path); lerr != nil || !now.Mode().IsRegular() {
			return nil, errf(CodeInvalid, "the thread file %s changed while it was opened", path)
		}
		return nil, errf(CodeIO, "cannot write the thread file: %v", err)
	}
	if e := checkSidecarHandle(f, fi, path, n); e != nil {
		_ = f.Close()
		return nil, e
	}
	return f, nil
}

func checkSidecarHandle(f *os.File, lst os.FileInfo, path string, n int64) *Error {
	fi, err := f.Stat()
	if err != nil || !os.SameFile(lst, fi) {
		return errf(CodeInvalid, "the thread file %s changed while it was opened", path)
	}
	if !fi.Mode().IsRegular() {
		return errf(CodeInvalid, "the thread file %s is not a regular file", path)
	}
	if links, ok := linkCount(f); !ok || links != 1 {
		return errf(CodeInvalid, "the thread file %s has more than one hard link, or the link count is not known", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxSidecarBytes+1))
	if err != nil {
		return errf(CodeIO, "cannot read the thread file: %v", err)
	}
	if int64(len(data))+n > MaxSidecarBytes || bytes.Count(data, []byte("\n")) >= MaxThreadLines {
		return errf(CodeInvalid, "the thread file %s is full", path)
	}
	return nil
}

func fileExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func createExclusive(path string, text []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(text)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(path)
	}
	return werr
}

func writeStaged(o ProposeOptions, pf *parsedFile, text []byte) (string, *Error) {
	if err := os.MkdirAll(o.StagingDir, 0o755); err != nil {
		return "", errf(CodeIO, "cannot create the staging dir: %v", err)
	}
	slug := strings.Trim(slugBad.ReplaceAllString(strings.ToLower(pf.rules[0].ID), "-"), "-")
	if slug = strings.Trim(cutRunes(slug, 60), "-"); slug == "" {
		slug = "rule"
	}
	base := o.Now.UTC().Format("2006-01-02") + "-" + slug
	for n := 1; n < 100; n++ {
		file := base + ".rules.staged"
		if n > 1 {
			file = fmt.Sprintf("%s-%d.rules.staged", base, n)
		}
		path := filepath.Join(o.StagingDir, file)
		if fileExists(path) || fileExists(sidecarPath(path)) {
			continue
		}
		err := createExclusive(path, text)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", errf(CodeIO, "cannot write the staged file: %v", err)
		}
		return path, nil
	}
	return "", errf(CodeIO, "no free file name for %s in %s", base, o.StagingDir)
}
