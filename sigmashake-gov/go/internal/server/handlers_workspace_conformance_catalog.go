package server

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed conformance_framework_catalog.json
var confCatalogJSON []byte

type confFrameworkArtifactSection struct {
	Keys      []string `json:"keys"`
	AppliesTo []string `json:"appliesTo,omitempty"`
}

func confSectionAppliesTo(section confFrameworkArtifactSection, service string) bool {
	return len(section.AppliesTo) == 0 || confStringIn(service, section.AppliesTo)
}

type confFrameworkArtifactSpec struct {
	Sections map[string]confFrameworkArtifactSection `json:"sections"`
}

type confFrameworkEvidenceSpec struct {
	RequiredForStatuses []string `json:"requiredForStatuses"`
	CompanionKeys       []string `json:"companionKeys"`
	Kinds               []string `json:"kinds"`
	RationaleMinLength  int      `json:"rationaleMinLength"`
}

type confFrameworkCatalog struct {
	Version                     int                                  `json:"version"`
	MaxExceptionTtlDays         int                                  `json:"maxExceptionTtlDays"`
	EvidenceRefReuseLimit       int                                  `json:"evidenceRefReuseLimit"`
	SharedEvidencePathAllowlist []string                             `json:"sharedEvidencePathAllowlist"`
	ApprovedApprovers           []string                             `json:"approvedApprovers"`
	OperatorGitIdentities       []string                             `json:"operatorGitIdentities"`
	Artifacts                   map[string]confFrameworkArtifactSpec `json:"artifacts"`
	AllowedStatuses             []string                             `json:"allowedStatuses"`
	Evidence                    confFrameworkEvidenceSpec            `json:"evidence"`
}

var (
	confCatalogOnce   sync.Once
	confLoadedCatalog confFrameworkCatalog
	confShaOnce       sync.Once
	confLoadedSha     string
)

func confLoadCatalog() confFrameworkCatalog {
	confCatalogOnce.Do(func() {
		var catalog confFrameworkCatalog
		if err := json.Unmarshal(confCatalogJSON, &catalog); err != nil {
			confLoadedCatalog = confFrameworkCatalog{}
			return
		}
		confLoadedCatalog = catalog
	})
	return confLoadedCatalog
}

func confCatalogSha256() string {
	confShaOnce.Do(func() {
		sum := sha256.Sum256(confCatalogJSON)
		confLoadedSha = hex.EncodeToString(sum[:])
	})
	return confLoadedSha
}

type confCatalogMeta struct {
	Version int    `json:"version"`
	Sha256  string `json:"sha256"`
}

func confMeta() confCatalogMeta {
	return confCatalogMeta{Version: confLoadCatalog().Version, Sha256: confCatalogSha256()}
}

var (
	confTomlTableHeaderRe = lazyRe(`^\[([A-Za-z0-9_]+)\]$`)
	confWindowsDriveRe    = lazyRe(`^[A-Za-z]:[\\/]`)
	confCommitSHARe       = lazyRe(`^[0-9a-f]{7,40}$`)
)

func confTrimOuterQuotes(s string) string {
	if len(s) > 0 && (s[0] == '"' || s[0] == '\'') {
		s = s[1:]
	}
	if len(s) > 0 && (s[len(s)-1] == '"' || s[len(s)-1] == '\'') {
		s = s[:len(s)-1]
	}
	return s
}

