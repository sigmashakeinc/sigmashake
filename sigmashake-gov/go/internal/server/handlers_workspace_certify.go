package server

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

func (r *Router) registerWorkspaceCertify() {
	r.mux.HandleFunc("GET /api/json/workspace/certify", r.handleJSONWorkspaceCertify)
	r.mux.HandleFunc("GET /api/json/workspace/certify/text", r.handleJSONWorkspaceCertifyText)
	r.mux.HandleFunc("GET /api/json/workspace/certify/stream", r.handleJSONWorkspaceCertifyStream)
}

const (
	wscertCacheTTLMs        = 30_000 * time.Millisecond
	wscertStaleAfterMs      = 7 * 24 * time.Hour
	wscertReviewStaleWarnMs = 180 * 24 * time.Hour
	wscertReviewStaleFailMs = 365 * 24 * time.Hour
	wscertADRStaleAfterMs   = 365 * 24 * time.Hour
	wscertThirtyDaysMs      = 30 * 24 * time.Hour
	wscertNinetyDaysMs      = 90 * 24 * time.Hour
	wscertOneEightyDaysMs   = 180 * 24 * time.Hour

	wscertFailureModeOKCount   = 6
	wscertFailureModeWarnCount = 3
	wscertADROKCount           = 3

	wscertSchemaNoteStr = "create .security.toml — see sigmashake-security/data/frameworks/SCHEMA.md"
)

var wscertDimWeights = map[string]int{
	"source":       6,
	"format":       4,
	"lint":         8,
	"types":        10,
	"tests":        14,
	"security":     14,
	"build":        6,
	"deploy":       8,
	"reliability":  10,
	"operations":   6,
	"supply_chain": 6,
	"architecture": 5,
	"privacy":      3,
}

var wscertDimOrder = []string{
	"source",
	"format",
	"lint",
	"types",
	"tests",
	"security",
	"build",
	"deploy",
	"reliability",
	"operations",
	"supply_chain",
	"architecture",
	"privacy",
}

var wscertDimLabels = map[string]string{
	"source":       "Source",
	"format":       "Format",
	"lint":         "Lint",
	"types":        "Types",
	"tests":        "Tests",
	"security":     "Security",
	"build":        "Build",
	"deploy":       "Deploy",
	"reliability":  "Reliability",
	"operations":   "Operations",
	"supply_chain": "Supply chain",
	"architecture": "Architecture",
	"privacy":      "Privacy",
}

type wscertCertSignal struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	State string `json:"state"`
	Note  string `json:"note"`
}

type wscertCertDimension struct {
	ID      string             `json:"id"`
	Label   string             `json:"label"`
	Score   int                `json:"score"`
	Signals []wscertCertSignal `json:"signals"`
}

type wscertCertReport struct {
	Slug        string                `json:"slug"`
	GeneratedAt int64                 `json:"generatedAt"`
	Score       int                   `json:"score"`
	Level       string                `json:"level"`
	Dimensions  []wscertCertDimension `json:"dimensions"`
	Cached      bool                  `json:"cached"`
}

type wscertCertificationResponse struct {
	GeneratedAt  int64                       `json:"generatedAt"`
	OverallScore int                         `json:"overallScore"`
	OverallLevel string                      `json:"overallLevel"`
	Reports      map[string]wscertCertReport `json:"reports"`
}

type confGrandfatherEntry struct {
	Slug             string `json:"slug"`
	Artifact         string `json:"artifact"`
	ValidatorVersion string `json:"validatorVersion"`
	Reason           string `json:"reason"`
	Owner            string `json:"owner"`
	ApprovedBy       string `json:"approvedBy"`
	ApprovedAt       string `json:"approvedAt"`
	ExpiresAt        string `json:"expiresAt"`
}

const confManifestVersion = "1.1.0"

type confGrandfatherAllowlist struct {
	Cutoff         string                 `json:"cutoff"`
	CutoffSlugs    []string               `json:"cutoffSlugs"`
	SnapshotSha256 string                 `json:"snapshotSha256"`
	Grandfathered  []confGrandfatherEntry `json:"grandfathered"`
}

func confLoadGrandfatherAllowlist(monoRoot string) confGrandfatherAllowlist {
	p := filepath.Join(monoRoot, "shared/agent-config/conformance/grandfather-allowlist.json")
	data, err := fpReadFile(p)
	if err != nil {
		return confGrandfatherAllowlist{}
	}
	var raw confGrandfatherAllowlist
	if json.Unmarshal(data, &raw) != nil {
		return confGrandfatherAllowlist{}
	}
	return raw
}

func confLoadGrandfatherEntries(monoRoot string) []confGrandfatherEntry {
	return confLoadGrandfatherAllowlist(monoRoot).Grandfathered
}

const confGrandfatherFieldSep = "\x01"

func confCanonicalAllowlistPlaintext(cutoffSlugs []string, entries []confGrandfatherEntry) string {
	cutoffSorted := append([]string(nil), cutoffSlugs...)
	sort.Strings(cutoffSorted)
	cutoffPart := strings.Join(cutoffSorted, ",")

	keys := make([]string, 0, len(entries))
	for _, e := range entries {
		keys = append(keys, strings.Join([]string{
			e.Slug, e.Artifact, e.ValidatorVersion, e.Reason, e.Owner, e.ApprovedBy, e.ApprovedAt, e.ExpiresAt,
		}, confGrandfatherFieldSep))
	}
	sort.Strings(keys)
	gfPart := strings.Join(keys, "\n")

	return cutoffPart + "\n---\n" + gfPart
}

func confSnapshotIsValid(a confGrandfatherAllowlist) bool {
	if strings.TrimSpace(a.SnapshotSha256) == "" {
		return false
	}
	sum := sha256.Sum256([]byte(confCanonicalAllowlistPlaintext(a.CutoffSlugs, a.Grandfathered)))
	return hex.EncodeToString(sum[:]) == a.SnapshotSha256
}

var confGrandfatherISORe = lazyRe(`^\d{4}-\d{2}-\d{2}(T.*)?$`)

func confIsISODate(s string) bool {
	if !confGrandfatherISORe().MatchString(s) {
		return false
	}
	_, err := wscertParseDate(s)
	return err == nil
}

func confApproverAllowed(catalog confFrameworkCatalog, approvedBy string) bool {
	for _, a := range catalog.ApprovedApprovers {
		if a == approvedBy {
			return true
		}
	}
	return false
}

func confIsValidUnexpiredGrandfather(
	e confGrandfatherEntry,
	todayIso string,
	catalog confFrameworkCatalog,
	cutoffSlugSet map[string]bool,
) bool {
	if !confGrandfatherFieldsPresent(e) {
		return false
	}
	if !confGrandfatherDatesValid(e, todayIso) {
		return false
	}
	if e.ValidatorVersion != confManifestVersion {
		return false
	}
	if !cutoffSlugSet[e.Slug] {
		return false
	}
	if !confApproverAllowed(catalog, e.ApprovedBy) {
		return false
	}

	maxDays := catalog.MaxExceptionTtlDays
	if maxDays <= 0 {
		return false
	}
	return confGrandfatherTtlWithin(e, maxDays)
}

func confGrandfatherFieldsPresent(e confGrandfatherEntry) bool {
	for _, v := range [...]string{
		e.Slug, e.Artifact, e.ValidatorVersion, e.Reason,
		e.Owner, e.ApprovedBy, e.ApprovedAt, e.ExpiresAt,
	} {
		if strings.TrimSpace(v) == "" {
			return false
		}
	}
	return true
}

func confGrandfatherDatesValid(e confGrandfatherEntry, todayIso string) bool {
	if !confIsISODate(e.ApprovedAt) || !confIsISODate(e.ExpiresAt) {
		return false
	}
	if e.ExpiresAt < todayIso {
		return false
	}
	return e.ApprovedAt <= todayIso
}

func confGrandfatherTtlWithin(e confGrandfatherEntry, maxDays int) bool {
	approvedMs, aErr := wscertParseDate(e.ApprovedAt)
	expiresMs, eErr := wscertParseDate(e.ExpiresAt)
	if aErr != nil || eErr != nil {
		return false
	}
	ttlDays := float64(expiresMs-approvedMs) / float64(24*60*60*1000)
	return ttlDays <= float64(maxDays)
}

func confHasValidGrandfatherCover(
	allowlist confGrandfatherAllowlist,
	snapshotValid bool,
	cutoffSlugSet map[string]bool,
	catalog confFrameworkCatalog,
	slug, artifactID, todayIso string,
) bool {
	if !snapshotValid {
		return false
	}
	for _, e := range allowlist.Grandfathered {
		if e.Slug == slug && e.Artifact == artifactID &&
			confIsValidUnexpiredGrandfather(e, todayIso, catalog, cutoffSlugSet) {
			return true
		}
	}
	return false
}

type confCoverage string

type confServiceCoverage struct {
	Slug     string       `json:"slug"`
	Coverage confCoverage `json:"coverage"`
	Detail   string       `json:"detail"`
}

const (
	confArtifactFramework = "security-toml-frameworks"
	confArtifactQuality   = "certification-toml"
)

func confClassifyService(
	slug, monoRoot string,
	allowlist confGrandfatherAllowlist,
	snapshotValid bool,
	cutoffSlugSet map[string]bool,
	catalog confFrameworkCatalog,
	todayIso string,
) confServiceCoverage {
	serviceDir := filepath.Join(monoRoot, slug)
	frameworkState := confArtifactState(".security.toml", serviceDir, monoRoot)
	qualityState := confArtifactState("docs/certification.toml", serviceDir, monoRoot)

	invalidArtifacts := []string{}
	if frameworkState == "invalid" {
		invalidArtifacts = append(invalidArtifacts, confArtifactFramework)
	}
	if qualityState == "invalid" {
		invalidArtifacts = append(invalidArtifacts, confArtifactQuality)
	}

	if len(invalidArtifacts) > 0 {
		allCovered := true
		for _, artifactID := range invalidArtifacts {
			if !confHasValidGrandfatherCover(allowlist, snapshotValid, cutoffSlugSet, catalog, slug, artifactID, todayIso) {
				allCovered = false
				break
			}
		}
		if allCovered {
			return confServiceCoverage{
				Slug:     slug,
				Coverage: "valid-exception",
				Detail:   fmt.Sprintf("covered by an unexpired, schema-complete grandfathered exception: %s", strings.Join(invalidArtifacts, ", ")),
			}
		}
		return confServiceCoverage{
			Slug:     slug,
			Coverage: "uncovered",
			Detail:   fmt.Sprintf("missing/invalid/expired/undocumented coverage for: %s", strings.Join(invalidArtifacts, ", ")),
		}
	}

	pendingArtifacts := []string{}
	if frameworkState == "pending" {
		pendingArtifacts = append(pendingArtifacts, confArtifactFramework)
	}
	if qualityState == "pending" {
		pendingArtifacts = append(pendingArtifacts, confArtifactQuality)
	}
	if len(pendingArtifacts) > 0 {
		return confServiceCoverage{
			Slug:     slug,
			Coverage: "pending-attestation",
			Detail:   fmt.Sprintf("present and schema-valid, but honest \"gap\" statuses remain (no exception needed): %s", strings.Join(pendingArtifacts, ", ")),
		}
	}

	return confServiceCoverage{
		Slug:     slug,
		Coverage: "attested",
		Detail:   "both framework certification artifacts are schema-valid, evidence-complete, and gap-free",
	}
}

type confRollup struct {
	AttestedCount           int
	ValidExceptionCount     int
	PendingAttestationCount int
	UncoveredCount          int
	Total                   int
	AttestedPct             int
	ExceptionSummary        string
	Services                []confServiceCoverage
}

func confTrackedServiceSlugs(monoRoot string) []string {
	dirs := confOnDiskServiceDirs(monoRoot)
	out := wscertRunGit(monoRoot, "ls-tree", "--name-only", "HEAD")
	if out != "" {
		slugs := []string{}
		for _, n := range strings.Split(out, "\n") {
			n = strings.TrimSpace(n)
			if strings.HasPrefix(n, "sigmashake-") && dirs[n] {
				slugs = append(slugs, n)
			}
		}
		sort.Strings(slugs)
		return slugs
	}

	slugs := make([]string, 0, len(dirs))
	for n := range dirs {
		slugs = append(slugs, n)
	}
	sort.Strings(slugs)
	return slugs
}

func confOnDiskServiceDirs(monoRoot string) map[string]bool {
	set := map[string]bool{}
	entries, err := fpReadDir(monoRoot)
	if err != nil {
		return set
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "sigmashake-") {
			set[entry.Name()] = true
		}
	}
	return set
}

func confBuildExceptionSummary(services []confServiceCoverage, gfEntries []confGrandfatherEntry) string {
	exceptionSlugs := map[string]bool{}
	for _, svc := range services {
		if svc.Coverage == "valid-exception" {
			exceptionSlugs[svc.Slug] = true
		}
	}
	if len(exceptionSlugs) == 0 {
		return "no services on time-bound exceptions"
	}

	expiries := []string{}
	for _, e := range gfEntries {
		if exceptionSlugs[e.Slug] && strings.TrimSpace(e.ExpiresAt) != "" {
			expiries = append(expiries, e.ExpiresAt)
		}
	}
	sort.Strings(expiries)

	plural := "s"
	if len(exceptionSlugs) == 1 {
		plural = ""
	}
	if len(expiries) > 0 {
		return fmt.Sprintf("%d service%s on time-bound exceptions, nearest expiry %s", len(exceptionSlugs), plural, expiries[0])
	}
	return fmt.Sprintf("%d service%s on time-bound exceptions", len(exceptionSlugs), plural)
}

func confComputeCertificationRollup(monoRoot string, filterSlugs []string) confRollup {
	allowlist := confLoadGrandfatherAllowlist(monoRoot)
	snapshotValid := confSnapshotIsValid(allowlist)
	cutoffSlugSet := make(map[string]bool, len(allowlist.CutoffSlugs))
	for _, s := range allowlist.CutoffSlugs {
		cutoffSlugSet[s] = true
	}
	catalog := confLoadCatalog()
	todayIso := time.Now().UTC().Format("2006-01-02")
	var slugs []string
	if filterSlugs == nil {
		slugs = confTrackedServiceSlugs(monoRoot)
	} else {
		slugs = append([]string{}, filterSlugs...)
	}

	services := make([]confServiceCoverage, 0, len(slugs))
	for _, slug := range slugs {
		services = append(services, confClassifyService(slug, monoRoot, allowlist, snapshotValid, cutoffSlugSet, catalog, todayIso))
	}

	r := confRollup{Total: len(services), Services: services}
	for _, svc := range services {
		switch svc.Coverage {
		case "attested":
			r.AttestedCount++
		case "valid-exception":
			r.ValidExceptionCount++
		case "pending-attestation":
			r.PendingAttestationCount++
		case "uncovered":
			r.UncoveredCount++
		}
	}
	if r.Total > 0 {
		r.AttestedPct = int(math.Round(float64(r.AttestedCount) / float64(r.Total) * 100))
	}
	r.ExceptionSummary = confBuildExceptionSummary(services, allowlist.Grandfathered)
	return r
}

