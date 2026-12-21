package supplychain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	VEXPayloadType = "application/vnd.sigmashake.openvex+json"

	vexMaxBytes      = 1 << 20
	vexDocSuffix     = ".openvex.json"
	vexSigSuffix     = ".sig.json"
	vexFutureSkew    = 24 * time.Hour
	vexContextPrefix = "https://openvex.dev/ns/"
	vexStatusClear   = "not_affected"
	vexPurlPrefix    = "pkg:golang/"
)

var vexNow = time.Now

var (
	vexNameRE = regexp.MustCompile(
		`^(GO-\d{4}-\d{4,}|CVE-\d{4}-\d{4,}|GHSA-[23456789cfghjmpqrvwx]{4}-[23456789cfghjmpqrvwx]{4}-[23456789cfghjmpqrvwx]{4})$`)

	vexJustifications = map[string]bool{
		"vulnerable_code_cannot_be_controlled_by_adversary": true,
		"inline_mitigations_already_exist":                  true,
	}
)

type SigVerifier func(fileName string, body, sigJSON []byte) error

type VEXProduct struct {
	ID            string       `json:"@id"`
	Identifiers   vexIdent     `json:"identifiers"`
	Subcomponents []VEXProduct `json:"subcomponents"`
}

type vexIdent struct {
	Purl string `json:"purl"`
}

type VEXStatement struct {
	Name            string
	Aliases         []string
	Products        []VEXProduct
	Status          string
	Justification   string
	ImpactStatement string
	Timestamp       string
	DocTimestamp    string
	File            string
}

type VEXSet struct {
	stmts []VEXStatement
}

func (s VEXSet) Len() int { return len(s.stmts) }

type vexDoc struct {
	Context    string         `json:"@context"`
	Timestamp  string         `json:"timestamp"`
	Statements []vexStatement `json:"statements"`
}

type vexStatement struct {
	Vulnerability struct {
		Name    string   `json:"name"`
		Aliases []string `json:"aliases"`
	} `json:"vulnerability"`
	Products        []VEXProduct `json:"products"`
	Status          string       `json:"status"`
	Justification   string       `json:"justification"`
	ImpactStatement string       `json:"impact_statement"`
	Timestamp       string       `json:"timestamp"`
}

func NewVEXSet(stmts []VEXStatement) (VEXSet, error) {
	now := vexNow()
	out := make([]VEXStatement, 0, len(stmts))
	for _, st := range stmts {
		if err := ValidateVEXStatement(st, now); err != nil {
			return VEXSet{}, fmt.Errorf("vex %s %q: %w", st.File, st.Name, err)
		}
		out = append(out, st)
	}
	return VEXSet{stmts: out}, nil
}

func LoadVEXDir(dir string, verify SigVerifier) (VEXSet, error) {
	if verify == nil {
		return VEXSet{}, errors.New("vex: nil signature verifier")
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return VEXSet{}, nil
	}
	if err != nil {
		return VEXSet{}, fmt.Errorf("vex: stat %s: %w", dir, err)
	}
	if !info.IsDir() {
		return VEXSet{}, fmt.Errorf("vex: %s is not a plain directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return VEXSet{}, fmt.Errorf("vex: read %s: %w", dir, err)
	}
	docs, err := vexClassify(entries)
	if err != nil {
		return VEXSet{}, err
	}
	var all []VEXStatement
	for _, name := range docs {
		sts, err := vexLoadOne(dir, name, verify)
		if err != nil {
			return VEXSet{}, err
		}
		all = append(all, sts...)
	}
	return NewVEXSet(all)
}

func vexClassify(entries []os.DirEntry) ([]string, error) {
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Name()] = true
	}
	var docs []string
	for _, e := range entries {
		n := e.Name()
		if !e.Type().IsRegular() {
			return nil, fmt.Errorf("vex: %s is not a regular file (symlinks and directories are refused)", n)
		}
		switch {
		case n == "README.md":
		case strings.HasSuffix(n, vexDocSuffix):
			if !names[n+vexSigSuffix] {
				return nil, fmt.Errorf("vex: %s has no detached signature %s%s", n, n, vexSigSuffix)
			}
			docs = append(docs, n)
		case strings.HasSuffix(n, vexDocSuffix+vexSigSuffix):
			if !names[strings.TrimSuffix(n, vexSigSuffix)] {
				return nil, fmt.Errorf("vex: signature %s has no document", n)
			}
		default:
			return nil, fmt.Errorf("vex: unexpected file %s", n)
		}
	}
	sort.Strings(docs)
	return docs, nil
}

