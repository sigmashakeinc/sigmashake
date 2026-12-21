package supplychain

import (
	"bytes"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

const (
	InTotoStatementType   = "https://in-toto.io/Statement/v1"
	SLSAProvenanceType    = "https://slsa.dev/provenance/v1"
	DSSEInTotoPayloadType = "application/vnd.in-toto+json"
	BuildType             = "https://sigmashake.com/desktop-linux/build-publish-linux/v1"
	BuilderID             = "https://sigmashake.com/desktop-linux/builders/operator-workstation/v1"

	provSummaryPrefix = "govulncheck-"
	provAppSummary    = provSummaryPrefix + "app"
	provUnknown       = "unknown"
	provWailsMax      = 64
)

var (
	provCommitRe = regexp.MustCompile(`^[0-9a-f]{40}$`)
	provSHARe    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type NamedFile struct {
	Name string
	Path string
}

type Subject struct {
	Name   string            `json:"name"`
	Digest map[string]string `json:"digest"`
}

type ResourceDescriptor struct {
	Name        string            `json:"name,omitempty"`
	Digest      map[string]string `json:"digest,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

type ExternalParameters struct {
	Version    string   `json:"version"`
	Channel    string   `json:"channel"`
	Platform   string   `json:"platform"`
	Arch       string   `json:"arch"`
	Obfuscated bool     `json:"obfuscated"`
	BuildTags  []string `json:"buildTags"`
}

type InternalParameters struct {
	GoVersion   string `json:"goVersion"`
	WailsCLI    string `json:"wailsCli"`
	SourceDirty *bool  `json:"sourceDirty"`
}

type BuildDefinition struct {
	BuildType            string               `json:"buildType"`
	ExternalParameters   ExternalParameters   `json:"externalParameters"`
	InternalParameters   InternalParameters   `json:"internalParameters"`
	ResolvedDependencies []ResourceDescriptor `json:"resolvedDependencies"`
}

type Builder struct {
	ID string `json:"id"`
}

type BuildMetadata struct {
	InvocationID string `json:"invocationId"`
	StartedOn    string `json:"startedOn"`
	FinishedOn   string `json:"finishedOn"`
}

type RunDetails struct {
	Builder    Builder              `json:"builder"`
	Metadata   BuildMetadata        `json:"metadata"`
	Byproducts []ResourceDescriptor `json:"byproducts"`
}

type Predicate struct {
	BuildDefinition BuildDefinition `json:"buildDefinition"`
	RunDetails      RunDetails      `json:"runDetails"`
}

type Statement struct {
	Type          string    `json:"_type"`
	Subject       []Subject `json:"subject"`
	PredicateType string    `json:"predicateType"`
	Predicate     Predicate `json:"predicate"`
}

type BuildInputs struct {
	Version       string
	Channel       string
	Platform      string
	Arch          string
	Subjects      []NamedFile
	GitCommit     string
	SourceDirty   bool
	Obfuscated    bool
	BuildTags     []string
	GoVersion     string
	WailsCLI      string
	Materials     []NamedFile
	Outputs       []NamedFile
	VulnSummaries []NamedFile
	StartedOn     time.Time
	FinishedOn    time.Time
}

func MarshalStatement(st Statement) ([]byte, error) {
	return json.Marshal(st)
}

func provValidateInputs(in BuildInputs) error {
	if strings.TrimSpace(in.Version) == "" {
		return errors.New("provenance: empty version")
	}
	if !provCommitRe.MatchString(in.GitCommit) {
		return errors.New("provenance: git commit is not 40 lowercase hex characters")
	}
	if len(in.Subjects) == 0 {
		return errors.New("provenance: no subjects")
	}
	if strings.TrimSpace(in.GoVersion) == "" {
		return errors.New("provenance: empty Go version")
	}
	if err := provValidateTags(in.BuildTags); err != nil {
		return err
	}
	if in.StartedOn.IsZero() || in.FinishedOn.IsZero() {
		return errors.New("provenance: start and finish times are required")
	}
	if in.FinishedOn.Before(in.StartedOn) {
		return errors.New("provenance: finished before started")
	}
	return nil
}

func provValidateTags(tags []string) error {
	if len(tags) == 0 {
		return errors.New("provenance: empty build tags")
	}
	for _, tag := range tags {
		if strings.TrimSpace(tag) == "" {
			return errors.New("provenance: empty build tag")
		}
	}
	return nil
}

func provSubjects(files []NamedFile) ([]Subject, error) {
	subjects := make([]Subject, 0, len(files))
	for _, f := range files {
		sha, err := provHashNamed(f, "subject")
		if err != nil {
			return nil, err
		}
		subjects = append(subjects, Subject{Name: f.Name, Digest: map[string]string{"sha256": sha}})
	}
	return subjects, nil
}

func provDependencies(gitCommit string, materials []NamedFile) ([]ResourceDescriptor, error) {
	deps := []ResourceDescriptor{{
		Name:   "sigmashake-mono",
		Digest: map[string]string{"gitCommit": gitCommit},
	}}
	for _, f := range materials {
		sha, err := provHashNamed(f, "material")
		if err != nil {
			return nil, err
		}
		deps = append(deps, ResourceDescriptor{
			Name:        f.Name,
			Digest:      map[string]string{"sha256": sha},
			Annotations: provMaterialAnnotations(f.Path),
		})
	}
	return deps, nil
}

func provAppendOutputs(by []ResourceDescriptor, outputs []NamedFile) ([]ResourceDescriptor, error) {
	for _, f := range outputs {
		if strings.HasPrefix(f.Name, provSummaryPrefix) {
			return nil, fmt.Errorf("provenance: output %q uses the reserved summary prefix", f.Name)
		}
		sha, err := provHashNamed(f, "output")
		if err != nil {
			return nil, err
		}
		by = append(by, ResourceDescriptor{Name: f.Name, Digest: map[string]string{"sha256": sha}})
	}
	return by, nil
}

func BuildStatement(in BuildInputs) (Statement, error) {
	if err := provValidateInputs(in); err != nil {
		return Statement{}, err
	}
	subjects, err := provSubjects(in.Subjects)
	if err != nil {
		return Statement{}, err
	}
	deps, err := provDependencies(in.GitCommit, in.Materials)
	if err != nil {
		return Statement{}, err
	}
	by, err := provSummaryDescriptors(in.VulnSummaries, in.GoVersion)
	if err != nil {
		return Statement{}, err
	}
	if !provHasApp(by) {
		return Statement{}, errors.New("provenance: no " + provAppSummary + " vulnerability summary")
	}
	by, err = provAppendOutputs(by, in.Outputs)
	if err != nil {
		return Statement{}, err
	}

	dirty := in.SourceDirty
	started := in.StartedOn.UTC().Format(time.RFC3339)
	return Statement{
		Type:          InTotoStatementType,
		Subject:       subjects,
		PredicateType: SLSAProvenanceType,
		Predicate: Predicate{
			BuildDefinition: BuildDefinition{
				BuildType: BuildType,
				ExternalParameters: ExternalParameters{
					Version:    in.Version,
					Channel:    in.Channel,
					Platform:   in.Platform,
					Arch:       in.Arch,
					Obfuscated: in.Obfuscated,
					BuildTags:  append([]string{}, in.BuildTags...),
				},
				InternalParameters: InternalParameters{
					GoVersion:   in.GoVersion,
					WailsCLI:    provTrimWails(in.WailsCLI),
					SourceDirty: &dirty,
				},
				ResolvedDependencies: deps,
			},
			RunDetails: RunDetails{
				Builder: Builder{ID: BuilderID},
				Metadata: BuildMetadata{
					InvocationID: in.Version + "@" + started,
					StartedOn:    started,
					FinishedOn:   in.FinishedOn.UTC().Format(time.RFC3339),
				},
				Byproducts: by,
			},
		},
	}, nil
}

func CheckStatementForStage(stmtJSON []byte, tarballSHA256 string, summaries []NamedFile) error {
	st, err := provDecode(stmtJSON)
	if err != nil {
		return err
	}
	got, err := provCheckStatement(st, tarballSHA256)
	if err != nil {
		return err
	}
	want, err := provSummaryDescriptors(summaries, st.Predicate.BuildDefinition.InternalParameters.GoVersion)
	if err != nil {
		return err
	}
	if !provHasApp(want) {
		return errors.New("provenance: no " + provAppSummary + " vulnerability summary")
	}
	if len(want) != len(got) {
		return fmt.Errorf("provenance: statement records %d vulnerability summaries, %d given", len(got), len(want))
	}
	have := map[string]string{}
	for _, d := range got {
		have[d.Name] = d.Digest["sha256"]
	}
	for _, d := range want {
		if have[d.Name] != d.Digest["sha256"] {
			return fmt.Errorf("provenance: summary %s does not match the statement", d.Name)
		}
	}
	return nil
}

func VerifyProvenance(env Envelope, pubSPKIHex, tarballSHA256 string) (Statement, error) {
	body, err := OpenEnvelope(env, DSSEInTotoPayloadType, pubSPKIHex)
	if err != nil {
		return Statement{}, err
	}
	st, err := provDecode(body)
	if err != nil {
		return Statement{}, err
	}
	sums, err := provCheckStatement(st, tarballSHA256)
	if err != nil {
		return Statement{}, err
	}
	if !provHasApp(sums) {
		return Statement{}, errors.New("provenance: statement has no " + provAppSummary + " byproduct")
	}
	return st, nil
}

func provCheckHeader(st Statement) error {
	if st.Type != InTotoStatementType {
		return fmt.Errorf("provenance: _type %q is not %q", st.Type, InTotoStatementType)
	}
	if st.PredicateType != SLSAProvenanceType {
		return fmt.Errorf("provenance: predicateType %q is not %q", st.PredicateType, SLSAProvenanceType)
	}
	bd := st.Predicate.BuildDefinition
	if bd.BuildType != BuildType {
		return fmt.Errorf("provenance: buildType %q is not %q", bd.BuildType, BuildType)
	}
	if st.Predicate.RunDetails.Builder.ID != BuilderID {
		return fmt.Errorf("provenance: builder.id %q is not %q", st.Predicate.RunDetails.Builder.ID, BuilderID)
	}
	return nil
}

func provSubjectBinds(subjects []Subject, tarballSHA256 string) bool {
	for _, s := range subjects {
		if s.Digest["sha256"] == tarballSHA256 {
			return true
		}
	}
	return false
}

func provCheckInternal(ip InternalParameters) error {
	if ip.SourceDirty == nil {
		return errors.New("provenance: sourceDirty is absent")
	}
	if *ip.SourceDirty {
		return errors.New("provenance: the build came from a dirty source tree")
	}
	if strings.TrimSpace(ip.GoVersion) == "" {
		return errors.New("provenance: goVersion is absent")
	}
	return nil
}

func provCheckByproduct(d ResourceDescriptor, goVersion string) error {
	if !provSHARe.MatchString(d.Digest["sha256"]) {
		return fmt.Errorf("provenance: byproduct %s has no sha256 digest", d.Name)
	}
	if d.Annotations["verdict"] != VerdictPass {
		return fmt.Errorf("provenance: byproduct %s verdict is not pass", d.Name)
	}
	if d.Annotations["goVersion"] != goVersion {
		return fmt.Errorf("provenance: byproduct %s scanned another Go toolchain than the build", d.Name)
	}
	return nil
}

func provCheckStatement(st Statement, tarballSHA256 string) ([]ResourceDescriptor, error) {
	if !provSHARe.MatchString(tarballSHA256) {
		return nil, errors.New("provenance: tarball sha256 is not 64 lowercase hex characters")
	}
	if err := provCheckHeader(st); err != nil {
		return nil, err
	}
	if !provSubjectBinds(st.Subject, tarballSHA256) {
		return nil, errors.New("provenance: no subject binds this tarball")
	}
	ip := st.Predicate.BuildDefinition.InternalParameters
	if err := provCheckInternal(ip); err != nil {
		return nil, err
	}
	var sums []ResourceDescriptor
	seen := map[string]bool{}
	for _, d := range st.Predicate.RunDetails.Byproducts {
		if !strings.HasPrefix(d.Name, provSummaryPrefix) {
			continue
		}
		if seen[d.Name] {
			return nil, fmt.Errorf("provenance: duplicate byproduct %s", d.Name)
		}
		seen[d.Name] = true
		if err := provCheckByproduct(d, ip.GoVersion); err != nil {
			return nil, err
		}
		sums = append(sums, d)
	}
	if len(sums) == 0 {
		return nil, errors.New("provenance: statement records no vulnerability summary")
	}
	return sums, nil
}

func provDecode(data []byte) (Statement, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var st Statement
	if err := dec.Decode(&st); err != nil {
		return Statement{}, fmt.Errorf("provenance: decode statement: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Statement{}, errors.New("provenance: trailing data after statement")
	}
	return st, nil
}

func provSummaryDescriptors(files []NamedFile, wantGo string) ([]ResourceDescriptor, error) {
	if len(files) == 0 {
		return nil, errors.New("provenance: no vulnerability summaries: the build was not scanned")
	}
	out := make([]ResourceDescriptor, 0, len(files))
	seen := map[string]bool{}
	for _, f := range files {
		s, err := ReadSummary(f.Path)
		if err != nil {
			return nil, fmt.Errorf("provenance: summary %q: %w", f.Name, err)
		}
		if s.Verdict != VerdictPass {
			return nil, fmt.Errorf("provenance: summary %q verdict is %q, not pass", f.Name, s.Verdict)
		}
		if s.Target.Name == "" {
			return nil, fmt.Errorf("provenance: summary %q has no target name", f.Name)
		}
		if wantGo != "" && s.GoVersion != wantGo {
			return nil, fmt.Errorf("provenance: summary %q was scanned with %q, the build used %q", f.Name, s.GoVersion, wantGo)
		}
		name := provSummaryPrefix + s.Target.Name
		if seen[name] {
			return nil, fmt.Errorf("provenance: duplicate summary target %q", s.Target.Name)
		}
		seen[name] = true
		sha, err := FileSHA256(f.Path)
		if err != nil {
			return nil, fmt.Errorf("provenance: summary %q: %w", f.Name, err)
		}
		out = append(out, ResourceDescriptor{
			Name:   name,
			Digest: map[string]string{"sha256": sha},
			Annotations: map[string]string{
				"verdict":        s.Verdict,
				"target":         s.Target.Name,
				"goVersion":      s.GoVersion,
				"scannerVersion": s.ScannerVersion,
				"dbLastModified": s.DBLastModified,
			},
		})
	}
	return out, nil
}

func provHasApp(ds []ResourceDescriptor) bool {
	for _, d := range ds {
		if d.Name == provAppSummary {
			return true
		}
	}
	return false
}

func provHashNamed(f NamedFile, kind string) (string, error) {
	if strings.TrimSpace(f.Name) == "" {
		return "", fmt.Errorf("provenance: %s has no name", kind)
	}
	sha, err := FileSHA256(f.Path)
	if err != nil {
		return "", fmt.Errorf("provenance: %s %q: %w", kind, f.Name, err)
	}
	return sha, nil
}

func provMaterialAnnotations(path string) map[string]string {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return map[string]string{"goVersion": provUnknown, "mainModule": provUnknown}
	}
	mod := info.Main.Path
	if mod == "" {
		mod = info.Path
	}
	if mod == "" {
		mod = provUnknown
	}
	gv := info.GoVersion
	if gv == "" {
		gv = provUnknown
	}
	return map[string]string{"goVersion": gv, "mainModule": mod}
}

func provTrimWails(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > provWailsMax {
		s = string(r[:provWailsMax])
	}
	return s
}