func confParseToml(src string) (map[string]map[string]any, error) {
	result := map[string]map[string]any{}
	section := "__top__"
	for _, rawLine := range strings.Split(src, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := confTomlTableHeaderRe().FindStringSubmatch(line); m != nil {
			section = m[1]
			if _, ok := result[section]; !ok {
				result[section] = map[string]any{}
			}
			continue
		}
		if err := confTomlAssign(result, section, line, rawLine); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func confTomlAssign(result map[string]map[string]any, section, line, rawLine string) error {
	eqIdx := strings.Index(line, "=")
	if eqIdx < 1 {
		return fmt.Errorf("malformed TOML: expected [section] or key = value, got: %s", rawLine)
	}
	key := strings.TrimSpace(line[:eqIdx])
	rawVal, balanced := confTomlStripComment(strings.TrimSpace(line[eqIdx+1:]))
	if !balanced {
		return fmt.Errorf("malformed TOML: unbalanced quotes on line: %s", rawLine)
	}
	if _, ok := result[section]; !ok {
		result[section] = map[string]any{}
	}
	sec := result[section]
	val, err := confTomlValue(rawVal, rawLine)
	if err != nil {
		return err
	}
	sec[key] = val
	return nil
}

func confTomlStripComment(rawVal string) (string, bool) {
	inSingle := false
	inDouble := false
	for i := 0; i < len(rawVal); i++ {
		ch := rawVal[i]
		if ch == '"' && !inSingle {
			inDouble = !inDouble
		} else if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '#' && !inSingle && !inDouble {
			return strings.TrimRight(rawVal[:i], " \t"), true
		}
	}
	return rawVal, !inSingle && !inDouble
}

func confTomlValue(rawVal, rawLine string) (any, error) {
	if !strings.HasPrefix(rawVal, "[") {
		return confTrimOuterQuotes(rawVal), nil
	}
	closingIdx := strings.LastIndex(rawVal, "]")
	if closingIdx == -1 {
		return nil, fmt.Errorf("malformed TOML: missing closing ']' for array value on line: %s", rawLine)
	}
	inner := rawVal[1:closingIdx]
	items := []string{}
	for _, tok := range strings.Split(inner, ",") {
		s := confTrimOuterQuotes(strings.TrimSpace(tok))
		if s != "" {
			items = append(items, s)
		}
	}
	return items, nil
}

func confLoadTomlArtifact(serviceDir, relPath string) (map[string]map[string]any, string, bool) {
	full := filepath.Join(serviceDir, relPath)
	data, err := fpReadFile(full)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Sprintf("%s not found — run `bun run service:new <slug>`", relPath), false
		}
		return nil, fmt.Sprintf("%s unreadable: %s", relPath, err.Error()), false
	}
	parsed, err := confParseToml(string(data))
	if err != nil {
		return nil, fmt.Sprintf("%s has malformed TOML: %s", relPath, err.Error()), false
	}
	return parsed, "", true
}

func confAbsClean(path string) string {
	abs, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return filepath.Clean(path)
	}
	return abs
}

func confIsWithin(base, target string) bool {
	return target == base || strings.HasPrefix(target, base+string(os.PathSeparator))
}

func confIsWithinResolved(base, target string) bool {
	if !confIsWithin(base, target) {
		return false
	}
	fpNoteKind(base)
	fpNoteKind(target)
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return false
	}
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return false
	}
	return confIsWithin(confAbsClean(realBase), confAbsClean(realTarget))
}

func confPathExists(path string) bool {
	_, err := fpStatKind(path)
	return err == nil
}

func confValidateEvidencePath(ref, serviceDir, monoRoot string, sharedRoots []string) string {
	if strings.HasPrefix(ref, "/") || confWindowsDriveRe().MatchString(ref) {
		return "must be a repo-relative path, not absolute"
	}

	serviceDirResolved := confAbsClean(serviceDir)
	monoRootResolved := confAbsClean(monoRoot)

	asServiceRelative := confAbsClean(filepath.Join(serviceDir, ref))
	if confIsWithinResolved(serviceDirResolved, asServiceRelative) && confIsWithinResolved(monoRootResolved, asServiceRelative) && confPathExists(asServiceRelative) {
		return ""
	}

	asMonoRelative := confAbsClean(filepath.Join(monoRoot, ref))
	if !confIsWithinResolved(monoRootResolved, asMonoRelative) {
		return "escapes the monorepo root and does not exist in the attesting service's own directory"
	}

	if confUnderSharedRoot(sharedRoots, monoRoot, asMonoRelative) {
		return confExistsOrMsg(asMonoRelative, "does not exist under the shared evidence allowlist root")
	}

	if confIsWithinResolved(serviceDirResolved, asMonoRelative) {
		return confExistsOrMsg(asMonoRelative, "does not exist in the attesting service's own directory")
	}

	if confPathExists(asMonoRelative) {
		return "resolves outside the attesting service's own directory and is not under sharedEvidencePathAllowlist — foreign-path evidence is rejected even if the file exists"
	}

	return "does not exist in the attesting service's own directory"
}

func confUnderSharedRoot(sharedRoots []string, monoRoot, asMonoRelative string) bool {
	for _, root := range sharedRoots {
		rootResolved := confAbsClean(filepath.Join(monoRoot, root))
		if confIsWithinResolved(rootResolved, asMonoRelative) {
			return true
		}
	}
	return false
}