func vexLoadOne(dir, name string, verify SigVerifier) ([]VEXStatement, error) {
	body, err := vexReadFile(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	sig, err := vexReadFile(filepath.Join(dir, name+vexSigSuffix))
	if err != nil {
		return nil, err
	}
	if err := verify(name, body, sig); err != nil {
		return nil, fmt.Errorf("vex: signature check failed for %s: %w", name, err)
	}
	return vexParse(name, body)
}

func vexReadFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("vex: stat %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("vex: %s is not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("vex: open %s: %w", path, err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, vexMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("vex: read %s: %w", path, err)
	}
	if len(b) > vexMaxBytes {
		return nil, fmt.Errorf("vex: %s is larger than %d bytes", path, vexMaxBytes)
	}
	return b, nil
}

func vexParse(name string, body []byte) ([]VEXStatement, error) {
	var doc vexDoc
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("vex: parse %s: %w", name, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("vex: %s has data after the JSON document", name)
	}
	if !strings.HasPrefix(doc.Context, vexContextPrefix) {
		return nil, fmt.Errorf("vex: %s has no OpenVEX @context", name)
	}
	if len(doc.Statements) == 0 {
		return nil, fmt.Errorf("vex: %s has no statements", name)
	}
	out := make([]VEXStatement, 0, len(doc.Statements))
	for _, s := range doc.Statements {
		out = append(out, VEXStatement{
			Name:            s.Vulnerability.Name,
			Aliases:         s.Vulnerability.Aliases,
			Products:        s.Products,
			Status:          s.Status,
			Justification:   s.Justification,
			ImpactStatement: s.ImpactStatement,
			Timestamp:       s.Timestamp,
			DocTimestamp:    doc.Timestamp,
			File:            name,
		})
	}
	return out, nil
}

func ValidateVEXStatement(st VEXStatement, now time.Time) error {
	if st.Status != vexStatusClear {
		return fmt.Errorf("status %q is not %s", st.Status, vexStatusClear)
	}
	if !vexJustifications[st.Justification] {
		return fmt.Errorf("justification %q cannot clear a called advisory", st.Justification)
	}
	if strings.TrimSpace(st.ImpactStatement) == "" {
		return errors.New("impact_statement is empty")
	}
	if !vexNameRE.MatchString(st.Name) {
		return fmt.Errorf("vulnerability name %q is not a GO, CVE or GHSA id", st.Name)
	}
	if len(vexPurls(st)) == 0 {
		return errors.New("no version-pinned pkg:golang/<module>@<version> purl")
	}
	return vexCheckTimes(st, now)
}

func vexCheckTimes(st VEXStatement, now time.Time) error {
	if st.Timestamp == "" && st.DocTimestamp == "" {
		return errors.New("no timestamp")
	}
	limit := now.Add(vexFutureSkew)
	for _, raw := range []string{st.Timestamp, st.DocTimestamp} {
		if raw == "" {
			continue
		}
		ts, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return fmt.Errorf("timestamp %q is not RFC3339", raw)
		}
		if ts.After(limit) {
			return fmt.Errorf("timestamp %q is more than 24h in the future", raw)
		}
	}
	return nil
}

type vexPurl struct{ module, version string }

func vexPurls(st VEXStatement) []vexPurl {
	var out []vexPurl
	var walk func(ps []VEXProduct)
	walk = func(ps []VEXProduct) {
		for _, p := range ps {
			for _, cand := range []string{p.ID, p.Identifiers.Purl} {
				if pp, ok := vexParsePurl(cand); ok {
					out = append(out, pp)
				}
			}
			walk(p.Subcomponents)
		}
	}
	walk(st.Products)
	return out
}

func vexParsePurl(s string) (vexPurl, bool) {
	if !strings.HasPrefix(s, vexPurlPrefix) {
		return vexPurl{}, false
	}
	rest := s[len(vexPurlPrefix):]
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	at := strings.LastIndex(rest, "@")
	if at <= 0 || at == len(rest)-1 {
		return vexPurl{}, false
	}
	mod, err1 := url.PathUnescape(rest[:at])
	ver, err2 := url.PathUnescape(rest[at+1:])
	if err1 != nil || err2 != nil || mod == "" || vexNormVersion(ver) == "" {
		return vexPurl{}, false
	}
	return vexPurl{module: mod, version: ver}, true
}

func vexNormVersion(v string) string {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "go") {
		return v[2:]
	}
	return strings.TrimPrefix(v, "v")
}

func vexIDSet(first string, rest []string) map[string]bool {
	m := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		m[s] = true
		if i := strings.LastIndex(s, "/"); i >= 0 && i < len(s)-1 {
			m[s[i+1:]] = true
		}
	}
	add(first)
	for _, a := range rest {
		add(a)
	}
	return m
}

func (s VEXSet) Match(id string, aliases []string, module, version string) (file, justification string, ok bool) {
	want := vexNormVersion(version)
	if module == "" || want == "" {
		return "", "", false
	}
	ids := vexIDSet(id, aliases)
	for _, st := range s.stmts {
		have := vexIDSet(st.Name, st.Aliases)
		if !vexIntersects(ids, have) {
			continue
		}
		for _, p := range vexPurls(st) {
			if p.module == module && vexNormVersion(p.version) == want {
				return st.File, st.Justification, true
			}
		}
	}
	return "", "", false
}

func vexIntersects(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}
