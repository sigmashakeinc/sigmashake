package supplychain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

const (
	SummarySchema = 1
	VerdictPass   = "pass"
	VerdictFail   = "fail"

	vgMaxBytes = 64 << 20

	vgScannerName = "govulncheck"
	vgDB          = "https://vuln.go.dev"
	vgScanLevel   = "symbol"
	vgScanMode    = "source"
	vgProtoPrefix = "v1."
)

type ScanConfig struct {
	ProtocolVersion string `json:"protocol_version"`
	ScannerName     string `json:"scanner_name"`
	ScannerVersion  string `json:"scanner_version"`
	DB              string `json:"db"`
	DBLastModified  string `json:"db_last_modified"`
	GoVersion       string `json:"go_version"`
	ScanLevel       string `json:"scan_level"`
	ScanMode        string `json:"scan_mode"`
}

type VulnOSV struct {
	ID      string   `json:"id"`
	Aliases []string `json:"aliases"`
}

type TraceFrame struct {
	Module   string `json:"module"`
	Version  string `json:"version"`
	Package  string `json:"package"`
	Function string `json:"function"`
	Receiver string `json:"receiver"`
}

type VulnFinding struct {
	OSV          string       `json:"osv"`
	FixedVersion string       `json:"fixed_version"`
	Trace        []TraceFrame `json:"trace"`
}

type Scan struct {
	Config   *ScanConfig
	OSVs     map[string]VulnOSV
	Findings []VulnFinding
}

type Target struct {
	Name string   `json:"name"`
	Dir  string   `json:"dir"`
	Tags []string `json:"tags"`
	Pkg  string   `json:"pkg"`
}

type Acceptor interface {
	Match(id string, aliases []string, module, version string) (file, justification string, ok bool)
}

type Advisory struct {
	ID           string   `json:"id"`
	Aliases      []string `json:"aliases"`
	Module       string   `json:"module"`
	Version      string   `json:"version"`
	FixedVersion string   `json:"fixed_version"`
	Symbol       string   `json:"symbol"`
}

type AcceptedAdvisory struct {
	Advisory
	File          string `json:"file"`
	Justification string `json:"justification"`
}

type Summary struct {
	Schema         int                `json:"schema"`
	Target         Target             `json:"target"`
	Verdict        string             `json:"verdict"`
	Reasons        []string           `json:"reasons"`
	ScannerVersion string             `json:"scanner_version"`
	DB             string             `json:"db"`
	DBLastModified string             `json:"db_last_modified"`
	GoVersion      string             `json:"go_version"`
	ScanLevel      string             `json:"scan_level"`
	ScanMode       string             `json:"scan_mode"`
	Called         []Advisory         `json:"called"`
	Accepted       []AcceptedAdvisory `json:"accepted"`
	ImportedOnly   []Advisory         `json:"imported_only"`
}

type vgMessage struct {
	Config  *ScanConfig  `json:"config"`
	OSV     *VulnOSV     `json:"osv"`
	Finding *VulnFinding `json:"finding"`
}

func ParseGovulncheckJSON(r io.Reader) (Scan, error) {
	if r == nil {
		return Scan{}, errors.New("vulngate: nil reader")
	}
	raw, err := io.ReadAll(io.LimitReader(r, vgMaxBytes+1))
	if err != nil {
		return Scan{}, fmt.Errorf("vulngate: read scan: %w", err)
	}
	if len(raw) > vgMaxBytes {
		return Scan{}, fmt.Errorf("vulngate: scan stream exceeds %d bytes", vgMaxBytes)
	}
	scan := Scan{OSVs: map[string]VulnOSV{}}
	dec := json.NewDecoder(bytes.NewReader(raw))
	for n := 0; ; n++ {
		var item json.RawMessage
		if err := dec.Decode(&item); err == io.EOF {
			return scan, nil
		} else if err != nil {
			return Scan{}, fmt.Errorf("vulngate: decode message %d: %w", n, err)
		}
		if err := vgApply(&scan, item); err != nil {
			return Scan{}, fmt.Errorf("vulngate: message %d: %w", n, err)
		}
	}
}