func confExistsOrMsg(path, msg string) string {
	if confPathExists(path) {
		return ""
	}
	return msg
}

func confStringIn(needle string, haystack []string) bool {
	for _, v := range haystack {
		if v == needle {
			return true
		}
	}
	return false
}

func confIsValidNonFutureIsoDate(s string) bool {
	ms, err := wscertParseDate(s)
	return err == nil && ms <= time.Now().UnixMilli()
}

func confApplicableSections(spec confFrameworkArtifactSpec, service string) map[string]confFrameworkArtifactSection {
	out := make(map[string]confFrameworkArtifactSection, len(spec.Sections))
	for name, section := range spec.Sections {
		if confSectionAppliesTo(section, service) {
			out[name] = section
		}
	}
	return out
}

func confValidateFrameworkArtifactSections(
	parsed map[string]map[string]any,
	artifactSpec confFrameworkArtifactSpec,
	catalog confFrameworkCatalog,
	serviceDir, monoRoot string,
) []string {
	errors := []string{}
	v := &confArtifactValidator{
		catalog:    catalog,
		serviceDir: serviceDir,
		monoRoot:   monoRoot,
		refCounts:  map[string]int{},
	}

	for sectionName, sectionSpec := range confApplicableSections(artifactSpec, filepath.Base(serviceDir)) {
		sec, ok := parsed[sectionName]
		if !ok {
			errors = append(errors, fmt.Sprintf("missing [%s] section", sectionName))
			continue
		}
		for _, key := range sectionSpec.Keys {
			//goperf:ignore GP003 count is the sum over the applicable sections and keys, not known before the loop
			errors = append(errors, v.validateKey(sectionName, key, sec)...)
		}
	}

	for ref, count := range v.refCounts {
		if count > catalog.EvidenceRefReuseLimit {
			errors = append(errors, fmt.Sprintf("evidence ref %q reused across %d controls (limit %d) — each control needs distinct evidence", ref, count, catalog.EvidenceRefReuseLimit))
		}
	}

	return errors
}

type confArtifactValidator struct {
	catalog    confFrameworkCatalog
	serviceDir string
	monoRoot   string
	refCounts  map[string]int
}

func (v *confArtifactValidator) validateKey(sectionName, key string, sec map[string]any) []string {
	statusAny, ok := sec[key]
	if !ok {
		return []string{fmt.Sprintf("[%s] missing key: %s", sectionName, key)}
	}
	status, ok := statusAny.(string)
	if !ok || !confStringIn(status, v.catalog.AllowedStatuses) {
		return []string{fmt.Sprintf("[%s] %s has invalid status %q (must be %s)", sectionName, key, statusAny, strings.Join(v.catalog.AllowedStatuses, "|"))}
	}
	if !confStringIn(status, v.catalog.Evidence.RequiredForStatuses) {
		return nil
	}

	var errors []string
	for _, msg := range [...]string{
		v.kindError(sectionName, key, status, sec),
		v.refError(sectionName, key, status, sec),
		v.rationaleError(sectionName, key, status, sec),
		v.reviewerError(sectionName, key, status, sec),
		v.reviewedAtError(sectionName, key, status, sec),
	} {
		if msg != "" {
			errors = append(errors, msg)
		}
	}
	return errors
}

func (v *confArtifactValidator) kindError(sectionName, key, status string, sec map[string]any) string {
	kindKey := key + "_evidence_kind"
	kindAny, hasKind := sec[kindKey]
	if !hasKind {
		return fmt.Sprintf("[%s] %s=%s missing %s", sectionName, key, status, kindKey)
	}
	if kind, ok := kindAny.(string); !ok || !confStringIn(kind, v.catalog.Evidence.Kinds) {
		return fmt.Sprintf("[%s] %s must be one of %s, got %q", sectionName, kindKey, strings.Join(v.catalog.Evidence.Kinds, "|"), kindAny)
	}
	return ""
}

func (v *confArtifactValidator) refError(sectionName, key, status string, sec map[string]any) string {
	refKey := key + "_evidence_ref"
	kindAny := sec[key+"_evidence_kind"]
	refAny, hasRef := sec[refKey]
	if !hasRef {
		return fmt.Sprintf("[%s] %s=%s missing %s", sectionName, key, status, refKey)
	}
	ref, ok := refAny.(string)
	if !ok || strings.TrimSpace(ref) == "" {
		return fmt.Sprintf("[%s] %s must be a non-empty string", sectionName, refKey)
	}
	v.refCounts[ref]++
	kind, ok := kindAny.(string)
	if !ok {
		return ""
	}
	return v.refKindError(sectionName, refKey, kind, ref)
}