func confDeriveCertificationStatus(total, uncovered, validException, pending int) string {
	if total <= 0 {
		return "not_evaluated"
	}
	if uncovered > 0 {
		return "not_ready"
	}
	if validException > 0 {
		return "ready_with_exceptions"
	}
	if pending > 0 {
		return "covered_pending_attestation"
	}
	return "attested"
}

type confFields struct {
	CertificationStatus     string `json:"certificationStatus"`
	AttestedPct             int    `json:"attestedPct"`
	ValidExceptionCount     int    `json:"validExceptionCount"`
	PendingAttestationCount int    `json:"pendingAttestationCount"`
	UncoveredCount          int    `json:"uncoveredCount"`
	ExceptionSummary        string `json:"exceptionSummary"`
}

func confFieldsFromRollup(r confRollup) confFields {
	return confFields{
		CertificationStatus:     confDeriveCertificationStatus(r.Total, r.UncoveredCount, r.ValidExceptionCount, r.PendingAttestationCount),
		AttestedPct:             r.AttestedPct,
		ValidExceptionCount:     r.ValidExceptionCount,
		PendingAttestationCount: r.PendingAttestationCount,
		UncoveredCount:          r.UncoveredCount,
		ExceptionSummary:        r.ExceptionSummary,
	}
}

func confNotEvaluatedFields() confFields {
	return confFields{
		CertificationStatus: "not_evaluated",
		ExceptionSummary:    "no data — not evaluated",
	}
}

var confKnownCertificationStatuses = map[string]bool{
	"attested":                    true,
	"ready_with_exceptions":       true,
	"covered_pending_attestation": true,
	"not_ready":                   true,
	"not_evaluated":               true,
}

func confNormalizeStatus(status string) string {
	if confKnownCertificationStatuses[status] {
		return status
	}
	return "not_evaluated"
}

func confIsEffectivelyReady(ready bool, status string) bool {
	status = confNormalizeStatus(status)
	return ready && status != "not_ready" && status != "not_evaluated"
}

func confFormatVerdict(ready bool, blockerCount int, status string, attestedPct, uncoveredCount int, exceptionSummary string, validExceptionCount, pendingAttestationCount int) string {
	status = confNormalizeStatus(status)
	if status == "not_evaluated" {
		return "no data — not evaluated"
	}
	if !confIsEffectivelyReady(ready, status) {
		if blockerCount > 0 {
			s := "s"
			if blockerCount == 1 {
				s = ""
			}
			return fmt.Sprintf("NOT READY — %d blocking gap%s", blockerCount, s)
		}
		s := "s"
		if uncoveredCount == 1 {
			s = ""
		}
		return fmt.Sprintf("NOT READY — %d service%s uncovered by mandatory framework certification", uncoveredCount, s)
	}
	if status == "attested" {
		return "PRODUCTION READY"
	}
	parts := []string{}
	if validExceptionCount > 0 {
		parts = append(parts, exceptionSummary)
	}
	if pendingAttestationCount > 0 {
		parts = append(parts, fmt.Sprintf("%d pending attestation", pendingAttestationCount))
	}
	return fmt.Sprintf("MANDATORY CHECKS COVERED — %s (attested %d%%)", strings.Join(parts, ", "), attestedPct)
}

func confFormatVerdictShort(ready bool, status string) string {
	status = confNormalizeStatus(status)
	if status == "not_evaluated" {
		return "Not evaluated"
	}
	if !confIsEffectivelyReady(ready, status) {
		return "Not ready"
	}
	if status == "ready_with_exceptions" {
		return "Ready — exceptions"
	}
	if status == "covered_pending_attestation" {
		return "Ready — pending attestation"
	}
	return "Ready"
}

func wscertSignalScore(state string) int {
	switch state {
	case "ok":
		return 100
	case "warn":
		return 60
	case "unknown":
		return 50
	case "missing":
		return 25
	default:
		return 0
	}
}

func wscertDimensionScore(signals []wscertCertSignal) int {
	if len(signals) == 0 {
		return 0
	}
	sum := 0
	for _, s := range signals {
		sum += wscertSignalScore(s.State)
	}
	return int(math.Round(float64(sum) / float64(len(signals))))
}

func wscertLevelFor(score int) string {
	if score >= 95 {
		return "gold"
	}
	if score >= 80 {
		return "silver"
	}
	if score >= 60 {
		return "bronze"
	}
	return "unfit"
}

func wscertMtimeOf(path string) int64 {
	fi, err := fpStat(path)
	if err != nil {
		return -1
	}
	return fi.ModTime().UnixMilli()
}

const wscertDocTimesTTL = 15 * time.Second

type wscertDocTimesEntry struct {
	times   map[string]int64
	expires time.Time
	git     string
}

var (
	wscertDocTimesMu    sync.Mutex
	wscertDocTimesCache = map[string]wscertDocTimesEntry{}
)

func wscertIsDocPath(p string) bool {
	switch {
	case p == "sbom.spdx.json", strings.HasSuffix(p, "/sbom.spdx.json"):
		return true
	case p == "docs/security/threat-model.md", strings.HasSuffix(p, "/docs/security/threat-model.md"):
		return true
	}
	dir := path.Dir(p)
	if dir == "docs/adr" || strings.HasSuffix(dir, "/docs/adr") {
		return wscertADRFileRe().MatchString(path.Base(p))
	}
	return false
}

func wscertGitTop(dir string) string {
	for d := filepath.Clean(dir); ; {
		if _, err := fpLstatKind(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}

func wscertRepoDocTimes(top string) map[string]int64 {
	wscertDocTimesMu.Lock()
	defer wscertDocTimesMu.Unlock()
	fpNoteGit(top)
	token := fpGitToken(top)
	if times, ok := wscertDocTimesHit(top, token); ok {
		return times
	}
	times := wscertReadDocTimes(top)
	wscertDocTimesCache[top] = wscertDocTimesEntry{times: times, expires: time.Now().Add(wscertDocTimesTTL), git: token}
	return times
}

func wscertReadDocTimes(top string) map[string]int64 {
	times := map[string]int64{}
	wscertCountExec(top)
	cmd := exec.Command("git", "-C", top, "-c", "core.quotepath=false", "log", "--name-only", "--no-renames", "--format=%x01%ct")
	winhide.Hide(cmd)
	if pipe, err := cmd.StdoutPipe(); err == nil && cmd.Start() == nil {
		wscertScanDocTimes(pipe, times)
		_, _ = io.Copy(io.Discard, pipe)
		_ = cmd.Wait()
	}
	return times
}

func wscertScanDocTimes(pipe io.Reader, times map[string]int64) {
	cur := int64(-1)
	sc := bufio.NewScanner(pipe)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "\x01") {
			n, perr := strconv.ParseInt(line[1:], 10, 64)
			if perr != nil {
				cur = -1
			} else {
				cur = n * 1000
			}
			continue
		}
		if cur < 0 || !wscertIsDocPath(line) {
			continue
		}
		if _, seen := times[line]; !seen {
			times[line] = cur
		}
	}
}

func wscertDocTimesHit(top, token string) (map[string]int64, bool) {
	e, ok := wscertDocTimesCache[top]
	if !ok || !time.Now().Before(e.expires) || e.git != token {
		return nil, false
	}
	return e.times, true
}

func wscertGitDocTimes(dir string) map[string]int64 {
	out := map[string]int64{}
	top := wscertGitTop(dir)
	if top == "" {
		return out
	}
	prefix := ""
	if rel, err := filepath.Rel(top, dir); err == nil && rel != "." {
		prefix = filepath.ToSlash(rel) + "/"
	}
	for k, v := range wscertRepoDocTimes(top) {
		if strings.HasPrefix(k, prefix) {
			out[strings.TrimPrefix(k, prefix)] = v
		}
	}
	return out
}

func wscertDocMtime(dir string, times map[string]int64, rel string) int64 {
	if t, ok := times[rel]; ok {
		return t
	}
	return wscertMtimeOf(filepath.Join(dir, filepath.FromSlash(rel)))
}

func wscertIsFresh(mtimeMs int64) bool {
	if mtimeMs < 0 {
		return false
	}
	return time.Now().UnixMilli()-mtimeMs < wscertStaleAfterMs.Milliseconds()
}

type wscertSentinel struct {
	ok      *bool
	freshAt int64
	naWhy   string
	skipWhy string
	errWhy  string
	na      bool
	skip    bool
	errored bool
}

const (
	wscertNAPrefix           = "not applicable on "
	wscertRationaleReadBytes = 1024
	wscertSentinelCap        = 4 << 10
	wscertRationaleFileCap   = 64 << 10
	wscertRationaleMaxChars  = 160
)

func wscertReadRationale(path string) string {
	_, _ = fpStat(path + ".rationale")
	f, size, err := factoryOpenRegular(path + ".rationale") // fp-ok: fpStat above
	if err != nil {
		return ""
	}
	defer f.Close()
	if size > wscertRationaleFileCap {
		return ""
	}
	buf, _ := io.ReadAll(io.LimitReader(f, wscertRationaleReadBytes))
	line := strings.SplitN(string(buf), "\n", 2)[0]
	line = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == 0x85 || r == 0xFEFF {
			return ' '
		}
		return r
	}, line)
	line = strings.Join(strings.Fields(line), " ")
	if r := []rune(line); len(r) > wscertRationaleMaxChars {
		line = string(r[:wscertRationaleMaxChars-1]) + "…"
	}
	return line
}

func wscertReadSentinel(path string) wscertSentinel {
	_, _ = fpStat(path)
	f, fi, err := factoryOpenRegularInfo(path) // fp-ok: fpStat above
	if fi == nil {
		return wscertSentinel{ok: nil, freshAt: -1}
	}
	if err != nil {
		return wscertSentinel{ok: nil, freshAt: fi.ModTime().UnixMilli()}
	}
	defer f.Close()
	mtime := fi.ModTime().UnixMilli()
	data, err := io.ReadAll(io.LimitReader(f, wscertSentinelCap+1))
	if err != nil || len(data) > wscertSentinelCap {
		return wscertSentinel{ok: nil, freshAt: mtime}
	}
	content := strings.ToLower(strings.TrimSpace(string(data)))
	ok := content == "ok" || content == "pass" || content == "passing"
	s := wscertSentinel{ok: &ok, freshAt: mtime}
	if content == "skip" {
		why := wscertReadRationale(path)
		s.skip = true
		s.skipWhy = why
		if strings.HasPrefix(strings.ToLower(why), wscertNAPrefix) {
			s.na = true
			s.naWhy = why
		}
	}
	if content == "error" {
		s.errored = true
		s.errWhy = wscertReadRationale(path)
	}
	return s
}

func wscertNASignal(id, label string, s wscertSentinel) wscertCertSignal {
	state := "ok"
	note := "n/a — " + s.naWhy
	if !wscertIsFresh(s.freshAt) {
		state = "warn"
		note = fmt.Sprintf("n/a — %s (stale, %s)", s.naWhy, wscertAgeNote(s.freshAt))
	}
	return wscertCertSignal{ID: id, Label: label, State: state, Note: note}
}

func wscertAgeNote(freshAtMs int64) string {
	if freshAtMs < 0 {
		return "never run"
	}
	ageMs := time.Now().UnixMilli() - freshAtMs
	days := ageMs / (24 * 60 * 60 * 1000)
	if days < 1 {
		hours := ageMs / (60 * 60 * 1000)
		if hours < 1 {
			mins := ageMs / (60 * 1000)
			if mins <= 1 {
				return "just now"
			}
			return fmt.Sprintf("%dm ago", mins)
		}
		return fmt.Sprintf("%dh ago", hours)
	}
	return fmt.Sprintf("%dd ago", days)
}

var wscertGitTimeout = 10 * time.Second

var wscertDeployGateTimeout = 30 * time.Second

const wscertGitWaitDelay = 500 * time.Millisecond

var (
	wscertExecMu     sync.Mutex
	wscertExecCounts = map[string]int64{}
)

func wscertCountExec(dir string) {
	wscertExecMu.Lock()
	wscertExecCounts[filepath.Clean(dir)]++
	wscertExecMu.Unlock()
}

func wscertExecCountUnder(root string) int64 {
	root = filepath.Clean(root)
	wscertExecMu.Lock()
	defer wscertExecMu.Unlock()
	var n int64
	for dir, c := range wscertExecCounts {
		if dir == root || strings.HasPrefix(dir, root+string(filepath.Separator)) {
			n += c
		}
	}
	return n
}

func wscertRunGit(cwd string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), wscertGitTimeout)
	defer cancel()
	return wscertRunGitCtx(ctx, cwd, args...)
}