func vgApply(scan *Scan, item json.RawMessage) error {
	if !bytes.HasPrefix(bytes.TrimSpace(item), []byte("{")) {
		return errors.New("not a JSON object")
	}
	if err := vgOneKind(item); err != nil {
		return err
	}
	var m vgMessage
	if err := json.Unmarshal(item, &m); err != nil {
		return err
	}
	switch {
	case m.Config != nil:
		return vgApplyConfig(scan, m.Config)
	case m.OSV != nil:
		return vgApplyOSV(scan, m.OSV)
	case m.Finding != nil:
		return vgApplyFinding(scan, m.Finding)
	}
	return nil
}

func vgApplyConfig(scan *Scan, c *ScanConfig) error {
	if scan.Config != nil {
		return errors.New("duplicate config")
	}
	cfg := *c
	scan.Config = &cfg
	return nil
}

func vgApplyOSV(scan *Scan, o *VulnOSV) error {
	if o.ID == "" {
		return errors.New("osv without id")
	}
	scan.OSVs[o.ID] = *o
	return nil
}

func vgApplyFinding(scan *Scan, f *VulnFinding) error {
	if f.OSV == "" {
		return errors.New("finding without osv id")
	}
	if len(f.Trace) == 0 {
		return fmt.Errorf("finding %s without trace", f.OSV)
	}
	if f.Trace[0].Module == "" {
		return fmt.Errorf("finding %s trace[0] has no module", f.OSV)
	}
	scan.Findings = append(scan.Findings, *f)
	return nil
}

type vgEntry struct {
	key string
	val json.RawMessage
}

func vgEntries(raw json.RawMessage) ([]vgEntry, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("not a JSON object")
	}
	var out []vgEntry
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, err
		}
		out = append(out, vgEntry{key: key, val: val})
	}
	return out, nil
}

func vgFold(s string) string {
	var b strings.Builder
	for _, r := range s {
		m := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < m {
				m = f
			}
		}
		b.WriteRune(m)
	}
	return b.String()
}

func vgNoFoldDup(entries []vgEntry) error {
	seen := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		k := vgFold(e.key)
		if _, dup := seen[k]; dup {
			return fmt.Errorf("duplicate key %q (keys are compared with Unicode simple folding)", e.key)
		}
		seen[k] = struct{}{}
	}
	return nil
}

func vgKindOf(key string) string {
	var kind string
	for _, k := range [...]string{"config", "osv", "finding"} {
		if strings.EqualFold(key, k) {
			kind = k
		}
	}
	return kind
}

func vgCheckFrames(val json.RawMessage) error {
	var frames []json.RawMessage
	if err := json.Unmarshal(val, &frames); err != nil {
		return fmt.Errorf("finding trace: %w", err)
	}
	for i, fr := range frames {
		if bytes.Equal(bytes.TrimSpace(fr), []byte("null")) {
			continue
		}
		fe, err := vgEntries(fr)
		if err != nil {
			return fmt.Errorf("finding trace[%d]: %w", i, err)
		}
		if err := vgNoFoldDup(fe); err != nil {
			return fmt.Errorf("finding trace[%d]: %w", i, err)
		}
	}
	return nil
}

func vgCheckTraces(fields []vgEntry) error {
	for _, f := range fields {
		if !strings.EqualFold(f.key, "trace") || !bytes.HasPrefix(bytes.TrimSpace(f.val), []byte("[")) {
			continue
		}
		if err := vgCheckFrames(f.val); err != nil {
			return err
		}
	}
	return nil
}

func vgCheckKind(kind string, val json.RawMessage) error {
	if bytes.Equal(bytes.TrimSpace(val), []byte("null")) {
		return fmt.Errorf("%s is null", kind)
	}
	fields, err := vgEntries(val)
	if err != nil {
		return fmt.Errorf("%s: %w", kind, err)
	}
	if err := vgNoFoldDup(fields); err != nil {
		return fmt.Errorf("%s: %w", kind, err)
	}
	if kind != "finding" {
		return nil
	}
	return vgCheckTraces(fields)
}