func (v *confArtifactValidator) refKindError(sectionName, refKey, kind, ref string) string {
	switch {
	case kind == "commit" && !confCommitSHARe().MatchString(ref):
		return fmt.Sprintf("[%s] %s=%q is not a valid commit SHA (7-40 lowercase hex chars)", sectionName, refKey, ref)
	case kind == "url" && !strings.HasPrefix(ref, "https://"):
		return fmt.Sprintf("[%s] %s=%q must be an https:// URL", sectionName, refKey, ref)
	case kind == "path":
		if pathErr := confValidateEvidencePath(ref, v.serviceDir, v.monoRoot, v.catalog.SharedEvidencePathAllowlist); pathErr != "" {
			return fmt.Sprintf("[%s] %s=%q %s", sectionName, refKey, ref, pathErr)
		}
	}
	return ""
}

func (v *confArtifactValidator) rationaleError(sectionName, key, status string, sec map[string]any) string {
	rationaleKey := key + "_evidence_rationale"
	rationaleAny, hasRationale := sec[rationaleKey]
	if !hasRationale {
		return fmt.Sprintf("[%s] %s=%s missing %s", sectionName, key, status, rationaleKey)
	}
	if rationale, ok := rationaleAny.(string); !ok || len(strings.TrimSpace(rationale)) < v.catalog.Evidence.RationaleMinLength {
		return fmt.Sprintf("[%s] %s must be >= %d chars", sectionName, rationaleKey, v.catalog.Evidence.RationaleMinLength)
	}
	return ""
}

func (v *confArtifactValidator) reviewerError(sectionName, key, status string, sec map[string]any) string {
	reviewerKey := key + "_reviewer"
	reviewerAny, hasReviewer := sec[reviewerKey]
	if !hasReviewer {
		return fmt.Sprintf("[%s] %s=%s missing %s", sectionName, key, status, reviewerKey)
	}
	if reviewer, ok := reviewerAny.(string); !ok || strings.TrimSpace(reviewer) == "" {
		return fmt.Sprintf("[%s] %s must be a non-empty string", sectionName, reviewerKey)
	}
	return ""
}

func (v *confArtifactValidator) reviewedAtError(sectionName, key, status string, sec map[string]any) string {
	reviewedAtKey := key + "_reviewed_at"
	reviewedAtAny, hasReviewedAt := sec[reviewedAtKey]
	if !hasReviewedAt {
		return fmt.Sprintf("[%s] %s=%s missing %s", sectionName, key, status, reviewedAtKey)
	}
	if reviewedAt, ok := reviewedAtAny.(string); !ok || !confIsValidNonFutureIsoDate(reviewedAt) {
		return fmt.Sprintf("[%s] %s=%q must be an ISO date not in the future", sectionName, reviewedAtKey, reviewedAtAny)
	}
	return ""
}

type confArtifactStateKind string

func confArtifactState(artifactID, serviceDir, monoRoot string) confArtifactStateKind {
	catalog := confLoadCatalog()
	spec, ok := catalog.Artifacts[artifactID]
	if !ok {
		return "invalid"
	}
	parsed, _, ok := confLoadTomlArtifact(serviceDir, artifactID)
	if !ok {
		return "invalid"
	}
	errs := confValidateFrameworkArtifactSections(parsed, spec, catalog, serviceDir, monoRoot)
	if len(errs) > 0 {
		return "invalid"
	}
	if confHasAnyGapControl(parsed, spec, filepath.Base(serviceDir)) {
		return "pending"
	}
	return "attested"
}

func confHasAnyGapControl(parsed map[string]map[string]any, spec confFrameworkArtifactSpec, service string) bool {
	for sectionName, sectionSpec := range spec.Sections {
		if !confSectionAppliesTo(sectionSpec, service) {
			continue
		}
		sec := parsed[sectionName]
		for _, key := range sectionSpec.Keys {
			if status, ok := sec[key].(string); ok && status == "gap" {
				return true
			}
		}
	}
	return false
}
