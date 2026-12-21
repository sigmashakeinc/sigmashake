package rules

import (
	"fmt"
	"path"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/ownedegress"
)

type dataScope map[string]*DataRef

func dataKeyword(line string) (kind, rest string, ok bool) {
	for _, k := range [...]string{DataKindSet, DataKindDomains, DataKindPrefixes, DataKindMap} {
		if strings.HasPrefix(line, k) && len(line) > len(k) && isSpace(line[len(k)]) {
			return k, strings.TrimLeft(line[len(k):], " \t"), true
		}
	}
	return "", "", false
}

func validDataName(name string) bool {
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

type dataTok struct {
	kind byte
	text string
	line int
	col  int
}

type dataScanner struct {
	lines []string
	file  string
	i     int
	pos   int
	start int
}

func (s *dataScanner) next() (dataTok, error) {
	for s.i < len(s.lines) {
		ln := s.lines[s.i]
		for s.pos < len(ln) && (isSpace(ln[s.pos])) {
			s.pos++
		}
		if s.pos >= len(ln) || ln[s.pos] == '#' {
			s.i++
			s.pos = 0
			continue
		}
		return s.token(ln)
	}
	return dataTok{}, nil
}

func (s *dataScanner) token(ln string) (dataTok, error) {
	t := dataTok{line: s.i + 1, col: s.pos + 1}
	switch c := ln[s.pos]; c {
	case '=', '}':
		t.kind = c
		s.pos++
		return t, nil
	case '"':
		end := closingQuote(ln, s.pos)
		if end < 0 {
			return t, ruleErr(s.file, t.line, t.col, "", CodeDataSyntax,
				"string has no closing quote", "close the string with \" on the same line")
		}
		t.kind, t.text = 's', unescapeValue(ln[s.pos+1:end])
		s.pos = end + 1
		return t, nil
	default:
		return t, ruleErr(s.file, t.line, t.col, "", CodeDataSyntax,
			fmt.Sprintf("unexpected %q in a data block", string(c)),
			"write each entry as a \"quoted string\"; a map uses \"key\" = \"value\"")
	}
}

func closingQuote(ln string, start int) int {
	for i := start + 1; i < len(ln); i++ {
		switch ln[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return -1
}

func parseDataBlock(lines []string, lineNo int, kind, rest, file string, scope dataScope) (*DataRef, int, error) {
	name, _, found := strings.Cut(rest, "{")
	name = strings.TrimSpace(name)
	if !found {
		return nil, lineNo, ruleErr(file, lineNo, 0, "", CodeDataSyntax,
			fmt.Sprintf("%s block has no opening brace", kind),
			fmt.Sprintf("write: %s NAME { \"entry\" }", kind))
	}
	if !validDataName(name) {
		return nil, lineNo, ruleErr(file, lineNo, 0, "", CodeDataBadName,
			fmt.Sprintf("invalid data name %q", name),
			"a name has lowercase letters, digits and _ only, and starts with a letter")
	}
	if _, dup := scope[name]; dup {
		return nil, lineNo, ruleErr(file, lineNo, 0, "", CodeDataRedeclared,
			fmt.Sprintf("data name %q is already declared", name),
			"use one block for each name, or choose another name")
	}
	lineText := lines[lineNo-1]
	sc := &dataScanner{lines: lines, file: file, i: lineNo - 1, pos: strings.Index(lineText, "{") + 1, start: lineNo}
	d := &DataRef{Kind: kind, Name: name}
	if err := readDataEntries(sc, d); err != nil {
		return nil, lineNo, err
	}
	if tail := strings.TrimSpace(sc.lines[sc.i][sc.pos:]); tail != "" && tail[0] != '#' {
		return nil, lineNo, ruleErr(file, sc.i+1, sc.pos+1, "", CodeDataSyntax,
			"text after the closing brace of a data block", "put the next declaration on a new line")
	}
	return d, sc.i + 1, nil
}

func readDataEntries(sc *dataScanner, d *DataRef) error {
	seen := map[string]bool{}
	for {
		t, err := sc.next()
		if err != nil {
			return err
		}
		switch t.kind {
		case 0:
			return ruleErr(sc.file, sc.start, 0, "", CodeDataSyntax,
				fmt.Sprintf("%s %s is not closed", d.Kind, d.Name), "add } after the last entry")
		case '}':
			if len(d.Entries)+len(d.Pairs) == 0 {
				return ruleErr(sc.file, t.line, t.col, "", CodeDataEmpty,
					fmt.Sprintf("%s %s has no entries", d.Kind, d.Name), "add an entry, or delete the block")
			}
			return nil
		case 's':
			if err := addDataEntry(sc, d, t, seen); err != nil {
				return err
			}
		default:
			return ruleErr(sc.file, t.line, t.col, "", CodeDataSyntax,
				"unexpected \"=\" in a data block", "only a map uses \"key\" = \"value\"")
		}
	}
}

func addDataEntry(sc *dataScanner, d *DataRef, t dataTok, seen map[string]bool) error {
	if len(d.Entries)+len(d.Pairs) >= MaxDataEntries {
		return ruleErr(sc.file, t.line, t.col, "", CodeDataTooLarge,
			fmt.Sprintf("%s %s has more than %d entries", d.Kind, d.Name, MaxDataEntries),
			"split the data, or use a threat feed for a long list")
	}
	key, problem := normalizeEntry(d.Kind, t.text)
	if problem != "" {
		return ruleErr(sc.file, t.line, t.col, "", CodeDataBadEntry,
			fmt.Sprintf("bad %s entry %q: %s", d.Kind, truncate(t.text, 60), problem), entryHint(d.Kind))
	}
	if seen[key] {
		return ruleErr(sc.file, t.line, t.col, "", CodeDataDuplicate,
			fmt.Sprintf("%s %s lists %q twice", d.Kind, d.Name, truncate(key, 60)), "delete the second entry")
	}
	seen[key] = true
	if d.Kind != DataKindMap {
		d.Entries = append(d.Entries, key)
		return nil
	}
	val, err := readMapValue(sc, t)
	if err != nil {
		return err
	}
	d.Pairs = append(d.Pairs, DataPair{K: key, V: val})
	return nil
}

func readMapValue(sc *dataScanner, k dataTok) (string, error) {
	eq, err := sc.next()
	if err != nil {
		return "", err
	}
	if eq.kind != '=' {
		return "", ruleErr(sc.file, k.line, k.col, "", CodeDataSyntax,
			fmt.Sprintf("map key %q has no value", truncate(k.text, 60)), "write \"key\" = \"value\"")
	}
	v, err := sc.next()
	if err != nil {
		return "", err
	}
	if v.kind != 's' {
		return "", ruleErr(sc.file, eq.line, eq.col, "", CodeDataSyntax,
			fmt.Sprintf("map key %q has no value after =", truncate(k.text, 60)), "write \"key\" = \"value\"")
	}
	if len(v.text) > MaxDataEntryBytes {
		return "", ruleErr(sc.file, v.line, v.col, "", CodeDataBadEntry,
			fmt.Sprintf("map value is longer than %d bytes", MaxDataEntryBytes), "use a shorter value")
	}
	return v.text, nil
}

func entryHint(kind string) string {
	switch kind {
	case DataKindDomains:
		return "write a plain domain such as \"sigmashake.com\"; its subdomains match too, so do not use *. or a port"
	case DataKindPrefixes:
		return "write an absolute path such as \"/home/dev/tmp/\"; it matches whole path segments"
	}
	return "write a non-empty string of at most 512 bytes"
}

func normalizeEntry(kind, raw string) (string, string) {
	switch {
	case raw == "":
		return "", "the entry is empty"
	case len(raw) > MaxDataEntryBytes:
		return "", fmt.Sprintf("the entry is longer than %d bytes", MaxDataEntryBytes)
	case strings.IndexByte(raw, 0) >= 0:
		return "", "the entry holds a NUL byte"
	}
	switch kind {
	case DataKindDomains:
		return normalizeDomainEntry(raw)
	case DataKindPrefixes:
		return normalizePrefixEntry(raw)
	}
	return raw, ""
}

func normalizeDomainEntry(raw string) (string, string) {
	d := strings.TrimSuffix(strings.ToLower(raw), ".")
	if strings.HasPrefix(d, "*") {
		return "", "a wildcard is not needed: a domain also matches its subdomains"
	}
	if !ValidHostName(d) || !strings.Contains(d, ".") {
		return "", "it is not a domain with at least two labels"
	}
	if ownedegress.NumericLastLabel(d) {
		return "", "an IP address is not a domain"
	}
	return d, ""
}

func normalizePrefixEntry(raw string) (string, string) {
	p := CleanPathPrefix(raw)
	switch {
	case strings.ContainsAny(p, "*?"):
		return "", "a prefix is literal: it has no wildcard"
	case p == "/":
		return "", "the root path would match every absolute path"
	case !strings.HasPrefix(p, "/") && !isDrivePath(p):
		return "", "the path is not absolute"
	}
	return p, ""
}

func isDrivePath(p string) bool {
	return len(p) >= 3 && p[1] == ':' && p[2] == '/' &&
		((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z'))
}

func CleanPathPrefix(p string) string {
	if strings.IndexByte(p, '\\') >= 0 {
		p = strings.ReplaceAll(p, `\`, "/")
	}
	p = path.Clean(p)
	if isDrivePath(p) {
		p = strings.ToLower(p)
	}
	return p
}

func ValidHostName(h string) bool { return ownedegress.ValidHost(h) }

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