func vgOneKind(item json.RawMessage) error {
	top, err := vgEntries(item)
	if err != nil {
		return err
	}
	kinds := 0
	for _, e := range top {
		kind := vgKindOf(e.key)
		if kind == "" {
			continue
		}
		kinds++
		if err := vgCheckKind(kind, e.val); err != nil {
			return err
		}
	}
	if kinds > 1 {
		return errors.New("message carries more than one of config, osv, finding")
	}
	return nil
}

func Evaluate(scan Scan, target Target, acc Acceptor) Summary {
	s := Summary{
		Schema:       SummarySchema,
		Target:       vgTarget(target),
		Reasons:      []string{},
		Called:       []Advisory{},
		Accepted:     []AcceptedAdvisory{},
		ImportedOnly: []Advisory{},
	}
	if c := scan.Config; c != nil {
		s.ScannerVersion, s.DB, s.DBLastModified = c.ScannerVersion, c.DB, c.DBLastModified
		s.GoVersion, s.ScanLevel, s.ScanMode = c.GoVersion, c.ScanLevel, c.ScanMode
	}
	s.Reasons = append(s.Reasons, vgConfigReasons(scan.Config)...)

	byID := map[string][]VulnFinding{}
	for _, f := range scan.Findings {
		byID[f.OSV] = append(byID[f.OSV], f)
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		vgClassify(&s, id, vgAliases(scan.OSVs[id]), byID[id], acc)
	}

	sort.Slice(s.Called, func(i, j int) bool { return vgAdvLess(s.Called[i], s.Called[j]) })
	sort.Slice(s.Accepted, func(i, j int) bool { return vgAdvLess(s.Accepted[i].Advisory, s.Accepted[j].Advisory) })
	sort.Slice(s.ImportedOnly, func(i, j int) bool { return vgAdvLess(s.ImportedOnly[i], s.ImportedOnly[j]) })

	s.Verdict = VerdictPass
	if len(s.Reasons) > 0 {
		s.Verdict = VerdictFail
	}
	return s
}

func vgConfigReasons(c *ScanConfig) []string {
	if c == nil {
		return []string{"scan has no config message"}
	}
	var r []string
	if c.ScannerName != vgScannerName {
		r = append(r, fmt.Sprintf("scanner_name %q is not %q", c.ScannerName, vgScannerName))
	}
	if !strings.HasPrefix(c.ProtocolVersion, vgProtoPrefix) {
		r = append(r, fmt.Sprintf("protocol_version %q is not %s*", c.ProtocolVersion, vgProtoPrefix))
	}
	if c.ScanLevel != vgScanLevel {
		r = append(r, fmt.Sprintf("scan_level %q is not %q", c.ScanLevel, vgScanLevel))
	}
	if c.ScanMode != vgScanMode {
		r = append(r, fmt.Sprintf("scan_mode %q is not %q", c.ScanMode, vgScanMode))
	}
	if c.DB != vgDB {
		r = append(r, fmt.Sprintf("db %q is not %q", c.DB, vgDB))
	}
	if c.GoVersion == "" {
		r = append(r, "go_version is empty")
	}
	return r
}

