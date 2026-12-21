package server

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

const wsrunRedacted = "<redacted>"

var wsrunKnownToken atomic.Value

func wsrunSetKnownToken(token string) {
	wsrunKnownToken.Store(token)
}

const wsrunMinExactTokenLen = 8

var (
	wsrunReTokenHeader = lazyRe(`(?i)(x-sigmashake-token\\?["']?\s*[:=]\s*\\?["']?)[^\s"'\\,;]+`)
	wsrunReBearer      = lazyRe(`(?i)(authorization\\?["']?\s*[:=]\s*\\?["']?bearer\s+)[^\s"'\\,;]+`)
	wsrunReQueryToken  = lazyRe(`(?i)(token=)[^\s&"'\\)#,;]+`)
)

func wsrunRedactSecrets(s string) string {
	if s == "" {
		return s
	}
	if tok, _ := wsrunKnownToken.Load().(string); len(tok) >= wsrunMinExactTokenLen {
		s = strings.ReplaceAll(s, tok, wsrunRedacted)
		if esc := url.QueryEscape(tok); esc != tok {
			s = strings.ReplaceAll(s, esc, wsrunRedacted)
		}
	}
	s = wsrunReTokenHeader().ReplaceAllString(s, "${1}"+wsrunRedacted)
	s = wsrunReBearer().ReplaceAllString(s, "${1}"+wsrunRedacted)
	s = wsrunReQueryToken().ReplaceAllString(s, "${1}"+wsrunRedacted)
	return s
}

func wsrunRedactStrings(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = wsrunRedactSecrets(s)
	}
	return out
}

func wsrunRedactCases(in []TlibTestCaseResult) []TlibTestCaseResult {
	out := make([]TlibTestCaseResult, len(in))
	for i, c := range in {
		c.Name = wsrunRedactSecrets(c.Name)
		c.Status = wsrunRedactSecrets(c.Status)
		c.FailureMessage = wsrunRedactSecrets(c.FailureMessage)
		if c.File != nil {
			f := wsrunRedactSecrets(*c.File)
			c.File = &f
		}
		out[i] = c
	}
	return out
}

func wsrunRedactReport(r *TlibTestRunReport) {
	r.Cases = wsrunRedactCases(r.Cases)
	r.OutputTail = wsrunRedactStrings(r.OutputTail)
}

const (
	wsrunScrubDir        = "test-results"
	wsrunScrubMaxDepth   = 8
	wsrunScrubMaxEntries = 4000
	wsrunScrubMaxFiles   = 500
	wsrunScrubMaxBytes   = 2 << 20
)

func wsrunScrubTestResults(projectDir string) int {
	root, err := filepath.EvalSymlinks(projectDir)
	if err != nil {
		return 0
	}
	if _, err = safeDirUnderRoot(root, wsrunScrubDir); err != nil {
		return 0
	}
	sc := &wsrunScrubber{root: root}
	sc.walk(wsrunScrubDir, 0)
	return sc.changed
}

type wsrunScrubber struct {
	root                    string
	entries, files, changed int
}

func (sc *wsrunScrubber) walk(rel string, depth int) {
	d, err := os.Open(filepath.Join(sc.root, rel))
	if err != nil {
		return
	}
	list, _ := d.ReadDir(wsrunScrubMaxEntries)
	_ = d.Close()
	for _, e := range list {
		if sc.visit(rel, depth, e) {
			return
		}
	}
}

func (sc *wsrunScrubber) visit(rel string, depth int, e os.DirEntry) bool {
	sc.entries++
	if sc.entries > wsrunScrubMaxEntries {
		return true
	}
	if safeIsLink(e.Type()) {
		return false
	}
	child := filepath.Join(rel, e.Name())
	if e.IsDir() {
		if depth < wsrunScrubMaxDepth {
			sc.walk(child, depth+1)
		}
		return false
	}
	if !e.Type().IsRegular() || !wsrunScrubWantsExt(e.Name()) {
		return false
	}
	if sc.files >= wsrunScrubMaxFiles {
		return true
	}
	sc.files++
	if sc.scrubFile(child) {
		sc.changed++
	}
	return false
}

func wsrunScrubWantsExt(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".md" || ext == ".txt"
}

func (sc *wsrunScrubber) scrubFile(child string) bool {
	info, err := safeStatUnderRoot(sc.root, child)
	if err != nil || !info.Mode().IsRegular() || info.Size() > wsrunScrubMaxBytes {
		return false
	}
	data, err := safeReadUnderRoot(sc.root, child, wsrunScrubMaxBytes)
	if err != nil {
		return false
	}
	red := wsrunRedactSecrets(string(data))
	if red == string(data) {
		return false
	}
	if err := safeWriteUnderRoot(sc.root, child, []byte(red), info.Mode().Perm()); err != nil {
		wsrunWarnLeaf("scrub", child, err)
		return false
	}
	return true
}