func wscertRunGitCtx(ctx context.Context, cwd string, args ...string) string {
	fpNoteGit(cwd)
	gitArgs := append([]string{"-c", "core.fsmonitor=false", "-C", cwd}, args...)
	wscertCountExec(cwd)
	cmd := exec.CommandContext(ctx, "git", gitArgs...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	cmd.WaitDelay = wscertGitWaitDelay
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func wscertFindGoModule(dir string) string {
	if wscertFileExists(filepath.Join(dir, "go.mod")) {
		return dir
	}
	if wscertFileExists(filepath.Join(dir, "go", "go.mod")) {
		return filepath.Join(dir, "go")
	}
	entries, err := fpReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		if wscertFileExists(filepath.Join(dir, name, "go.mod")) {
			return filepath.Join(dir, name)
		}
	}
	return ""
}

func wscertHasGoTests(dir string) bool {
	mod := wscertFindGoModule(dir)
	if mod == "" {
		return false
	}
	found := false
	_ = filepath.WalkDir(mod, func(path string, d os.DirEntry, err error) error { // fp-ok: fpNote below records each dir
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if path != mod && (strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules") {
				return filepath.SkipDir
			}
			fpNote(path)
			return nil
		}
		if strings.HasSuffix(d.Name(), "_test.go") {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

type wscertTomlSection map[string]interface{}
type wscertParsedToml map[string]wscertTomlSection

func wscertStripTrailingComment(raw string) string {
	inSingle := false
	inDouble := false
	for i, ch := range raw {
		switch {
		case ch == '"' && !inSingle:
			inDouble = !inDouble
		case ch == '\'' && !inDouble:
			inSingle = !inSingle
		case ch == '#' && !inSingle && !inDouble:
			return strings.TrimRight(raw[:i], " \t")
		}
	}
	return raw
}

var wscertTableHeaderRe = lazyRe(`^\[([A-Za-z0-9_]+)\]$`)

func wscertParseSecurityToml(src string) wscertParsedToml {
	result := wscertParsedToml{}
	section := "__top__"
	for _, rawLine := range strings.Split(src, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := wscertTableHeaderRe().FindStringSubmatch(line); m != nil {
			section = m[1]
			if _, ok := result[section]; !ok {
				result[section] = wscertTomlSection{}
			}
			continue
		}
		wscertTomlAssign(result, section, line)
	}
	return result
}

func wscertTomlAssign(result wscertParsedToml, section, line string) {
	eqIdx := strings.IndexByte(line, '=')
	if eqIdx < 1 {
		return
	}
	key := strings.TrimSpace(line[:eqIdx])
	rawVal := wscertStripTrailingComment(strings.TrimSpace(line[eqIdx+1:]))
	if _, ok := result[section]; !ok {
		result[section] = wscertTomlSection{}
	}
	sec := result[section]
	if strings.HasPrefix(rawVal, "[") {
		sec[key] = wscertTomlArray(rawVal)
	} else if rawVal == "true" || rawVal == "false" {
		sec[key] = rawVal == "true"
	} else {
		sec[key] = strings.Trim(rawVal, `"'`)
	}
}

func wscertTomlArray(rawVal string) []string {
	lastBracket := strings.LastIndex(rawVal, "]")
	inner := ""
	if lastBracket > 0 {
		inner = rawVal[1:lastBracket]
	}
	var items []string
	for _, tok := range strings.Split(inner, ",") {
		if s := wscertTomlItem(tok); s != "" {
			items = append(items, s)
		}
	}
	if items == nil {
		items = []string{}
	}
	return items
}

func wscertTomlItem(tok string) string {
	s := strings.TrimSpace(tok)
	if s != "" && wscertIsQuote(s[0]) {
		s = s[1:]
	}
	if s != "" && wscertIsQuote(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	return s
}

func wscertIsQuote(c byte) bool {
	return c == '"' || c == '\''
}

var wscertOWASPWebControls = []string{
	"A01", "A02", "A03", "A04", "A05",
	"A06", "A07", "A08", "A09", "A10",
}

var wscertOWASPLLMControls = []string{
	"LLM01", "LLM02", "LLM03", "LLM04", "LLM05",
	"LLM06", "LLM07", "LLM08", "LLM09", "LLM10",
}

var wscertMITREAttackControls = []string{
	"TA0001", "TA0002", "TA0003", "TA0004", "TA0005",
	"TA0006", "TA0007", "TA0008", "TA0009", "TA0010",
	"TA0011", "TA0040", "TA0042", "TA0043",
}

var wscertMITRED3FENDControls = []string{
	"D3_MODEL", "D3_HARDEN", "D3_DETECT",
	"D3_ISOLATE", "D3_DECEIVE", "D3_EVICT", "D3_RESTORE",
}

var wscertCISV8Controls = []string{
	"CIS-1", "CIS-2", "CIS-3", "CIS-4", "CIS-5", "CIS-6",
	"CIS-7", "CIS-8", "CIS-9", "CIS-10", "CIS-11", "CIS-12",
	"CIS-13", "CIS-14", "CIS-15", "CIS-16", "CIS-17", "CIS-18",
}

var wscertNIST80053R5Controls = []string{
	"AC", "AT", "AU", "CA", "CM", "CP", "IA", "IR", "MA",
	"MP", "PE", "PL", "PM", "PS", "PT", "RA", "SA", "SC", "SI", "SR",
}

var wscertWebSurfaces = map[string]bool{
	"WEB_HTTP":    true,
	"AUTH":        true,
	"DATA_STORE":  true,
	"BEAM_OTP":    true,
	"BROWSER_EXT": true,
}

func wscertControlCoverage(sec wscertTomlSection, controls []string) float64 {
	if sec == nil {
		return 0
	}
	var score, total float64
	for _, c := range controls {
		total++
		v, ok := sec[c]
		if !ok {
			continue
		}
		if s, ok := v.(string); ok {
			if s == "implemented" || s == "na" {
				score += 1
			} else if s == "partial" {
				score += 0.5
			}
		}
	}
	if total == 0 {
		return 0
	}
	return score / total
}

func wscertMetaCritical(meta wscertTomlSection) bool {
	b, ok := meta["critical"].(bool)
	return ok && b
}

func wscertCriticalShortSignal(id, label string, coverage float64) wscertCertSignal {
	state := "warn"
	if coverage < 0.7 {
		state = "fail"
	}
	return wscertCertSignal{
		ID:    id,
		Label: label,
		State: state,
		Note:  fmt.Sprintf("coverage %d%% — target 100%%", int(math.Floor(coverage*100+1e-9))),
	}
}

var wscertKnownSurfaces = map[string]bool{
	"WEB_HTTP": true, "AUTH": true, "DATA_STORE": true, "BEAM_OTP": true,
	"BROWSER_EXT": true, "LLM": true, "NATIVE": true, "INFRA": true,
	"LOCAL_SERVICE": true, "LOCAL_HTTP": true, "CLI": true, "MOBILE_APP": true,
	"LIBRARY": true, "ACCOUNT_STATUS": true,
}

type wscertSurfacesCode int

const (
	wscertSurfacesOK wscertSurfacesCode = iota
	wscertSurfacesNonASCII
	wscertSurfacesCaseMismatch
	wscertSurfacesNoneUsable
)

func wscertSurfacesCheck(surfaces []string) wscertSurfacesCode {
	for _, s := range surfaces {
		for i := 0; i < len(s); i++ {
			if s[i] >= 0x80 {
				return wscertSurfacesNonASCII
			}
		}
	}
	usable := false
	for _, s := range surfaces {
		if wscertKnownSurfaces[s] {
			usable = true
		} else if wscertKnownSurfaces[strings.ToUpper(s)] {
			return wscertSurfacesCaseMismatch
		}
	}
	if !usable {
		return wscertSurfacesNoneUsable
	}
	return wscertSurfacesOK
}

var wscertSurfacesCertifyText = map[wscertSurfacesCode]string{
	wscertSurfacesNonASCII:     "critical service has a surface token that is not ASCII; scope cannot be decided",
	wscertSurfacesCaseMismatch: "critical service has a surface token with a case mismatch; scope cannot be decided",
	wscertSurfacesNoneUsable:   "critical service declares no usable [meta].surfaces; scope cannot be decided",
}

func wscertSurfacesProblem(surfaces []string) string {
	return wscertSurfacesCertifyText[wscertSurfacesCheck(surfaces)]
}

func wscertSurfacesFailSignal(id, label, problem string) wscertCertSignal {
	return wscertCertSignal{ID: id, Label: label, State: "fail", Note: problem}
}

func wscertCoverageSignal(id, label string, coverage float64, inScope, critical bool) wscertCertSignal {
	if !inScope {
		return wscertCertSignal{
			ID:    id,
			Label: label,
			State: "ok",
			Note:  "n/a — not in scope for declared surfaces",
		}
	}
	pct := int(math.Round(coverage * 100))
	if critical && coverage < 1.0 {
		return wscertCriticalShortSignal(id, label, coverage)
	}
	if coverage >= 0.7 {
		return wscertCertSignal{
			ID:    id,
			Label: label,
			State: "ok",
			Note:  fmt.Sprintf("coverage %d%%", pct),
		}
	}
	if coverage >= 0.5 {
		return wscertCertSignal{
			ID:    id,
			Label: label,
			State: "warn",
			Note:  fmt.Sprintf("coverage %d%% — target ≥ 70%%", pct),
		}
	}
	return wscertCertSignal{
		ID:    id,
		Label: label,
		State: "fail",
		Note:  fmt.Sprintf("coverage %d%% — target ≥ 70%%", pct),
	}
}

type wscertParsedPkg struct {
	scripts         []string
	devDependencies map[string]string
}

func wscertReadPkg(dir string) wscertParsedPkg {
	p := filepath.Join(dir, "package.json")
	data, err := fpReadFile(p)
	if err != nil {
		return wscertParsedPkg{scripts: nil, devDependencies: map[string]string{}}
	}
	var raw struct {
		Scripts         map[string]json.RawMessage `json:"scripts"`
		DevDependencies map[string]string          `json:"devDependencies"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return wscertParsedPkg{scripts: nil, devDependencies: map[string]string{}}
	}
	scripts := make([]string, 0, len(raw.Scripts))
	for k := range raw.Scripts {
		if strings.HasPrefix(k, "//") {
			continue
		}
		scripts = append(scripts, k)
	}
	sort.Strings(scripts)
	devDeps := raw.DevDependencies
	if devDeps == nil {
		devDeps = map[string]string{}
	}
	return wscertParsedPkg{scripts: scripts, devDependencies: devDeps}
}

func (p *wscertParsedPkg) hasScript(name string) bool {
	for _, s := range p.scripts {
		if s == name {
			return true
		}
	}
	return false
}

func (p *wscertParsedPkg) hasScriptSuffix(suffix string) bool {
	for _, s := range p.scripts {
		if strings.HasSuffix(s, suffix) {
			return true
		}
	}
	return false
}

func (p *wscertParsedPkg) hasAnyScript(names ...string) bool {
	for _, n := range names {
		if p.hasScript(n) {
			return true
		}
	}
	return false
}

func (p *wscertParsedPkg) hasDevDep(name string) bool {
	_, ok := p.devDependencies[name]
	return ok
}

var wscertADRFileRe = lazyRe(`^\d{4}-[A-Za-z0-9][A-Za-z0-9-]*\.md$`)

type wscertAdrDirSummary struct {
	path              string
	present           bool
	count             int
	mostRecentMtimeMs int64
}

func wscertReadAdrDir(p string) wscertAdrDirSummary {
	return wscertReadAdrDirAt(p, nil, "")
}

func wscertReadAdrDirAt(p string, times map[string]int64, relDir string) wscertAdrDirSummary {
	if _, err := fpStatKind(p); err != nil {
		return wscertAdrDirSummary{path: p, present: false, count: 0, mostRecentMtimeMs: -1}
	}
	entries, err := fpReadDir(p)
	if err != nil {
		return wscertAdrDirSummary{path: p, present: false, count: 0, mostRecentMtimeMs: -1}
	}
	count := 0
	mostRecent := int64(-1)
	for _, e := range entries {
		if !wscertADRFileRe().MatchString(e.Name()) {
			continue
		}
		count++
		var m int64
		if t, ok := times[path.Join(relDir, e.Name())]; ok && relDir != "" {
			m = t
		} else {
			fi, err := fpLstat(filepath.Join(p, e.Name()))
			if err != nil {
				continue
			}
			m = fi.ModTime().UnixMilli()
		}
		if mostRecent < 0 || m > mostRecent {
			mostRecent = m
		}
	}
	return wscertAdrDirSummary{path: p, present: true, count: count, mostRecentMtimeMs: mostRecent}
}

var wscertFailureModeHeaderRe = lazyRe(`(?i)^##\s+failure\s+mode\s*:`)

type wscertRunbookResult struct {
	path    string
	present bool
	count   int
}

func wscertReadRunbookFailureModes(path string) wscertRunbookResult {
	data, err := fpReadFile(path)
	if err != nil {
		return wscertRunbookResult{path: path, present: false, count: 0}
	}
	count := 0
	for _, line := range strings.Split(string(data), "\n") {
		if wscertFailureModeHeaderRe().MatchString(line) {
			count++
		}
	}
	return wscertRunbookResult{path: path, present: true, count: count}
}

func wscertHasRationale(path string) bool {
	return wscertSpecificRationale(wscertReadRationale(path))
}

const (
	wscertNARationaleMinChars       = 40
	wscertNARationaleMinWords       = 5
	wscertNARationaleMinUniq        = 4
	wscertNARationaleMinDist        = 8
	wscertNARationaleMinWordLetters = 3
)

var wscertNAPlaceholderWords = map[string]bool{
	"todo": true, "tbd": true, "fixme": true, "placeholder": true,
	"lorem": true, "ipsum": true, "xxx": true,
}

func wscertSpecificRationale(text string) bool {
	if len([]rune(text)) < wscertNARationaleMinChars {
		return false
	}
	words, uniq, ok := wscertRationaleWords(text)
	if !ok {
		return false
	}
	if len(words) < wscertNARationaleMinWords {
		return false
	}
	if len(uniq) < wscertNARationaleMinUniq {
		return false
	}
	distinct := map[rune]bool{}
	for _, r := range strings.ToLower(text) {
		if r != ' ' {
			distinct[r] = true
		}
	}
	return len(distinct) >= wscertNARationaleMinDist
}

func wscertRationaleWords(text string) ([]string, map[string]bool, bool) {
	all := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	var words []string
	uniq := map[string]bool{}
	for _, w := range all {
		if wscertNAPlaceholderWords[w] {
			return nil, nil, false
		}
		letters := 0
		for _, r := range w {
			if unicode.IsLetter(r) {
				letters++
			}
		}
		if letters >= wscertNARationaleMinWordLetters {
			words = append(words, w)
			uniq[w] = true
		}
	}
	return words, uniq, true
}

func wscertDeclaredNA(dir, id, label string) (wscertCertSignal, bool) {
	why := wscertReadRationale(filepath.Join(dir, "docs", "ops", "na-"+id))
	if !wscertSpecificRationale(why) {
		return wscertCertSignal{}, false
	}
	return wscertCertSignal{ID: id, Label: label, State: "ok", Note: "n/a — " + why}, true
}

func wscertFreshOrDeclaredNA(dir, id, label, path string, freshWithin time.Duration, missingNote string) wscertCertSignal {
	sig := wscertFreshSentinelSignal(id, label, path, freshWithin, missingNote)
	if sig.State == "missing" {
		if na, ok := wscertDeclaredNA(dir, id, label); ok {
			return na
		}
	}
	return sig
}

func wscertSentinelBodyIsNA(path string) bool {
	raw, err := fpReadFile(path)
	if err != nil {
		return false
	}
	content := strings.ToLower(strings.TrimSpace(string(raw)))
	return content == "na" || content == "n/a"
}

func wscertNotProvenSignal(id, label string, s wscertSentinel) wscertCertSignal {
	note := fmt.Sprintf("not proven — check could not run %s", wscertAgeNote(s.freshAt))
	if s.errWhy != "" {
		note += ": " + s.errWhy
	}
	return wscertCertSignal{ID: id, Label: label, State: "unknown", Note: note}
}

func wscertFreshSentinelSignal(id, label, path string, freshWithin time.Duration, missingNote string) wscertCertSignal {
	sentinel := wscertReadSentinel(path)
	isNA := wscertSentinelBodyIsNA(path)
	if isNA {
		if !wscertHasRationale(path) {
			return wscertCertSignal{
				ID:    id,
				Label: label,
				State: "warn",
				Note:  fmt.Sprintf("n/a has no rationale — add a specific %s.rationale", filepath.Base(path)),
			}
		}
		passed := true
		sentinel.ok = &passed
	}
	if sentinel.ok == nil {
		return wscertCertSignal{ID: id, Label: label, State: "missing", Note: missingNote}
	}
	if sentinel.errored {
		return wscertNotProvenSignal(id, label, sentinel)
	}
	if !*sentinel.ok {
		return wscertCertSignal{
			ID:    id,
			Label: label,
			State: "fail",
			Note:  fmt.Sprintf("last failed %s", wscertAgeNote(sentinel.freshAt)),
		}
	}
	if isNA {
		return wscertCertSignal{ID: id, Label: label, State: "ok", Note: "n/a — not applicable"}
	}
	var ageMs int64
	if sentinel.freshAt < 0 {
		ageMs = math.MaxInt64
	} else {
		ageMs = time.Now().UnixMilli() - sentinel.freshAt
	}
	targetMs := freshWithin.Milliseconds()
	if ageMs <= targetMs {
		okNote := fmt.Sprintf("last passed %s", wscertAgeNote(sentinel.freshAt))
		return wscertCertSignal{ID: id, Label: label, State: "ok", Note: okNote}
	}
	targetDays := int(math.Round(float64(freshWithin.Milliseconds()) / float64(24*60*60*1000)))
	return wscertCertSignal{
		ID:    id,
		Label: label,
		State: "warn",
		Note:  fmt.Sprintf("stale — last passed %s (target ≤ %dd)", wscertAgeNote(sentinel.freshAt), targetDays),
	}
}

func wscertPathPresentSignal(id, label, path, okNote, missingNote string) wscertCertSignal {
	if _, err := fpStatKind(path); err == nil {
		return wscertCertSignal{ID: id, Label: label, State: "ok", Note: okNote}
	}
	return wscertCertSignal{ID: id, Label: label, State: "missing", Note: missingNote}
}

func wscertSentinelRunSignal(id, label, sentinelPath string) wscertCertSignal {
	sentinel := wscertReadSentinel(sentinelPath)
	if sentinel.ok == nil {
		return wscertCertSignal{ID: id, Label: label, State: "unknown", Note: "never run"}
	}
	if sentinel.na {
		return wscertNASignal(id, label, sentinel)
	}
	if sentinel.errored {
		return wscertNotProvenSignal(id, label, sentinel)
	}
	if *sentinel.ok {
		state := "ok"
		if !wscertIsFresh(sentinel.freshAt) {
			state = "warn"
		}
		return wscertCertSignal{
			ID:    id,
			Label: label,
			State: state,
			Note:  fmt.Sprintf("last passed %s", wscertAgeNote(sentinel.freshAt)),
		}
	}
	return wscertCertSignal{
		ID:    id,
		Label: label,
		State: "fail",
		Note:  fmt.Sprintf("last failed %s", wscertAgeNote(sentinel.freshAt)),
	}
}

func wscertCheckSource(dir string) wscertCertDimension {
	var signals []wscertCertSignal

	status := wscertRunGit(dir, "status", "--porcelain", "--", ".")
	if status == "" {
		signals = append(signals, wscertCertSignal{
			ID: "git_clean", Label: "Working tree clean",
			State: "ok", Note: "no uncommitted changes",
		})
	} else {
		lines := strings.Split(status, "\n")
		signals = append(signals, wscertCertSignal{
			ID: "git_clean", Label: "Working tree clean",
			State: "warn", Note: fmt.Sprintf("%d uncommitted file(s)", len(lines)),
		})
	}

	ab := wscertRunGit(dir, "rev-list", "--left-right", "--count", "HEAD...origin/main", "--", ".")
	if ab != "" {
		parts := strings.Fields(ab)
		ahead, behind := 0, 0
		if len(parts) >= 2 {
			ahead, _ = strconv.Atoi(parts[0])
			behind, _ = strconv.Atoi(parts[1])
		}
		var state, note string
		if behind > 0 {
			state = "fail"
			note = fmt.Sprintf("%d commit(s) behind origin/main — pull before deploy", behind)
		} else if ahead > 0 {
			state = "warn"
			note = fmt.Sprintf("%d commit(s) ahead of origin/main", ahead)
		} else {
			state = "ok"
			note = "in sync with origin/main"
		}
		signals = append(signals, wscertCertSignal{
			ID: "git_sync", Label: "In sync with origin/main",
			State: state, Note: note,
		})
	} else {
		signals = append(signals, wscertCertSignal{
			ID: "git_sync", Label: "In sync with origin/main",
			State: "unknown", Note: "no remote tracking available",
		})
	}

	return wscertCertDimension{
		ID:      "source",
		Label:   wscertDimLabels["source"],
		Score:   wscertDimensionScore(signals),
		Signals: signals,
	}
}

func wscertCheckFormat(dir string, pkg wscertParsedPkg) wscertCertDimension {
	var signals []wscertCertSignal

	f := wscertLangFactsOf(dir)
	configured, formatterName := wscertDetectFormatter(pkg, f)
	if configured == "missing" {
		if kotlin := wscertKotlinFormatter(dir); kotlin != "" {
			configured = "ok"
			formatterName = kotlin
		}
	}
	note := formatterName
	if configured != "ok" {
		note = "no formatter found"
	}
	signals = append(signals, wscertCertSignal{
		ID: "format_configured", Label: "Formatter configured",
		State: configured, Note: note,
	})

	signals = append(signals, wscertSentinelRunSignal(
		"format_clean", "Last format check",
		filepath.Join(dir, ".last-format-result"),
	))

	return wscertCertDimension{
		ID:      "format",
		Label:   wscertDimLabels["format"],
		Score:   wscertDimensionScore(signals),
		Signals: signals,
	}
}

type wscertLangFacts struct {
	mix, cargo, swift, pyproject, ruffConfig, biome, goMod bool
}

func wscertLangFactsOf(dir string) wscertLangFacts {
	var f wscertLangFacts
	f.mix = wscertFileExists(filepath.Join(dir, "mix.exs"))
	f.cargo = wscertFileExists(filepath.Join(dir, "Cargo.toml"))
	f.swift = wscertFileExists(filepath.Join(dir, "Package.swift"))
	f.pyproject = wscertFileExists(filepath.Join(dir, "pyproject.toml"))
	f.ruffConfig = wscertFileExists(filepath.Join(dir, "ruff.toml")) || wscertFileExists(filepath.Join(dir, ".ruff.toml"))
	f.biome = wscertFileExists(filepath.Join(dir, "biome.json")) || wscertFileExists(filepath.Join(dir, "biome.jsonc"))
	f.goMod = wscertFindGoModule(dir) != ""
	return f
}

func wscertDetectFormatter(pkg wscertParsedPkg, f wscertLangFacts) (string, string) {
	if pkg.hasAnyScript("format", "fmt", "fix", "gov:fix") {
		if pkg.hasScript("fmt") {
			return "ok", "fmt"
		}
		return "ok", "gts/prettier"
	}
	for _, r := range [...]struct {
		found bool
		name  string
	}{
		{f.mix, "mix format"},
		{f.cargo, "cargo fmt"},
		{f.pyproject || f.ruffConfig, "ruff format"},
		{f.biome, "biome"},
		{f.swift, "swift-format"},
		{f.goMod, "gofmt"},
	} {
		if r.found {
			return "ok", r.name
		}
	}
	if pkg.hasDevDep("prettier") || pkg.hasDevDep("gts") {
		if pkg.hasDevDep("gts") {
			return "ok", "gts"
		}
		return "ok", "prettier"
	}
	return "missing", "none"
}

func wscertCheckLint(dir string, pkg wscertParsedPkg) wscertCertDimension {
	var signals []wscertCertSignal

	f := wscertLangFactsOf(dir)
	configured, linterName := wscertDetectLinter(dir, pkg, f)
	note := linterName
	if configured != "ok" {
		note = "no linter found"
	}
	signals = append(signals, wscertCertSignal{
		ID: "lint_configured", Label: "Linter configured",
		State: configured, Note: note,
	})

	signals = append(signals, wscertSentinelRunSignal(
		"lint_clean", "Last lint run",
		filepath.Join(dir, ".last-lint-result"),
	))

	return wscertCertDimension{
		ID:      "lint",
		Label:   wscertDimLabels["lint"],
		Score:   wscertDimensionScore(signals),
		Signals: signals,
	}
}

func wscertDetectLinter(dir string, pkg wscertParsedPkg, f wscertLangFacts) (string, string) {
	if pkg.hasAnyScript("lint", "gov:lint") {
		return "ok", wscertScriptLinterName(pkg)
	}
	for _, r := range [...]struct {
		found bool
		name  string
	}{
		{f.mix, "credo"},
		{f.cargo, "clippy"},
		{f.pyproject || f.ruffConfig, "ruff"},
		{f.biome, "biome"},
	} {
		if r.found {
			return "ok", r.name
		}
	}
	if f.swift {
		return "ok", wscertSwiftLinterName(dir)
	}
	if f.goMod {
		return "ok", "go vet"
	}
	if pkg.hasDevDep("eslint") || pkg.hasDevDep("gts") {
		return "ok", wscertDevDepLinterName(pkg)
	}
	return "missing", "none"
}

func wscertScriptLinterName(pkg wscertParsedPkg) string {
	if pkg.hasScript("gov:lint") {
		return "gts"
	}
	return "eslint"
}

func wscertDevDepLinterName(pkg wscertParsedPkg) string {
	if pkg.hasDevDep("gts") {
		return "gts"
	}
	return "eslint"
}

func wscertSwiftLinterName(dir string) string {
	if wscertFileExists(filepath.Join(dir, ".swiftlint.yml")) {
		return "swiftlint"
	}
	return "swift-format"
}

func wscertSolutionHasCSharp(path string) bool {
	_, _ = fpStat(path)
	f, err := os.Open(path) // fp-ok: fpStat above records the stamp
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 256*1024)
	n, _ := io.ReadFull(f, buf)
	return strings.Contains(strings.ToLower(string(buf[:n])), ".csproj")
}

func wscertHasCSharpProject(dir string) bool {
	entries, err := fpReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := strings.ToLower(e.Name())
		if strings.HasSuffix(n, ".csproj") {
			return true
		}
		if strings.HasSuffix(n, ".sln") && wscertSolutionHasCSharp(filepath.Join(dir, e.Name())) {
			return true
		}
	}
	return false
}

func wscertCheckTypes(dir string, pkg wscertParsedPkg) wscertCertDimension {
	var signals []wscertCertSignal

	f := wscertTypesFactsOf(dir)
	configured, kind := wscertDetectTypes(dir, pkg, f)

	note := kind
	if configured == "missing" {
		note = "no type checker"
	}
	signals = append(signals, wscertCertSignal{
		ID: "types_configured", Label: "Type checker configured",
		State: configured, Note: note,
	})

	signals = append(signals, wscertSentinelRunSignal(
		"types_clean", "Last typecheck",
		filepath.Join(dir, ".last-typecheck-result"),
	))

	return wscertCertDimension{
		ID:      "types",
		Label:   wscertDimLabels["types"],
		Score:   wscertDimensionScore(signals),
		Signals: signals,
	}
}

type wscertTypesFacts struct {
	tsConfig, jsConfig, mix, cargo, swift, pyproject bool
	mypyConfig, pyrightConfig, biome, goMod, csharp  bool
}

func wscertTypesFactsOf(dir string) wscertTypesFacts {
	var f wscertTypesFacts
	f.tsConfig = wscertFileExists(filepath.Join(dir, "tsconfig.json"))
	f.jsConfig = wscertFileExists(filepath.Join(dir, "jsconfig.json"))
	f.mix = wscertFileExists(filepath.Join(dir, "mix.exs"))
	f.cargo = wscertFileExists(filepath.Join(dir, "Cargo.toml"))
	f.swift = wscertFileExists(filepath.Join(dir, "Package.swift"))
	f.pyproject = wscertFileExists(filepath.Join(dir, "pyproject.toml"))
	f.mypyConfig = wscertFileExists(filepath.Join(dir, "mypy.ini")) || wscertFileExists(filepath.Join(dir, ".mypy.ini"))
	f.pyrightConfig = wscertFileExists(filepath.Join(dir, "pyrightconfig.json")) || wscertFileExists(filepath.Join(dir, "pyrightconfig.toml"))
	f.biome = wscertFileExists(filepath.Join(dir, "biome.json")) || wscertFileExists(filepath.Join(dir, "biome.jsonc"))
	f.goMod = wscertFindGoModule(dir) != ""
	f.csharp = wscertHasCSharpProject(dir)
	return f
}

func wscertDetectTypes(dir string, pkg wscertParsedPkg, f wscertTypesFacts) (string, string) {
	if pkg.hasScript("typecheck") || f.tsConfig {
		return "ok", "tsc"
	}
	if f.jsConfig {
		return "ok", "jsconfig.json (TS-checked JS)"
	}
	if f.mix {
		return "ok", wscertMixTypesKind(dir)
	}
	for _, r := range [...]struct {
		found bool
		name  string
	}{
		{f.cargo, "cargo check"},
		{f.swift, "swift build"},
		{f.goMod, "go build / go vet"},
		{f.csharp, "dotnet build (C# is statically typed)"},
	} {
		if r.found {
			return "ok", r.name
		}
	}
	return wscertDetectTypesPython(f)
}

func wscertDetectTypesPython(f wscertTypesFacts) (string, string) {
	if f.mypyConfig || f.pyrightConfig {
		if f.pyrightConfig {
			return "ok", "pyright"
		}
		return "ok", "mypy"
	}
	if f.pyproject {
		return "warn", "pyproject (mypy/pyright absent)"
	}
	if f.biome {
		return "warn", "biome (no static type system)"
	}
	return "missing", "none"
}

func wscertMixTypesKind(dir string) string {
	hasDialyxir := false
	if raw, err := fpReadFile(filepath.Join(dir, "mix.exs")); err == nil {
		hasDialyxir = strings.Contains(string(raw), "dialyxir")
	}
	if hasDialyxir {
		return "dialyxir"
	}
	return "mix compile"
}

func wscertCheckTests(dir string, pkg wscertParsedPkg, testKinds json.RawMessage) wscertCertDimension {
	var signals []wscertCertSignal

	if runner := wscertTestRunnerName(dir, pkg); runner != "" {
		signals = append(signals, wscertCertSignal{
			ID: "tests_configured", Label: "Tests configured",
			State: "ok", Note: runner,
		})
	} else {
		signals = append(signals, wscertCertSignal{
			ID: "tests_configured", Label: "Tests configured",
			State: "missing", Note: "no test script",
		})
	}

	taxonomyState, detectedCount := wscertTaxonomyState(testKinds)
	signals = append(signals, wscertCertSignal{
		ID: "tests_taxonomy", Label: "Test taxonomy coverage",
		State: taxonomyState,
		Note:  fmt.Sprintf("%d / %d kinds detected", detectedCount, len(wsprojKindSpecs)),
	})

	signals = append(signals, wscertSentinelRunSignal(
		"tests_clean", "Last test run",
		filepath.Join(dir, ".last-test-result"),
	))

	if sig, ok := wscertCoverageFloorSignal(dir); ok {
		signals = append(signals, sig)
	}

	return wscertCertDimension{
		ID:      "tests",
		Label:   wscertDimLabels["tests"],
		Score:   wscertDimensionScore(signals),
		Signals: signals,
	}
}

func wscertTestRunnerName(dir string, pkg wscertParsedPkg) string {
	has := func(name string) bool { return wscertFileExists(filepath.Join(dir, name)) }
	hasTestDir := has("test") || has("tests")
	rows := []struct {
		found bool
		name  string
	}{
		{pkg.hasScript("test"), "package.json test script"},
		{has("mix.exs") && hasTestDir, "mix test"},
		{has("Cargo.toml") && hasTestDir, "cargo test"},
		{(has("pyproject.toml") || has("pytest.ini") || has("setup.py")) && hasTestDir, "pytest"},
		{has("Package.swift") && has("Tests"), "swift test"},
		{wscertHasGoTests(dir), "go test"},
	}
	for _, r := range rows {
		if r.found {
			return r.name
		}
	}
	return ""
}

func wscertTaxonomyState(testKinds json.RawMessage) (string, int) {
	count := 0
	var kinds map[string]bool
	if len(testKinds) > 0 && json.Unmarshal(testKinds, &kinds) == nil {
		for _, v := range kinds {
			if v {
				count++
			}
		}
	}
	switch {
	case count >= 6:
		return "ok", count
	case count >= 3:
		return "warn", count
	case count >= 1:
		return "missing", count
	}
	return "fail", count
}

const wscertCoverageTotalFloor = 90.0

var wscertCoverageFloors = map[string]float64{
	"lines": 90, "statements": 90, "functions": 90, "branches": 80,
}

var (
	wscertCoverageKeyRe = lazyRe(
		`(?i)\b(lines?|statements?|stmts?|functions?|funcs?|branch(?:es)?)"?\s*[:=]\s*([0-9]+(?:\.[0-9]+)?)\s*%?`)
	wscertCoverageBareRe = lazyRe(`^([0-9]+(?:\.[0-9]+)?)\s*%?$`)
)

func wscertCoverageKeyName(raw string) string {
	k := strings.ToLower(raw)
	switch {
	case strings.HasPrefix(k, "line"):
		return "lines"
	case strings.HasPrefix(k, "st"):
		return "statements"
	case strings.HasPrefix(k, "f"):
		return "functions"
	}
	return "branches"
}

func wscertCoverageNum(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func wscertGradeCoverageFloor(text string, fresh bool, ageText string) (string, string) {
	body := strings.TrimSpace(text)
	order, keyed := wscertCoverageParseKeyed(body)
	var below []string
	var met string
	switch bare := wscertCoverageBareRe().FindStringSubmatch(body); {
	case len(keyed) >= 2:
		below, met = wscertCoverageGradeKeyed(order, keyed)
	case len(keyed) == 1:
		below, met = wscertCoverageGradeTotal(keyed[order[0]])
	case bare != nil:
		total, _ := strconv.ParseFloat(bare[1], 64)
		below, met = wscertCoverageGradeTotal(total)
	default:
		return "warn", "no coverage numbers in sentinel — floor is 90% lines, statements and functions, 80% branches"
	}
	if len(below) > 0 {
		return "warn", "coverage below floor: " + strings.Join(below, ", ")
	}
	if !fresh {
		return "warn", fmt.Sprintf("coverage meets floor: %s (stale, %s)", met, ageText)
	}
	return "ok", "coverage meets floor: " + met
}

func wscertCoverageParseKeyed(body string) ([]string, map[string]float64) {
	var order []string
	keyed := map[string]float64{}
	for _, m := range wscertCoverageKeyRe().FindAllStringSubmatch(body, -1) {
		k := wscertCoverageKeyName(m[1])
		v, _ := strconv.ParseFloat(m[2], 64)
		if _, seen := keyed[k]; !seen {
			order = append(order, k)
		}
		keyed[k] = v
	}
	return order, keyed
}

func wscertCoverageGradeKeyed(order []string, keyed map[string]float64) ([]string, string) {
	var below []string
	parts := make([]string, 0, len(order))
	for _, k := range order {
		v := keyed[k]
		floor := wscertCoverageFloors[k]
		if v < floor {
			below = append(below, fmt.Sprintf("%s %s%% < %s%%", k, wscertCoverageNum(v), wscertCoverageNum(floor)))
		}
		parts = append(parts, fmt.Sprintf("%s %s%%", k, wscertCoverageNum(v)))
	}
	return below, strings.Join(parts, ", ")
}

func wscertCoverageGradeTotal(total float64) ([]string, string) {
	var below []string
	if total < wscertCoverageTotalFloor {
		below = []string{fmt.Sprintf("total %s%% < %s%%", wscertCoverageNum(total), wscertCoverageNum(wscertCoverageTotalFloor))}
	}
	return below, fmt.Sprintf("total %s%%", wscertCoverageNum(total))
}

func wscertCoverageFloorSignal(dir string) (wscertCertSignal, bool) {
	path := filepath.Join(dir, ".last-coverage-result")
	sentinel := wscertReadSentinel(path)
	if sentinel.ok == nil && !sentinel.na {
		return wscertCertSignal{}, false
	}
	const id, label = "tests_coverage", "Test coverage floor"
	if sentinel.na {
		return wscertNASignal(id, label, sentinel), true
	}
	data, _ := fpReadFile(path)
	state, note := wscertGradeCoverageFloor(string(data), wscertIsFresh(sentinel.freshAt), wscertAgeNote(sentinel.freshAt))
	return wscertCertSignal{ID: id, Label: label, State: state, Note: note}, true
}

func wscertAuditSignal(s wscertSentinel) wscertCertSignal {
	const id, label = "security_audit", "Dependency audit"
	switch {
	case s.ok == nil:
		return wscertCertSignal{
			ID: id, Label: label,
			State: "unknown", Note: "never run — produce .last-audit-result via the sweep audit (bun: `bash ../shared/agent-config/scripts/cert-audit-bun.sh`; pnpm: `pnpm audit --audit-level=high --prod`)",
		}
	case s.na:
		return wscertNASignal(id, label, s)
	case s.errored:
		return wscertNotProvenSignal(id, label, s)
	case *s.ok:
		state := "ok"
		if !wscertIsFresh(s.freshAt) {
			state = "warn"
		}
		return wscertCertSignal{
			ID: id, Label: label,
			State: state, Note: fmt.Sprintf("last clean %s", wscertAgeNote(s.freshAt)),
		}
	case s.skip:
		why := s.skipWhy
		if why == "" {
			why = "no reason recorded"
		}
		return wscertCertSignal{ID: id, Label: label, State: "fail", Note: "audit skipped: " + why}
	}
	return wscertCertSignal{
		ID: id, Label: label,
		State: "fail", Note: fmt.Sprintf("vulnerabilities found %s", wscertAgeNote(s.freshAt)),
	}
}

func wscertCheckSecurity(dir string, pkg wscertParsedPkg) wscertCertDimension {
	var signals []wscertCertSignal

	signals = append(signals, wscertPkgManagerSignal(dir))

	signals = append(signals, wscertEnvSignal(dir))

	signals = append(signals, wscertAuditSignal(wscertReadSentinel(filepath.Join(dir, ".last-audit-result"))))

	signals = append(signals, wscertSecretsSignal(dir))

	signals = append(signals, wscertFrameworkSignals(dir)...)

	return wscertCertDimension{
		ID:      "security",
		Label:   wscertDimLabels["security"],
		Score:   wscertDimensionScore(signals),
		Signals: signals,
	}
}

func wscertPkgManagerSignal(dir string) wscertCertSignal {
	hasNpmLock := wscertFileExists(filepath.Join(dir, "package-lock.json"))
	if hasNpmLock {
		return wscertCertSignal{
			ID: "security_pkg_manager", Label: "Package manager policy",
			State: "fail", Note: "package-lock.json present — npm is banned in this monorepo",
		}
	}
	return wscertCertSignal{
		ID: "security_pkg_manager", Label: "Package manager policy",
		State: "ok", Note: "no banned package-lock.json",
	}
}

func wscertEnvSignal(dir string) wscertCertSignal {
	envPath := filepath.Join(dir, ".env")
	if !wscertFileExists(envPath) {
		return wscertCertSignal{
			ID: "security_no_env", Label: ".env not tracked",
			State: "ok", Note: "no .env present",
		}
	}
	out := wscertRunGit(dir, "check-ignore", ".env")
	giIgnored := len(out) > 0
	if giIgnored {
		return wscertCertSignal{
			ID: "security_no_env", Label: ".env not tracked",
			State: "ok", Note: ".env is gitignored",
		}
	}
	return wscertCertSignal{
		ID: "security_no_env", Label: ".env not tracked",
		State: "fail", Note: ".env exists and is NOT gitignored",
	}
}

func wscertSecretsSignal(dir string) wscertCertSignal {
	leakState := "ok"
	leakNote := "no obvious secret in package.json"
	if raw, err := fpReadFile(filepath.Join(dir, "package.json")); err == nil {
		secretRe := regexp.MustCompile(`(?i)(api[_-]?key|secret|token|password)\s*[:=]\s*["'][A-Za-z0-9_-]{16,}`)
		if secretRe.Match(raw) {
			leakState = "fail"
			leakNote = "package.json contains string that looks like a secret"
		}
	}
	return wscertCertSignal{
		ID: "security_secrets", Label: "No hardcoded secrets",
		State: leakState, Note: leakNote,
	}
}

func wscertFrameworkSignals(dir string) []wscertCertSignal {
	secTomlPath := filepath.Join(dir, ".security.toml")
	hasToml := wscertFileExists(secTomlPath)

	if !hasToml {
		return wscertFrameworkMissingSignals()
	}
	rawToml, readErr := fpReadFile(secTomlPath)
	if readErr != nil {
		return wscertFrameworkParseFailSignals()
	}
	return wscertFrameworkParsedSignals(wscertParseSecurityToml(string(rawToml)))
}

func wscertFrameworkMissingSignals() []wscertCertSignal {
	missingPairs := [][2]string{
		{"security_framework_manifest", "Security framework manifest"},
		{"security_owasp_web", "OWASP Web Top 10"},
		{"security_owasp_llm", "OWASP LLM Top 10"},
		{"security_mitre_attack", "MITRE ATT&CK"},
		{"security_mitre_d3fend", "MITRE D3FEND"},
		{"security_cis_v8", "CIS Controls v8.1"},
		{"security_nist_800_53", "NIST 800-53 Rev.5"},
		{"security_framework_review", "Framework review freshness"},
	}
	signals := make([]wscertCertSignal, 0, len(missingPairs))
	for _, pair := range missingPairs {
		signals = append(signals, wscertCertSignal{
			ID: pair[0], Label: pair[1],
			State: "missing", Note: wscertSchemaNoteStr,
		})
	}
	return signals
}

func wscertFrameworkParseFailSignals() []wscertCertSignal {
	signals := []wscertCertSignal{{
		ID: "security_framework_manifest", Label: "Security framework manifest",
		State: "fail", Note: ".security.toml present but failed to parse",
	}}
	failPairs := [][2]string{
		{"security_owasp_web", "OWASP Web Top 10"},
		{"security_owasp_llm", "OWASP LLM Top 10"},
		{"security_mitre_attack", "MITRE ATT&CK"},
		{"security_mitre_d3fend", "MITRE D3FEND"},
		{"security_cis_v8", "CIS Controls v8.1"},
		{"security_nist_800_53", "NIST 800-53 Rev.5"},
		{"security_framework_review", "Framework review freshness"},
	}
	for _, pair := range failPairs {
		signals = append(signals, wscertCertSignal{
			ID: pair[0], Label: pair[1],
			State: "fail", Note: ".security.toml parse failed — fix syntax errors",
		})
	}
	return signals
}

func wscertFrameworkParsedSignals(parsed wscertParsedToml) []wscertCertSignal {
	signals := []wscertCertSignal{{
		ID: "security_framework_manifest", Label: "Security framework manifest",
		State: "ok", Note: ".security.toml present and valid",
	}}

	metaSection := parsed["meta"]
	var surfaces []string
	if sv, ok := metaSection["surfaces"]; ok {
		if sarr, ok := sv.([]string); ok {
			surfaces = sarr
		}
	}
	surfaceSet := map[string]bool{}
	for _, s := range surfaces {
		surfaceSet[s] = true
	}

	critical := wscertMetaCritical(metaSection)
	surfacesProblem := ""
	if critical {
		surfacesProblem = wscertSurfacesProblem(surfaces)
	}

	webInScope := false
	for _, s := range surfaces {
		if wscertWebSurfaces[s] {
			webInScope = true
			break
		}
	}
	webCoverage := wscertControlCoverage(parsed["owasp_web_2021"], wscertOWASPWebControls)
	if surfacesProblem != "" {
		signals = append(signals, wscertSurfacesFailSignal("security_owasp_web", "OWASP Web Top 10", surfacesProblem))
	} else {
		signals = append(signals, wscertCoverageSignal("security_owasp_web", "OWASP Web Top 10", webCoverage, webInScope, critical))
	}

	llmInScope := surfaceSet["LLM"]
	llmCoverage := wscertControlCoverage(parsed["owasp_llm_2025"], wscertOWASPLLMControls)
	if surfacesProblem != "" {
		signals = append(signals, wscertSurfacesFailSignal("security_owasp_llm", "OWASP LLM Top 10", surfacesProblem))
	} else {
		signals = append(signals, wscertCoverageSignal("security_owasp_llm", "OWASP LLM Top 10", llmCoverage, llmInScope, critical))
	}

	attackCoverage := wscertControlCoverage(parsed["mitre_attack"], wscertMITREAttackControls)
	signals = append(signals, wscertCoverageSignal("security_mitre_attack", "MITRE ATT&CK", attackCoverage, true, false))

	d3fendCoverage := wscertControlCoverage(parsed["mitre_d3fend"], wscertMITRED3FENDControls)
	signals = append(signals, wscertCoverageSignal("security_mitre_d3fend", "MITRE D3FEND", d3fendCoverage, true, false))

	cisV8Section := parsed["cis_controls_v8"]
	cisV8Coverage := wscertControlCoverage(cisV8Section, wscertCISV8Controls)
	signals = append(signals, wscertCoverageSignal("security_cis_v8", "CIS Controls v8.1", cisV8Coverage, cisV8Section != nil, false))

	nistSection := parsed["nist_800_53_r5"]
	nistCoverage := wscertControlCoverage(nistSection, wscertNIST80053R5Controls)
	signals = append(signals, wscertCoverageSignal("security_nist_800_53", "NIST 800-53 Rev.5", nistCoverage, nistSection != nil, false))

	return append(signals, wscertReviewSignal(metaSection))
}

func wscertReviewSignal(metaSection wscertTomlSection) wscertCertSignal {
	lastReviewStr := ""
	if v, ok := metaSection["last_review"]; ok {
		if s, ok := v.(string); ok {
			lastReviewStr = s
		}
	}
	reviewState := "fail"
	reviewNote := "last_review missing or unparseable — update .security.toml"
	if lastReviewStr != "" {
		if reviewMs, err := wscertParseDate(lastReviewStr); err == nil {
			reviewState, reviewNote = wscertReviewAgeGrade(reviewMs)
		}
	}
	return wscertCertSignal{
		ID: "security_framework_review", Label: "Framework review freshness",
		State: reviewState, Note: reviewNote,
	}
}

func wscertReviewAgeGrade(reviewMs int64) (string, string) {
	ageMs := time.Now().UnixMilli() - reviewMs
	if ageMs <= wscertReviewStaleWarnMs.Milliseconds() {
		return "ok", fmt.Sprintf("last review %s (within 180d)", wscertAgeNote(reviewMs))
	}
	if ageMs <= wscertReviewStaleFailMs.Milliseconds() {
		return "warn", fmt.Sprintf("last review %s — stale (>180d, <365d)", wscertAgeNote(reviewMs))
	}
	return "fail", fmt.Sprintf("last review %s — expired (>365d)", wscertAgeNote(reviewMs))
}

func wscertParseDate(s string) (int64, error) {
	formats := []string{
		"2006-01-02",
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02T15:04:05Z",
		time.RFC3339,
	}
	for _, f := range formats {
		if t, err := time.Parse(f, s); err == nil {
			return t.UnixMilli(), nil
		}
	}
	return 0, fmt.Errorf("unparseable date: %q", s)
}

func wscertBuildSentinelVerdict(s wscertSentinel) (string, string) {
	const id, label = "build_fresh", "Build artifact fresh"
	var sig wscertCertSignal
	switch {
	case s.na:
		sig = wscertNASignal(id, label, s)
	case s.errored:
		sig = wscertNotProvenSignal(id, label, s)
	case *s.ok:
		sig.State = "warn"
		if wscertIsFresh(s.freshAt) {
			sig.State = "ok"
		}
		sig.Note = fmt.Sprintf("last build sentinel ok (%s)", wscertAgeNote(s.freshAt))
	default:
		sig.State = "fail"
		sig.Note = fmt.Sprintf("last build sentinel failed (%s)", wscertAgeNote(s.freshAt))
	}
	return sig.State, sig.Note
}

func wscertCheckBuild(dir string, pkg wscertParsedPkg) wscertCertDimension {
	var signals []wscertCertSignal

	f := wscertBuildFactsOf(dir, pkg)

	configuredState, configuredNote := wscertDetectBuildConfig(dir, pkg, f)
	configuredState, configuredNote, buildDeclaredNA := wscertBuildDeclaredNA(dir, configuredState, configuredNote)
	signals = append(signals, wscertCertSignal{
		ID: "build_configured", Label: "Build configured",
		State: configuredState, Note: configuredNote,
	})

	mostRecent := wscertNewestBuildArtifact(dir)

	buildState, buildNote := wscertBuildFreshness(dir, configuredState, configuredNote, f.workerBuildConfigured, buildDeclaredNA, mostRecent)

	signals = append(signals, wscertCertSignal{
		ID: "build_fresh", Label: "Build artifact fresh",
		State: buildState, Note: buildNote,
	})

	return wscertCertDimension{
		ID:      "build",
		Label:   wscertDimLabels["build"],
		Score:   wscertDimensionScore(signals),
		Signals: signals,
	}
}

func wscertBuildDeclaredNA(dir, configuredState, configuredNote string) (string, string, bool) {
	if configuredState != "missing" {
		return configuredState, configuredNote, false
	}
	if na, ok := wscertDeclaredNA(dir, "build_configured", "Build configured"); ok {
		return na.State, na.Note, true
	}
	return configuredState, configuredNote, false
}

type wscertBuildFacts struct {
	hasBuildScript        bool
	workerBuildConfigured bool
	mix, cargo, swift     bool
	pyproject, setupPy    bool
}

func wscertBuildFactsOf(dir string, pkg wscertParsedPkg) wscertBuildFacts {
	var f wscertBuildFacts
	hasWrangler := wscertFileExists(filepath.Join(dir, "wrangler.toml"))
	f.hasBuildScript = pkg.hasScript("build") || pkg.hasScriptSuffix(":build")
	hasDeployScript := pkg.hasScript("deploy")
	f.workerBuildConfigured = hasWrangler && hasDeployScript
	f.mix = wscertFileExists(filepath.Join(dir, "mix.exs"))
	f.cargo = wscertFileExists(filepath.Join(dir, "Cargo.toml"))
	f.swift = wscertFileExists(filepath.Join(dir, "Package.swift"))
	f.pyproject = wscertFileExists(filepath.Join(dir, "pyproject.toml"))
	f.setupPy = wscertFileExists(filepath.Join(dir, "setup.py"))
	return f
}

func wscertDetectBuildConfig(dir string, pkg wscertParsedPkg, f wscertBuildFacts) (string, string) {
	for _, r := range [...]struct {
		found bool
		note  string
	}{
		{f.hasBuildScript, "build script present"},
		{f.workerBuildConfigured, "cloudflare worker — bundled at deploy time"},
		{f.mix, "mix release / mix compile"},
		{f.cargo, "cargo build"},
		{f.swift, "swift build"},
	} {
		if r.found {
			return "ok", r.note
		}
	}
	if wscertFindGoModule(dir) != "" {
		return "ok", "go build"
	}
	if f.pyproject || f.setupPy {
		return "ok", "python — run from source"
	}
	if pkg.hasAnyScript("start", "dev", "serve") {
		return "ok", "runs from source (start/dev script present)"
	}
	return "missing", "no build script"
}

func wscertNewestBuildArtifact(dir string) int64 {
	artifacts := []string{
		filepath.Join(dir, "dist", "index.js"),
		filepath.Join(dir, "dist", "worker.js"),
		filepath.Join(dir, "dist", "tenant.js"),
		filepath.Join(dir, "dist", "extension.js"),
		filepath.Join(dir, "dist", "daemon.js"),
		filepath.Join(dir, "dist", "assets"),
		filepath.Join(dir, "public", "assets", "app.js"),
		filepath.Join(dir, "build"),
		filepath.Join(dir, "_build"),
		filepath.Join(dir, "_build", "prod"),
		filepath.Join(dir, "_build", "dev"),
		filepath.Join(dir, "target", "release"),
		filepath.Join(dir, "target", "debug"),
		filepath.Join(dir, ".build", "release"),
		filepath.Join(dir, ".build", "debug"),
		filepath.Join(dir, ".build"),
		filepath.Join(dir, "dist-local"),
		filepath.Join(dir, "binaries", "workspace", "app.js"),
		filepath.Join(dir, "binaries", "workspace", "index.html"),
		filepath.Join(dir, "binaries", "public", "assets", "app.js"),
		filepath.Join(dir, "burrito_out"),
		filepath.Join(dir, "out", "extension.js"),
		filepath.Join(dir, "vscode", "out", "extension.js"),
		filepath.Join(dir, "vscode", "webview-dist", "app.js"),
	}

	mostRecent := int64(-1)
	for _, a := range artifacts {
		if !wscertFileExists(a) {
			continue
		}
		m := wscertMtimeOf(a)
		if m >= 0 && (mostRecent < 0 || m > mostRecent) {
			mostRecent = m
		}
	}
	return mostRecent
}

func wscertBuildFreshness(dir, configuredState, configuredNote string, workerBuildConfigured, buildDeclaredNA bool, mostRecent int64) (string, string) {
	buildSentinel := wscertReadSentinel(filepath.Join(dir, ".last-build-result"))

	sentinelDecides := (buildSentinel.na || buildSentinel.ok != nil) &&
		buildSentinel.freshAt >= 0 &&
		(mostRecent < 0 || buildSentinel.freshAt >= mostRecent)

	switch {
	case sentinelDecides:
		return wscertBuildSentinelVerdict(buildSentinel)
	case mostRecent >= 0:
		return wscertFreshOrWarn(mostRecent), fmt.Sprintf("last built %s", wscertAgeNote(mostRecent))
	case buildDeclaredNA:
		return "ok", configuredNote
	case workerBuildConfigured:
		return wscertWorkerBuildFreshness(dir)
	}
	return wscertBuildFromSource(configuredState, configuredNote)
}

func wscertFreshOrWarn(mtimeMs int64) string {
	if wscertIsFresh(mtimeMs) {
		return "ok"
	}
	return "warn"
}

func wscertWorkerBuildFreshness(dir string) (string, string) {
	deploySentinel := wscertReadSentinel(filepath.Join(dir, ".last-deploy-result"))
	if deploySentinel.ok != nil && *deploySentinel.ok {
		return wscertFreshOrWarn(deploySentinel.freshAt),
			fmt.Sprintf("worker — bundled at last deploy (%s)", wscertAgeNote(deploySentinel.freshAt))
	}
	return "ok", "worker — no separate build step required"
}

func wscertBuildFromSource(configuredState, configuredNote string) (string, string) {
	if configuredState == "ok" && strings.HasPrefix(configuredNote, "runs from") {
		return "ok", "runs from source — no artifact to age"
	}
	if configuredState == "ok" && strings.HasPrefix(configuredNote, "python") {
		return "ok", "python — runs from source"
	}
	return "missing", "no build artifact found"
}

func wscertDeployRecentSignal(s wscertSentinel) wscertCertSignal {
	const id, label = "deploy_recent", "Last deploy"
	switch {
	case s.ok == nil:
		return wscertCertSignal{
			ID: id, Label: label,
			State: "unknown", Note: "never recorded — write .last-deploy-result on deploy",
		}
	case s.errored:
		return wscertNotProvenSignal(id, label, s)
	case *s.ok:
		state := "ok"
		if !wscertIsFresh(s.freshAt) {
			state = "warn"
		}
		return wscertCertSignal{
			ID: id, Label: label,
			State: state, Note: fmt.Sprintf("last deployed %s", wscertAgeNote(s.freshAt)),
		}
	}
	return wscertCertSignal{
		ID: id, Label: label,
		State: "fail", Note: fmt.Sprintf("last deploy failed %s", wscertAgeNote(s.freshAt)),
	}
}

func wscertCheckDeploy(dir string) wscertCertDimension {
	var signals []wscertCertSignal

	signals = append(signals, wscertDeployGateSignal(dir))

	signals = append(signals, wscertDeployRecentSignal(wscertReadSentinel(filepath.Join(dir, ".last-deploy-result"))))

	return wscertCertDimension{
		ID:      "deploy",
		Label:   wscertDimLabels["deploy"],
		Score:   wscertDimensionScore(signals),
		Signals: signals,
	}
}

func wscertDeployGateSignal(dir string) wscertCertSignal {
	isWorker := wscertFileExists(filepath.Join(dir, "wrangler.toml"))
	if !isWorker {
		return wscertCertSignal{
			ID: "deploy_gate", Label: "Deploy gate",
			State: "ok", Note: "not a deployable worker — gate not required",
		}
	}
	gate := filepath.Join(dir, "..", "shared/agent-config/scripts/deploy-guarded.sh")
	if !wscertFileExists(gate) {
		return wscertCertSignal{
			ID: "deploy_gate", Label: "Deploy gate",
			State: "unknown", Note: "deploy-guarded.sh not found",
		}
	}
	exitCode, spawnErr := wscertRunDeployGate(dir, gate)
	if spawnErr != nil {
		return wscertCertSignal{
			ID: "deploy_gate", Label: "Deploy gate",
			State: "unknown",
			Note:  fmt.Sprintf("deploy-guarded.sh not runnable here: %s", spawnErr.Error()),
		}
	}
	if exitCode == 0 {
		return wscertCertSignal{
			ID: "deploy_gate", Label: "Deploy gate",
			State: "ok", Note: "origin/main matches working tree",
		}
	}
	return wscertCertSignal{
		ID: "deploy_gate", Label: "Deploy gate",
		State: "fail", Note: "working tree diverges from origin/main",
	}
}

func wscertRunDeployGate(dir, gate string) (int, error) {
	fpNoteGit(dir)
	wscertCountExec(dir)
	var spawnErr error
	var exitCode int
	if err := runDeployGuardedCheck(wscertDeployGateTimeout, dir, gate, nil); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
			if exitCode < 0 {
				spawnErr = err
			}
		} else {
			spawnErr = err
		}
	}
	return exitCode, spawnErr
}

func wscertCheckReliability(dir string) wscertCertDimension {
	var signals []wscertCertSignal

	sloToml := filepath.Join(dir, "docs", "slo.toml")
	sloYaml := filepath.Join(dir, "docs", "slo.yaml")
	if wscertFileExists(sloToml) || wscertFileExists(sloYaml) {
		note := "docs/slo.yaml"
		if wscertFileExists(sloToml) {
			note = "docs/slo.toml"
		}
		signals = append(signals, wscertCertSignal{
			ID: "reliability_slo_defined", Label: "SLOs defined",
			State: "ok", Note: note,
		})
	} else {
		signals = append(signals, wscertCertSignal{
			ID: "reliability_slo_defined", Label: "SLOs defined",
			State: "missing", Note: "create docs/slo.toml — availability / latency / error-rate targets",
		})
	}

	signals = append(signals, wscertPathPresentSignal(
		"reliability_error_budget", "Error-budget policy",
		filepath.Join(dir, "docs", "error-budget.md"),
		"docs/error-budget.md",
		"create docs/error-budget.md — burn-rate → deploy-freeze policy",
	))

	signals = append(signals, wscertFreshOrDeclaredNA(
		dir, "reliability_chaos_fresh", "Chaos test fresh",
		filepath.Join(dir, ".last-test-result-chaos"),
		wscertThirtyDaysMs,
		"run chaos suite and record .last-test-result-chaos",
	))

	signals = append(signals, wscertFreshOrDeclaredNA(
		dir, "reliability_failover_fresh", "Failover test fresh",
		filepath.Join(dir, ".last-test-result-failover"),
		wscertThirtyDaysMs,
		"run failover suite and record .last-test-result-failover",
	))

	signals = append(signals, wscertFreshOrDeclaredNA(
		dir, "reliability_dr_drill_fresh", "DR drill fresh",
		filepath.Join(dir, ".last-dr-drill-result"),
		wscertNinetyDaysMs,
		"run DR drill and record .last-dr-drill-result",
	))

	runbook := wscertReadRunbookFailureModes(filepath.Join(dir, "RUNBOOK.md"))
	if na, declared := wscertDeclaredNA(dir, "reliability_runbook_coverage", "Runbook covers failure modes"); !runbook.present && declared {
		signals = append(signals, na)
	} else if !runbook.present {
		signals = append(signals, wscertCertSignal{
			ID: "reliability_runbook_coverage", Label: "Runbook covers failure modes",
			State: "missing", Note: "no RUNBOOK.md found",
		})
	} else if runbook.count >= wscertFailureModeOKCount {
		signals = append(signals, wscertCertSignal{
			ID: "reliability_runbook_coverage", Label: "Runbook covers failure modes",
			State: "ok", Note: fmt.Sprintf("%d failure modes documented", runbook.count),
		})
	} else if runbook.count >= wscertFailureModeWarnCount {
		signals = append(signals, wscertCertSignal{
			ID: "reliability_runbook_coverage", Label: "Runbook covers failure modes",
			State: "warn",
			Note:  fmt.Sprintf("%d failure modes — target ≥ %d", runbook.count, wscertFailureModeOKCount),
		})
	} else {
		signals = append(signals, wscertCertSignal{
			ID: "reliability_runbook_coverage", Label: "Runbook covers failure modes",
			State: "fail",
			Note:  fmt.Sprintf("%d failure modes — RUNBOOK.md needs ## Failure mode: sections", runbook.count),
		})
	}

	return wscertCertDimension{
		ID:      "reliability",
		Label:   wscertDimLabels["reliability"],
		Score:   wscertDimensionScore(signals),
		Signals: signals,
	}
}

func wscertCheckOperations(dir string) wscertCertDimension {
	var signals []wscertCertSignal

	signals = append(signals, wscertPathPresentSignal(
		"ops_oncall_rotation", "On-call rotation defined",
		filepath.Join(dir, "docs", "oncall.toml"),
		"docs/oncall.toml",
		"create docs/oncall.toml — rotation members + escalation tiers",
	))

	signals = append(signals, wscertPathPresentSignal(
		"ops_paging_policy", "Paging policy",
		filepath.Join(dir, "docs", "paging-policy.md"),
		"docs/paging-policy.md",
		"create docs/paging-policy.md — severity matrix + when-to-page",
	))

	signals = append(signals, wscertPathPresentSignal(
		"ops_postmortem_template", "Postmortem template",
		filepath.Join(dir, "docs", "postmortems", "_template.md"),
		"docs/postmortems/_template.md",
		"create docs/postmortems/_template.md — blameless postmortem skeleton",
	))

	practiceState, practiceNote := wscertPostmortemPractice(filepath.Join(dir, "docs", "postmortems"))
	signals = append(signals, wscertCertSignal{
		ID: "ops_postmortem_practice", Label: "Postmortem practice",
		State: practiceState, Note: practiceNote,
	})

	signals = append(signals, wscertPathPresentSignal(
		"ops_status_page_components", "Status-page components declared",
		filepath.Join(dir, "docs", "status.toml"),
		"docs/status.toml",
		"create docs/status.toml — declare the status page components",
	))

	return wscertCertDimension{
		ID:      "operations",
		Label:   wscertDimLabels["operations"],
		Score:   wscertDimensionScore(signals),
		Signals: signals,
	}
}

func wscertPostmortemPractice(postmortemsDir string) (string, string) {
	if !wscertFileExists(postmortemsDir) {
		return "missing", "no postmortems directory"
	}
	entries, err := fpReadDir(postmortemsDir)
	if err != nil {
		return "missing", "postmortems directory unreadable"
	}
	var dated []string
	var zeroMarker string
	datedRe := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}-`)
	for _, e := range entries {
		name := e.Name()
		if datedRe.MatchString(name) && strings.HasSuffix(name, ".md") {
			dated = append(dated, name)
		}
		if strings.HasPrefix(name, "_zero-incidents-") {
			zeroMarker = name
		}
	}
	if len(dated) > 0 {
		return "ok", fmt.Sprintf("%d dated postmortem(s)", len(dated))
	}
	if zeroMarker != "" {
		return "ok", fmt.Sprintf("zero-incidents marker present (%s)", zeroMarker)
	}
	return "warn", "no dated postmortems — add NNNN-NN-NN-*.md or _zero-incidents-<q>.md"
}

func wscertCheckSupplyChain(dir string) wscertCertDimension {
	return wscertCheckSupplyChainAt(dir, wscertGitDocTimes(dir))
}

func wscertCheckSupplyChainAt(dir string, docTimes map[string]int64) wscertCertDimension {
	var signals []wscertCertSignal

	signals = append(signals, wscertSbomSignal(dir, docTimes))

	signals = append(signals, wscertFreshSentinelSignal(
		"supply_provenance", "Artifact provenance",
		filepath.Join(dir, ".last-provenance-result"),
		wscertNinetyDaysMs,
		"record .last-provenance-result — \"na\" for service-only, \"ok\" after sigstore attest",
	))

	signals = append(signals, wscertDepPinningSignal(dir))

	signals = append(signals, wscertFreshSentinelSignal(
		"supply_license_audit", "License audit",
		filepath.Join(dir, ".last-license-audit-result"),
		wscertNinetyDaysMs,
		"run license audit and record .last-license-audit-result",
	))

	signals = append(signals, wscertPathPresentSignal(
		"supply_cve_response_sla", "CVE response SLA",
		filepath.Join(dir, "docs", "cve-response-sla.md"),
		"docs/cve-response-sla.md",
		"create docs/cve-response-sla.md — critical/high/medium response times",
	))

	return wscertCertDimension{
		ID:      "supply_chain",
		Label:   wscertDimLabels["supply_chain"],
		Score:   wscertDimensionScore(signals),
		Signals: signals,
	}
}

func wscertDocAgeMs(m int64) int64 {
	if m < 0 {
		return math.MaxInt64
	}
	return time.Now().UnixMilli() - m
}

func wscertSbomSignal(dir string, docTimes map[string]int64) wscertCertSignal {
	sbomPath := filepath.Join(dir, "sbom.spdx.json")
	if !wscertFileExists(sbomPath) {
		return wscertCertSignal{
			ID: "supply_sbom_fresh", Label: "SBOM fresh",
			State: "missing", Note: "create sbom.spdx.json — regenerate each release",
		}
	}
	m := wscertDocMtime(dir, docTimes, "sbom.spdx.json")
	ageMs := wscertDocAgeMs(m)
	if ageMs <= wscertThirtyDaysMs.Milliseconds() {
		return wscertCertSignal{
			ID: "supply_sbom_fresh", Label: "SBOM fresh",
			State: "ok", Note: fmt.Sprintf("sbom.spdx.json regenerated %s", wscertAgeNote(m)),
		}
	}
	return wscertCertSignal{
		ID: "supply_sbom_fresh", Label: "SBOM fresh",
		State: "warn", Note: fmt.Sprintf("sbom.spdx.json is %s (target ≤ 30d)", wscertAgeNote(m)),
	}
}

func wscertDepPinningSignal(dir string) wscertCertSignal {
	hasBunLock := wscertFileExists(filepath.Join(dir, "bun.lock")) || wscertFileExists(filepath.Join(dir, "bun.lockb"))
	hasPnpmLock := wscertFileExists(filepath.Join(dir, "pnpm-lock.yaml"))
	hasCargoLock := wscertFileExists(filepath.Join(dir, "Cargo.lock"))
	hasMixLock := wscertFileExists(filepath.Join(dir, "mix.lock"))
	hasNpmLock := wscertFileExists(filepath.Join(dir, "package-lock.json"))
	hasPkg := wscertFileExists(filepath.Join(dir, "package.json"))

	if hasNpmLock {
		return wscertCertSignal{
			ID: "supply_dep_pinning", Label: "Dependencies pinned",
			State: "fail", Note: "package-lock.json present — npm is banned in this monorepo",
		}
	}
	if hasBunLock || hasPnpmLock || hasCargoLock || hasMixLock {
		var which string
		switch {
		case hasBunLock:
			which = "bun.lock"
		case hasPnpmLock:
			which = "pnpm-lock.yaml"
		case hasCargoLock:
			which = "Cargo.lock"
		default:
			which = "mix.lock"
		}
		return wscertCertSignal{
			ID: "supply_dep_pinning", Label: "Dependencies pinned",
			State: "ok", Note: fmt.Sprintf("%s present", which),
		}
	}
	return wscertDepPinningNoLockSignal(dir, hasPkg)
}

func wscertDepPinningNoLockSignal(dir string, hasPkg bool) wscertCertSignal {
	isDotnet := wscertFileExists(filepath.Join(dir, "Directory.Build.props")) ||
		wscertHasCSharpProject(dir)
	depless := false
	if hasPkg {
		depless = wscertPackageJsonDepless(dir)
	}
	pinnedElsewhere := !hasPkg || isDotnet || depless
	var note string
	switch {
	case !hasPkg:
		note = "no managed dependencies"
	case isDotnet:
		note = "NuGet dependencies pinned in .csproj (see sbom.spdx.json) — no JS lockfile needed"
	case depless:
		note = "package.json declares no JS dependencies to pin"
	default:
		note = "package.json present but no bun/pnpm lockfile — run install"
	}
	state := "fail"
	if pinnedElsewhere {
		state = "ok"
	}
	return wscertCertSignal{
		ID: "supply_dep_pinning", Label: "Dependencies pinned",
		State: state, Note: note,
	}
}

func wscertPackageJsonDepless(dir string) bool {
	data, err := fpReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return false
	}
	var raw struct {
		Dependencies    map[string]json.RawMessage `json:"dependencies"`
		DevDependencies map[string]json.RawMessage `json:"devDependencies"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return false
	}
	return len(raw.Dependencies) == 0 && len(raw.DevDependencies) == 0
}

func wscertCheckArchitecture(dir string) wscertCertDimension {
	return wscertCheckArchitectureAt(dir, wscertGitDocTimes(dir))
}

func wscertCheckArchitectureAt(dir string, docTimes map[string]int64) wscertCertDimension {
	var signals []wscertCertSignal

	adr := wscertReadAdrDirAt(filepath.Join(dir, "docs", "adr"), docTimes, "docs/adr")

	signals = append(signals, wscertAdrPresentSignal(adr))

	signals = append(signals, wscertAdrFreshSignal(adr))

	signals = append(signals, wscertOpenApiSignal(dir))

	signals = append(signals, wscertThreatModelSignal(dir, docTimes))

	signals = append(signals, wscertPathPresentSignal(
		"arch_customer_security_doc", "Customer security doc",
		filepath.Join(dir, "docs", "customer", "security-whitepaper.md"),
		"docs/customer/security-whitepaper.md",
		"create docs/customer/security-whitepaper.md — customer-shareable summary",
	))

	return wscertCertDimension{
		ID:      "architecture",
		Label:   wscertDimLabels["architecture"],
		Score:   wscertDimensionScore(signals),
		Signals: signals,
	}
}

func wscertAdrPresentSignal(adr wscertAdrDirSummary) wscertCertSignal {
	if !adr.present {
		return wscertCertSignal{
			ID: "arch_adrs_present", Label: "ADRs present",
			State: "missing", Note: "create docs/adr/ — number ADRs as NNNN-<slug>.md",
		}
	}
	if adr.count >= wscertADROKCount {
		return wscertCertSignal{
			ID: "arch_adrs_present", Label: "ADRs present",
			State: "ok", Note: fmt.Sprintf("%d ADR(s)", adr.count),
		}
	}
	if adr.count > 0 {
		return wscertCertSignal{
			ID: "arch_adrs_present", Label: "ADRs present",
			State: "warn", Note: fmt.Sprintf("%d ADR(s) — target ≥ %d", adr.count, wscertADROKCount),
		}
	}
	return wscertCertSignal{
		ID: "arch_adrs_present", Label: "ADRs present",
		State: "missing", Note: "docs/adr/ exists but no NNNN-*.md files",
	}
}

func wscertAdrFreshSignal(adr wscertAdrDirSummary) wscertCertSignal {
	if adr.mostRecentMtimeMs < 0 {
		return wscertCertSignal{
			ID: "arch_adrs_fresh", Label: "ADRs fresh",
			State: "missing", Note: "no ADRs to age",
		}
	}
	ageMs := time.Now().UnixMilli() - adr.mostRecentMtimeMs
	if ageMs <= wscertADRStaleAfterMs.Milliseconds() {
		return wscertCertSignal{
			ID: "arch_adrs_fresh", Label: "ADRs fresh",
			State: "ok", Note: fmt.Sprintf("most recent ADR %s", wscertAgeNote(adr.mostRecentMtimeMs)),
		}
	}
	return wscertCertSignal{
		ID: "arch_adrs_fresh", Label: "ADRs fresh",
		State: "warn", Note: fmt.Sprintf("most recent ADR %s — stale (>365d)", wscertAgeNote(adr.mostRecentMtimeMs)),
	}
}

func wscertOpenApiSignal(dir string) wscertCertSignal {
	isHttpApi := wscertFileExists(filepath.Join(dir, "wrangler.toml"))
	if !isHttpApi {
		return wscertCertSignal{
			ID: "arch_openapi_present", Label: "OpenAPI spec",
			State: "ok", Note: "n/a — not an HTTP API surface",
		}
	}
	hasOpenAPI := wscertFileExists(filepath.Join(dir, "openapi.yaml")) ||
		wscertFileExists(filepath.Join(dir, "openapi.json")) ||
		wscertFileExists(filepath.Join(dir, "docs", "openapi.yaml"))
	if hasOpenAPI {
		return wscertCertSignal{
			ID: "arch_openapi_present", Label: "OpenAPI spec",
			State: "ok", Note: "openapi.yaml present",
		}
	}
	return wscertCertSignal{
		ID: "arch_openapi_present", Label: "OpenAPI spec",
		State: "missing", Note: "create openapi.yaml — generate from route handlers",
	}
}

func wscertThreatModelSignal(dir string, docTimes map[string]int64) wscertCertSignal {
	tmPath := filepath.Join(dir, "docs", "security", "threat-model.md")
	if !wscertFileExists(tmPath) {
		return wscertCertSignal{
			ID: "arch_threat_model_fresh", Label: "Threat model fresh",
			State: "missing", Note: "create docs/security/threat-model.md — STRIDE per surface",
		}
	}
	m := wscertDocMtime(dir, docTimes, "docs/security/threat-model.md")
	ageMs := wscertDocAgeMs(m)
	if ageMs <= wscertOneEightyDaysMs.Milliseconds() {
		return wscertCertSignal{
			ID: "arch_threat_model_fresh", Label: "Threat model fresh",
			State: "ok", Note: fmt.Sprintf("threat-model.md %s", wscertAgeNote(m)),
		}
	}
	return wscertCertSignal{
		ID: "arch_threat_model_fresh", Label: "Threat model fresh",
		State: "warn", Note: fmt.Sprintf("threat-model.md %s — target ≤ 180d", wscertAgeNote(m)),
	}
}

func wscertCheckPrivacy(dir string) wscertCertDimension {
	var signals []wscertCertSignal

	signals = append(signals, wscertPathPresentSignal(
		"privacy_pii_inventory", "PII inventory",
		filepath.Join(dir, "docs", "privacy", "pii-inventory.toml"),
		"docs/privacy/pii-inventory.toml",
		"create docs/privacy/pii-inventory.toml — enumerate PII-bearing columns",
	))

	signals = append(signals, wscertPathPresentSignal(
		"privacy_retention_policy", "Retention policy",
		filepath.Join(dir, "docs", "privacy", "retention-policy.md"),
		"docs/privacy/retention-policy.md",
		"create docs/privacy/retention-policy.md — table-by-table TTLs",
	))

	signals = append(signals, wscertPathPresentSignal(
		"privacy_dsar_runbook", "DSAR runbook",
		filepath.Join(dir, "docs", "privacy", "dsar-runbook.md"),
		"docs/privacy/dsar-runbook.md",
		"create docs/privacy/dsar-runbook.md — find/export/delete for a user",
	))

	signals = append(signals, wscertFreshSentinelSignal(
		"privacy_deletion_test", "Deletion test fresh",
		filepath.Join(dir, ".last-deletion-test-result"),
		wscertNinetyDaysMs,
		"run deletion test and record .last-deletion-test-result",
	))

	signals = append(signals, wscertPathPresentSignal(
		"privacy_at_rest_encryption", "Encryption at rest attested",
		filepath.Join(dir, "docs", "privacy", "encryption-at-rest.md"),
		"docs/privacy/encryption-at-rest.md",
		"create docs/privacy/encryption-at-rest.md — D1/KV/R2/vault attestation",
	))

	return wscertCertDimension{
		ID:      "privacy",
		Label:   wscertDimLabels["privacy"],
		Score:   wscertDimensionScore(signals),
		Signals: signals,
	}
}

func wscertFileExists(path string) bool {
	_, err := fpStatKind(path)
	return err == nil
}

func wscertAggregate(dimensions []wscertCertDimension) int {
	weighted := 0.0
	totalWeight := 0
	for _, dim := range dimensions {
		w, ok := wscertDimWeights[dim.ID]
		if !ok {
			continue
		}
		weighted += float64(dim.Score) * float64(w)
		totalWeight += w
	}
	if totalWeight == 0 {
		return 0
	}
	return int(math.Round(weighted / float64(totalWeight)))
}

func wscertCertifyService(slug, dir, root string, testKinds json.RawMessage) wscertCertReport {
	pkg := wscertReadPkg(dir)
	docTimes := wscertGitDocTimes(dir)
	dimensions := []wscertCertDimension{
		wscertCheckSource(dir),
		wscertCheckFormat(dir, pkg),
		wscertCheckLint(dir, pkg),
		wscertCheckTypes(dir, pkg),
		wscertCheckTests(dir, pkg, testKinds),
		wscertCheckSecurity(dir, pkg),
		wscertCheckBuild(dir, pkg),
		wscertCheckDeploy(dir),
		wscertCheckReliability(dir),
		wscertCheckOperations(dir),
		wscertCheckSupplyChainAt(dir, docTimes),
		wscertCheckArchitectureAt(dir, docTimes),
		wscertCheckPrivacy(dir),
	}
	score := wscertAggregate(dimensions)
	return wscertCertReport{
		Slug:        slug,
		GeneratedAt: time.Now().UnixMilli(),
		Score:       score,
		Level:       wscertLevelFor(score),
		Dimensions:  dimensions,
		Cached:      false,
	}
}

var wscertSignalDimension = map[string]string{
	"build_fresh":                 "build",
	"deploy_gate":                 "deploy",
	"lint_clean":                  "lint",
	"security_audit":              "security",
	"security_cis_v8":             "security",
	"security_framework_manifest": "security",
	"security_nist_800_53":        "security",
	"security_owasp_llm":          "security",
	"security_owasp_web":          "security",
	"security_secrets":            "security",
	"tests_clean":                 "tests",
	"tests_taxonomy":              "tests",
	"types_clean":                 "types",
}

func wscertCheckDimension(id, dir string, pkg wscertParsedPkg, testKinds json.RawMessage) (wscertCertDimension, bool) {
	switch id {
	case "build":
		return wscertCheckBuild(dir, pkg), true
	case "deploy":
		return wscertCheckDeploy(dir), true
	case "lint":
		return wscertCheckLint(dir, pkg), true
	case "security":
		return wscertCheckSecurity(dir, pkg), true
	case "tests":
		return wscertCheckTests(dir, pkg, testKinds), true
	case "types":
		return wscertCheckTypes(dir, pkg), true
	}
	return wscertCertDimension{}, false
}

type wscertCacheEntry struct {
	report    wscertCertReport
	expiresAt time.Time
}

var (
	wscertCacheMu sync.Mutex
	wscertCache   = map[string]wscertCacheEntry{}
)

func wscertCacheKey(slug, dir string) string {
	secMtime := wscertMtimeOf(filepath.Join(dir, ".security.toml"))
	var secMs int64
	if secMtime >= 0 {
		secMs = secMtime
	}
	return fmt.Sprintf("%s::%s::%d", dir, slug, secMs)
}

func wscertCertifyCached(slug, dir, root string, testKinds json.RawMessage) wscertCertReport {
	key := wscertCacheKey(slug, dir)
	now := time.Now()
	wscertCacheMu.Lock()
	entry, ok := wscertCache[key]
	if ok && now.Before(entry.expiresAt) {
		r := entry.report
		r.Cached = true
		wscertCacheMu.Unlock()
		return r
	}
	wscertCacheMu.Unlock()

	fresh := wscertCertifyService(slug, dir, root, testKinds)
	wscertCacheMu.Lock()
	wscertCache[key] = wscertCacheEntry{report: fresh, expiresAt: now.Add(wscertCacheTTLMs)}
	wscertCacheMu.Unlock()
	return fresh
}

type wscertOverall struct {
	score int
	level string
}

var wscertLevelRank = map[string]int{
	"gold": 3, "silver": 2, "bronze": 1, "unfit": 0,
}

func wscertLevelForOverall(reports []wscertCertReport) wscertOverall {
	if len(reports) == 0 {
		return wscertOverall{score: 0, level: "unfit"}
	}
	sum := 0
	worst := "gold"
	for _, r := range reports {
		sum += r.Score
		if wscertLevelRank[r.Level] < wscertLevelRank[worst] {
			worst = r.Level
		}
	}
	return wscertOverall{
		score: int(math.Round(float64(sum) / float64(len(reports)))),
		level: worst,
	}
}

type wscertCollectResult struct {
	root        string
	reports     map[string]wscertCertReport
	slugsFilter []string
}

func wscertCollectReports(rawRoot, slugParam string, productionOnly bool) (wscertCollectResult, error) {
	root, err := miscResolveWorkspaceRoot(rawRoot)
	if err != nil {
		return wscertCollectResult{}, err
	}
	slugsFilter := wscertParseSlugFilter(slugParam)

	var lineOverrides map[string]string
	if productionOnly {
		lineOverrides = wssetReadSettings().LineOverrides
	}

	projects := miscDiscoverProjects(root)
	reports := make(map[string]wscertCertReport, len(projects))
	for _, c := range projects {
		if slugsFilter != nil && !wscertSlugInFilter(c.slug, slugsFilter) {
			continue
		}
		if productionOnly && wsplResolveLine(c.slug, lineOverrides) != "production" {
			continue
		}
		reports[c.slug] = wscertCertifyCached(c.slug, c.dir, root, wsprojEncodeTestKinds(wsprojDetectTestKinds(c.dir)))
	}
	return wscertCollectResult{root: root, reports: reports, slugsFilter: slugsFilter}, nil
}

func wscertParseSlugFilter(slugParam string) []string {
	var slugsFilter []string
	if slugParam != "" {
		for _, s := range strings.Split(slugParam, ",") {
			if t := strings.TrimSpace(s); t != "" {
				slugsFilter = append(slugsFilter, t)
			}
		}
	}
	return slugsFilter
}

func wscertSlugInFilter(slug string, filter []string) bool {
	for _, sf := range filter {
		if slug == sf {
			return true
		}
	}
	return false
}

func wscertBuildResponse(reports map[string]wscertCertReport) wscertCertificationResponse {
	list := make([]wscertCertReport, 0, len(reports))
	for _, r := range reports {
		list = append(list, r)
	}
	ov := wscertLevelForOverall(list)
	return wscertCertificationResponse{
		GeneratedAt:  time.Now().UnixMilli(),
		OverallScore: ov.score,
		OverallLevel: ov.level,
		Reports:      reports,
	}
}

func (r *Router) handleJSONWorkspaceCertify(w http.ResponseWriter, req *http.Request) {
	rawRoot := req.URL.Query().Get("root")
	slugParam := req.URL.Query().Get("slug")
	if slugParam == "" {
		slugParam = req.URL.Query().Get("projects")
	}
	productionOnly := wsplIsProductionOnlyParam(req.URL.Query().Get("productionOnly"))

	result, err := wscertCollectReports(rawRoot, slugParam, productionOnly)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	payload := wscertBuildResponse(result.reports)

	youngest := int64(0)
	for _, r := range result.reports {
		if r.GeneratedAt > youngest {
			youngest = r.GeneratedAt
		}
	}
	etag := fmt.Sprintf(`W/"cert-%d"`, youngest)
	if req.Header.Get("If-None-Match") == etag {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}

	data, merr := json.Marshal(payload)
	if merr != nil {
		writeError(w, http.StatusInternalServerError, merr.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=30")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (r *Router) handleJSONWorkspaceCertifyText(w http.ResponseWriter, req *http.Request) {
	rawRoot := req.URL.Query().Get("root")
	slugParam := req.URL.Query().Get("slug")
	if slugParam == "" {
		slugParam = req.URL.Query().Get("projects")
	}
	productionOnly := wsplIsProductionOnlyParam(req.URL.Query().Get("productionOnly"))

	result, err := wscertCollectReports(rawRoot, slugParam, productionOnly)
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, "error: %s\n", err.Error())
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=30")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(wscertRenderText(result.reports)))
}

func (r *Router) handleJSONWorkspaceCertifyStream(w http.ResponseWriter, req *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	rawRoot := req.URL.Query().Get("root")
	root, err := miscResolveWorkspaceRoot(rawRoot)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		data, _ := json.Marshal(map[string]string{"error": err.Error()})
		_, _ = w.Write(data)
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fl.Flush()

	st := &wscertCertStream{w: w, fl: fl, req: req, root: root}
	lastEtag := st.doInitial()

	ticker := time.NewTicker(wscertCacheTTLMs)
	defer ticker.Stop()
	for {
		select {
		case <-req.Context().Done():
			return
		case <-ticker.C:
			lastEtag = st.doRefresh(lastEtag)
		}
	}
}

type wscertCertStream struct {
	w    http.ResponseWriter
	fl   http.Flusher
	req  *http.Request
	root string
}

func (s *wscertCertStream) emit(eventName string, payload interface{}) {
	data, merr := json.Marshal(payload)
	if merr != nil {
		data = []byte("{}")
	}
	var sb strings.Builder
	if eventName != "" {
		sb.WriteString("event: ")
		sb.WriteString(eventName)
		sb.WriteString("\n")
	}
	sb.WriteString("data: ")
	sb.Write(data)
	sb.WriteString("\n\n")
	_, _ = fmt.Fprint(s.w, sb.String())
	s.fl.Flush()
}

func (s *wscertCertStream) doInitial() string {
	projects := miscDiscoverProjects(s.root)
	slugs := make([]string, 0, len(projects))
	for _, p := range projects {
		slugs = append(slugs, p.slug)
	}
	s.emit("meta", map[string]interface{}{
		"root":  s.root,
		"total": len(projects),
		"slugs": slugs,
	})

	reports := make(map[string]wscertCertReport, len(projects))
	youngest := int64(0)
	for idx, card := range projects {
		select {
		case <-s.req.Context().Done():
			return ""
		default:
		}
		rpt := wscertCertifyCached(card.slug, card.dir, s.root, wsprojEncodeTestKinds(wsprojDetectTestKinds(card.dir)))
		reports[card.slug] = rpt
		if rpt.GeneratedAt > youngest {
			youngest = rpt.GeneratedAt
		}
		s.emit("service", map[string]interface{}{
			"slug":   card.slug,
			"index":  idx + 1,
			"total":  len(projects),
			"report": rpt,
		})
	}

	payload := wscertBuildResponse(reports)
	s.emit("done", map[string]interface{}{
		"generatedAt":  payload.GeneratedAt,
		"overallScore": payload.OverallScore,
		"overallLevel": payload.OverallLevel,
	})
	s.emit("", payload)

	return fmt.Sprintf("cert-%d", youngest)
}

func (s *wscertCertStream) doRefresh(lastEtag string) string {
	select {
	case <-s.req.Context().Done():
		return lastEtag
	default:
	}
	projects := miscDiscoverProjects(s.root)
	reports := make(map[string]wscertCertReport, len(projects))
	youngest := int64(0)
	for _, card := range projects {
		rpt := wscertCertifyCached(card.slug, card.dir, s.root, wsprojEncodeTestKinds(wsprojDetectTestKinds(card.dir)))
		reports[card.slug] = rpt
		if rpt.GeneratedAt > youngest {
			youngest = rpt.GeneratedAt
		}
	}
	newEtag := fmt.Sprintf("cert-%d", youngest)
	if newEtag == lastEtag {
		return lastEtag
	}
	payload := wscertBuildResponse(reports)
	s.emit("refresh", payload)
	s.emit("", payload)
	return newEtag
}

var wscertLevelSigil = map[string]string{
	"gold":   "GOLD  ",
	"silver": "SILVER",
	"bronze": "BRONZE",
	"unfit":  "UNFIT ",
}

func wscertRenderText(reports map[string]wscertCertReport) string {
	list := make([]wscertCertReport, 0, len(reports))
	for _, r := range reports {
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Score < list[j].Score })

	ov := wscertLevelForOverall(list)

	var sb strings.Builder
	sb.WriteString("# sigmashake-monorepo SDLC certification\n")
	suffix := "s"
	if len(list) == 1 {
		suffix = ""
	}
	sb.WriteString(fmt.Sprintf("# overall: %s %d/100   (%d service%s)\n",
		strings.TrimRight(wscertLevelSigil[ov.level], " "),
		ov.score, len(list), suffix))
	sb.WriteString(fmt.Sprintf("# generated: %s\n", time.Now().UTC().Format(time.RFC3339)))
	sb.WriteString("\n")

	for _, r := range list {
		dimSummary := make([]string, 0, len(r.Dimensions))
		for _, d := range r.Dimensions {
			dimSummary = append(dimSummary, fmt.Sprintf("%s=%d", d.ID, d.Score))
		}
		scoreStr := fmt.Sprintf("%3d", r.Score)
		slugPad := wscertPadEnd(r.Slug, 28)
		sb.WriteString(fmt.Sprintf("%s %s/100  %s %s\n",
			wscertLevelSigil[r.Level],
			scoreStr,
			slugPad,
			strings.Join(dimSummary, " ")))
	}

	sb.WriteString("\n# Top issues (worst signals first)\n")
	wscertRenderTopIssues(&sb, list)
	return sb.String()
}

type wscertFailEntry struct {
	slug string
	dim  string
	sig  wscertCertSignal
}

func wscertCollectFails(list []wscertCertReport) []wscertFailEntry {
	var fails []wscertFailEntry
	for _, r := range list {
		for _, d := range r.Dimensions {
			for _, s := range d.Signals {
				if s.State == "fail" || s.State == "warn" {
					fails = append(fails, wscertFailEntry{slug: r.Slug, dim: d.ID, sig: s})
				}
			}
		}
	}
	return fails
}

func wscertRenderTopIssues(sb *strings.Builder, list []wscertCertReport) {
	fails := wscertCollectFails(list)
	stateRank := map[string]int{
		"fail":    0,
		"missing": 1,
		"warn":    2,
		"unknown": 3,
		"ok":      4,
	}
	sort.SliceStable(fails, func(i, j int) bool {
		return stateRank[fails[i].sig.State] < stateRank[fails[j].sig.State]
	})
	shown := fails
	if len(shown) > 40 {
		shown = shown[:40]
	}
	for _, f := range shown {
		statePad := wscertPadEnd(strings.ToUpper(f.sig.State), 5)
		sb.WriteString(fmt.Sprintf("  %s %s/%s/%s — %s\n",
			statePad, f.slug, f.dim, f.sig.ID, f.sig.Note))
	}
	if len(fails) > 40 {
		sb.WriteString(fmt.Sprintf("  ...and %d more\n", len(fails)-40))
	}
}

func wscertPadEnd(s string, width int) string {
	if len(s) >= width {
		return s
	}
	return s + strings.Repeat(" ", width-len(s))
}