func vgClassify(s *Summary, id string, aliases []string, findings []VulnFinding, acc Acceptor) {
	type modVer struct{ module, version string }
	called := map[modVer][]VulnFinding{}
	for _, f := range findings {
		if f.Trace[0].Function != "" {
			k := modVer{f.Trace[0].Module, f.Trace[0].Version}
			called[k] = append(called[k], f)
		}
	}
	if len(called) == 0 {
		s.ImportedOnly = append(s.ImportedOnly, vgAdvisory(id, aliases, vgPick(findings)))
		return
	}
	keys := make([]modVer, 0, len(called))
	for k := range called {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].module != keys[j].module {
			return keys[i].module < keys[j].module
		}
		return keys[i].version < keys[j].version
	})
	for _, k := range keys {
		adv := vgAdvisory(id, aliases, vgPick(called[k]))
		if acc != nil {
			if file, just, ok := acc.Match(id, append([]string(nil), aliases...), k.module, k.version); ok {
				s.Accepted = append(s.Accepted, AcceptedAdvisory{Advisory: adv, File: file, Justification: just})
				continue
			}
		}
		s.Called = append(s.Called, adv)
		s.Reasons = append(s.Reasons, fmt.Sprintf("unaccepted called advisory %s in %s@%s (%s)", id, k.module, k.version, adv.Symbol))
	}
}

func vgPick(fs []VulnFinding) VulnFinding {
	best := fs[0]
	for _, f := range fs[1:] {
		if vgFindingKey(f) < vgFindingKey(best) {
			best = f
		}
	}
	return best
}

func vgFindingKey(f VulnFinding) string {
	t := f.Trace[0]
	return strings.Join([]string{t.Module, t.Version, t.Package, t.Function, t.Receiver, f.FixedVersion}, "\x00")
}

func vgAdvisory(id string, aliases []string, f VulnFinding) Advisory {
	t := f.Trace[0]
	return Advisory{
		ID:           id,
		Aliases:      append([]string{}, aliases...),
		Module:       t.Module,
		Version:      t.Version,
		FixedVersion: f.FixedVersion,
		Symbol:       vgSymbol(t),
	}
}

func vgSymbol(t TraceFrame) string {
	if t.Function == "" {
		return t.Package
	}
	parts := []string{}
	if t.Package != "" {
		parts = append(parts, t.Package)
	}
	if t.Receiver != "" {
		parts = append(parts, t.Receiver)
	}
	return strings.Join(append(parts, t.Function), ".")
}

func vgAliases(o VulnOSV) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, a := range o.Aliases {
		if a != "" && !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	sort.Strings(out)
	return out
}

func vgAdvLess(a, b Advisory) bool {
	if a.ID != b.ID {
		return a.ID < b.ID
	}
	if a.Module != b.Module {
		return a.Module < b.Module
	}
	return a.Version < b.Version
}

func vgTarget(t Target) Target {
	t.Tags = append([]string{}, t.Tags...)
	return t
}

func WriteSummary(path string, s Summary) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("vulngate: marshal summary: %w", err)
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("vulngate: create summary dir: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("vulngate: write summary: %w", err)
	}
	return nil
}

func ReadSummary(path string) (Summary, error) {
	f, err := os.Open(path)
	if err != nil {
		return Summary{}, fmt.Errorf("vulngate: open summary: %w", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, vgMaxBytes+1))
	if err != nil {
		return Summary{}, fmt.Errorf("vulngate: read summary: %w", err)
	}
	if len(raw) > vgMaxBytes {
		return Summary{}, fmt.Errorf("vulngate: summary exceeds %d bytes", vgMaxBytes)
	}
	return vgDecodeSummary(raw)
}

func vgDecodeSummary(raw []byte) (Summary, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var s Summary
	if err := dec.Decode(&s); err != nil {
		return Summary{}, fmt.Errorf("vulngate: decode summary: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Summary{}, errors.New("vulngate: trailing data after summary")
	}
	if s.Schema != SummarySchema {
		return Summary{}, fmt.Errorf("vulngate: unknown summary schema %d", s.Schema)
	}
	if err := vgCheckVerdict(s); err != nil {
		return Summary{}, err
	}
	return s, nil
}

func vgCheckVerdict(s Summary) error {
	switch s.Verdict {
	case VerdictFail:
	case VerdictPass:
		if len(s.Reasons) > 0 || len(s.Called) > 0 {
			return errors.New("vulngate: pass summary carries reasons or called advisories")
		}
	default:
		return fmt.Errorf("vulngate: unknown verdict %q", s.Verdict)
	}
	return nil
}
