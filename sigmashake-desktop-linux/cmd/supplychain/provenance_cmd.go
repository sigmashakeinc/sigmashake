package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-desktop/internal/supplychain"
)

const (
	pvDefaultKid = "desktop-update-v1"
	pvMaxInput   = 1 << 20

	pvKeyEnv     = "DESKTOP_UPDATE_KEY_PATH"
	pvKeyDefault = ".sigmashake/keys/desktop-update.key"

	pvSummaryPrefix = "govulncheck-"
	pvRepoName      = "sigmashake-mono"
	pvVEXDocSuffix  = ".openvex.json"
	pvVEXSigSuffix  = ".sig.json"
	pvVEXContext    = "https://openvex.dev/ns/"
)

var (
	pvTokenRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
	pvNameRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	pvKidRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	pvSHARE   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type pvNamedList []supplychain.NamedFile

func (l *pvNamedList) String() string {
	parts := make([]string, 0, len(*l))
	for _, f := range *l {
		parts = append(parts, f.Name+"="+f.Path)
	}
	return strings.Join(parts, ",")
}

func (l *pvNamedList) Set(v string) error {
	name, path, ok := strings.Cut(v, "=")
	if !ok || path == "" || !pvNameRE.MatchString(name) {
		return errors.New("want name=path with name matching ^[A-Za-z0-9][A-Za-z0-9._-]*$")
	}
	*l = append(*l, supplychain.NamedFile{Name: name, Path: path})
	return nil
}

func pvFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

func pvUsage(stderr io.Writer, cmd, msg string) int {
	fmt.Fprintf(stderr, "%s: %s\n", cmd, msg)
	return 2
}

func pvRefuse(stderr io.Writer, cmd string, err error) int {
	fmt.Fprintf(stderr, "%s: REFUSED: %v\n", cmd, err)
	return 1
}

func pvReadRegular(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, pvMaxInput+1))
	if err != nil {
		return nil, err
	}
	if len(data) > pvMaxInput {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, pvMaxInput)
	}
	return data, nil
}

func pvWriteFile(path string, data []byte) error {
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%s exists and is not a regular file", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func pvLoadPinnedKey() (ed25519.PrivateKey, error) {
	path := os.Getenv(pvKeyEnv)
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, errors.New("cannot find the home directory; set " + pvKeyEnv)
		}
		path = filepath.Join(home, filepath.FromSlash(pvKeyDefault))
	}
	priv, err := supplychain.LoadEd25519PKCS8Hex(path)
	if err != nil {
		return nil, err
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("private key has no Ed25519 public key")
	}
	got, err := supplychain.PublicKeySPKIHex(pub)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(got, strings.TrimSpace(pinnedPubkeyHex)) {
		return nil, errors.New(pvKeyMismatch)
	}
	return priv, nil
}

const pvKeyMismatch = "key file does not match UPDATE_SIGNING_PUBKEY"

type pvStmtArgs struct {
	version, channel, platform, arch, tarball, immutable string
	commit, buildTags, goVersion, wailsCLI, startedOn    string
	out                                                  string
	sourceDirty, obfuscated                              bool
	materials, outputs, summaries                        pvNamedList
}

func pvStmtBind(fs *flag.FlagSet, a *pvStmtArgs) {
	fs.StringVar(&a.version, "version", "", "release version")
	fs.StringVar(&a.channel, "channel", "", "release channel")
	fs.StringVar(&a.platform, "platform", "", "platform")
	fs.StringVar(&a.arch, "arch", "", "architecture")
	fs.StringVar(&a.tarball, "tarball", "", "the built tarball")
	fs.StringVar(&a.immutable, "immutable-name", "", "immutable file name of the tarball")
	fs.StringVar(&a.commit, "git-commit", "", "40-hex git commit of the source")
	fs.BoolVar(&a.sourceDirty, "source-dirty", false, "the source tree was dirty")
	fs.BoolVar(&a.obfuscated, "obfuscated", false, "the build was obfuscated")
	fs.StringVar(&a.buildTags, "build-tags", "", "comma-separated build tags")
	fs.StringVar(&a.goVersion, "go-version", "", "Go toolchain of the build")
	fs.StringVar(&a.wailsCLI, "wails-cli", "", "Wails CLI version text")
	fs.Var(&a.materials, "material", "name=path of a bundled input (repeatable)")
	fs.Var(&a.outputs, "output", "name=path of a build output (repeatable)")
	fs.Var(&a.summaries, "vuln-summary", "name=path of a vulnerability summary (repeatable)")
	fs.StringVar(&a.startedOn, "started-on", "", "build start time (RFC3339)")
	fs.StringVar(&a.out, "out", "", "statement file to write")
}

func pvStmtCheck(a *pvStmtArgs) string {
	switch {
	case !pvTokenRE.MatchString(a.version):
		return "--version is required"
	case !pvTokenRE.MatchString(a.channel):
		return "--channel is required"
	case !pvTokenRE.MatchString(a.platform):
		return "--platform is required"
	case !pvTokenRE.MatchString(a.arch):
		return "--arch is required"
	case !pvTokenRE.MatchString(a.immutable):
		return "--immutable-name is required"
	case !pvTokenRE.MatchString(a.goVersion):
		return "--go-version is required"
	case !vcTagsRE.MatchString(a.buildTags):
		return "--build-tags is required and must match ^[a-z0-9_]+(,[a-z0-9_]+)*$"
	case a.tarball == "":
		return "--tarball is required"
	case a.out == "":
		return "--out is required"
	}
	return ""
}

func pvStmtInputs(a *pvStmtArgs, started time.Time) supplychain.BuildInputs {
	subjects := []supplychain.NamedFile{{Name: filepath.Base(a.tarball), Path: a.tarball}}
	if a.immutable != subjects[0].Name {
		subjects = append(subjects, supplychain.NamedFile{Name: a.immutable, Path: a.tarball})
	}
	return supplychain.BuildInputs{
		Version:       a.version,
		Channel:       a.channel,
		Platform:      a.platform,
		Arch:          a.arch,
		Subjects:      subjects,
		GitCommit:     a.commit,
		SourceDirty:   a.sourceDirty,
		Obfuscated:    a.obfuscated,
		BuildTags:     strings.Split(a.buildTags, ","),
		GoVersion:     a.goVersion,
		WailsCLI:      a.wailsCLI,
		Materials:     a.materials,
		Outputs:       a.outputs,
		VulnSummaries: a.summaries,
		StartedOn:     started,
		FinishedOn:    time.Now(),
	}
}

func pvStmtJSON(a *pvStmtArgs, started time.Time) ([]byte, error) {
	st, err := supplychain.BuildStatement(pvStmtInputs(a, started))
	if err != nil {
		return nil, err
	}
	return supplychain.MarshalStatement(st)
}

func runProvenanceStatement(args []string, stdout, stderr io.Writer) int {
	const cmd = "provenance-statement"
	var a pvStmtArgs
	fs := pvFlagSet(cmd, stderr)
	pvStmtBind(fs, &a)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		return pvUsage(stderr, cmd, "unexpected argument "+fs.Arg(0))
	}
	if msg := pvStmtCheck(&a); msg != "" {
		return pvUsage(stderr, cmd, msg)
	}
	started, err := time.Parse(time.RFC3339, a.startedOn)
	if err != nil {
		return pvUsage(stderr, cmd, "--started-on must be RFC3339")
	}
	data, err := pvStmtJSON(&a, started)
	if err != nil {
		return pvRefuse(stderr, cmd, err)
	}
	if err := pvWriteFile(a.out, append(data, '\n')); err != nil {
		return pvRefuse(stderr, cmd, err)
	}
	fmt.Fprintf(stdout, "%s: wrote %s (sourceDirty=%t)\n", cmd, a.out, a.sourceDirty)
	return 0
}

func pvSignedLine(statement, tarball string, summaries pvNamedList, kid string) ([]byte, error) {
	body, err := pvReadRegular(statement)
	if err != nil {
		return nil, err
	}
	sha, err := supplychain.FileSHA256(tarball)
	if err != nil {
		return nil, err
	}
	if err := supplychain.CheckStatementForStage(body, sha, summaries); err != nil {
		return nil, err
	}
	priv, err := pvLoadPinnedKey()
	if err != nil {
		return nil, err
	}
	env := supplychain.SignEnvelope(supplychain.DSSEInTotoPayloadType, body, priv, kid)
	if _, err := supplychain.OpenEnvelope(env, supplychain.DSSEInTotoPayloadType, pinnedPubkeyHex); err != nil {
		return nil, err
	}
	return json.Marshal(env)
}

func runProvenanceSign(args []string, stdout, stderr io.Writer) int {
	const cmd = "provenance-sign"
	var statement, tarball, out, kid string
	var summaries pvNamedList
	fs := pvFlagSet(cmd, stderr)
	fs.StringVar(&statement, "statement", "", "statement file from provenance-statement")
	fs.StringVar(&tarball, "tarball", "", "the tarball the statement describes")
	fs.Var(&summaries, "vuln-summary", "name=path of a vulnerability summary (repeatable)")
	fs.StringVar(&out, "out", "", "envelope file to write")
	fs.StringVar(&kid, "kid", pvDefaultKid, "key id recorded in the signature")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	switch {
	case fs.NArg() != 0:
		return pvUsage(stderr, cmd, "unexpected argument "+fs.Arg(0))
	case statement == "":
		return pvUsage(stderr, cmd, "--statement is required")
	case tarball == "":
		return pvUsage(stderr, cmd, "--tarball is required")
	case out == "":
		return pvUsage(stderr, cmd, "--out is required")
	case !pvKidRE.MatchString(kid):
		return pvUsage(stderr, cmd, "--kid must match ^[a-z0-9][a-z0-9._-]*$")
	}

	line, err := pvSignedLine(statement, tarball, summaries, kid)
	if err != nil {
		return pvRefuse(stderr, cmd, err)
	}
	if err := pvWriteFile(out, append(line, '\n')); err != nil {
		return pvRefuse(stderr, cmd, err)
	}
	fmt.Fprintf(stdout, "%s: wrote %s (kid %s)\n", cmd, out, kid)
	return 0
}

func runProvenanceVerify(args []string, stdout, stderr io.Writer) int {
	const cmd = "provenance-verify"
	var envelope, tarball, sha string
	fs := pvFlagSet(cmd, stderr)
	fs.StringVar(&envelope, "envelope", "", "envelope file (.intoto.jsonl)")
	fs.StringVar(&tarball, "tarball", "", "tarball whose digest the provenance must bind")
	fs.StringVar(&sha, "sha256", "", "sha256 the provenance must bind (instead of --tarball)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	switch {
	case fs.NArg() != 0:
		return pvUsage(stderr, cmd, "unexpected argument "+fs.Arg(0))
	case envelope == "":
		return pvUsage(stderr, cmd, "--envelope is required")
	case (tarball == "") == (sha == ""):
		return pvUsage(stderr, cmd, "exactly one of --tarball or --sha256 is required")
	case sha != "" && !pvSHARE.MatchString(sha):
		return pvUsage(stderr, cmd, "--sha256 must be 64 lowercase hex characters")
	}
	if tarball != "" {
		got, err := supplychain.FileSHA256(tarball)
		if err != nil {
			return pvRefuse(stderr, cmd, err)
		}
		sha = got
	}
	st, err := pvVerifyEnvelope(envelope, sha)
	if err != nil {
		fmt.Fprintf(stderr, "%s: FAIL: %v\n", cmd, err)
		return 1
	}
	pvReportStatement(stdout, st)
	return 0
}

func pvVerifyEnvelope(envelope, sha string) (supplychain.Statement, error) {
	raw, err := pvReadRegular(envelope)
	if err != nil {
		return supplychain.Statement{}, err
	}
	env, err := supplychain.ReadEnvelope(bytes.NewReader(raw))
	if err != nil {
		return supplychain.Statement{}, err
	}
	return supplychain.VerifyProvenance(env, pinnedPubkeyHex, sha)
}

func pvReportStatement(w io.Writer, st supplychain.Statement) {
	bd := st.Predicate.BuildDefinition
	commit := "unknown"
	for _, d := range bd.ResolvedDependencies {
		if d.Name == pvRepoName && d.Digest["gitCommit"] != "" {
			commit = d.Digest["gitCommit"]
		}
	}
	dirty := "unknown"
	if bd.InternalParameters.SourceDirty != nil {
		dirty = fmt.Sprintf("%t", *bd.InternalParameters.SourceDirty)
	}
	fmt.Fprintln(w, "provenance-verify: OK")
	for _, s := range st.Subject {
		fmt.Fprintf(w, "subject: %s sha256=%s\n", s.Name, s.Digest["sha256"])
	}
	fmt.Fprintf(w, "commit: %s\n", commit)
	fmt.Fprintf(w, "sourceDirty: %s\n", dirty)
	fmt.Fprintf(w, "builder: %s\n", st.Predicate.RunDetails.Builder.ID)
	fmt.Fprintf(w, "goVersion: %s\n", bd.InternalParameters.GoVersion)
	for _, d := range st.Predicate.RunDetails.Byproducts {
		if strings.HasPrefix(d.Name, pvSummaryPrefix) {
			fmt.Fprintf(w, "summary: %s verdict=%s goVersion=%s\n", d.Name, d.Annotations["verdict"], d.Annotations["goVersion"])
		}
	}
}

type pvVEXDoc struct {
	Context    string `json:"@context"`
	Timestamp  string `json:"timestamp"`
	Statements []struct {
		Vulnerability struct {
			Name    string   `json:"name"`
			Aliases []string `json:"aliases"`
		} `json:"vulnerability"`
		Products        []supplychain.VEXProduct `json:"products"`
		Status          string                   `json:"status"`
		Justification   string                   `json:"justification"`
		ImpactStatement string                   `json:"impact_statement"`
		Timestamp       string                   `json:"timestamp"`
	} `json:"statements"`
}

func pvCheckVEX(name string, body []byte) error {
	var doc pvVEXDoc
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&doc); err != nil {
		return fmt.Errorf("parse %s: %w", name, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("%s has data after the JSON document", name)
	}
	if !strings.HasPrefix(doc.Context, pvVEXContext) {
		return fmt.Errorf("%s has no OpenVEX @context", name)
	}
	if len(doc.Statements) == 0 {
		return fmt.Errorf("%s has no statements", name)
	}
	now := time.Now()
	for _, s := range doc.Statements {
		st := supplychain.VEXStatement{
			Name:            s.Vulnerability.Name,
			Aliases:         s.Vulnerability.Aliases,
			Products:        s.Products,
			Status:          s.Status,
			Justification:   s.Justification,
			ImpactStatement: s.ImpactStatement,
			Timestamp:       s.Timestamp,
			DocTimestamp:    doc.Timestamp,
			File:            name,
		}
		if err := supplychain.ValidateVEXStatement(st, now); err != nil {
			return fmt.Errorf("%s %q: %w", name, st.Name, err)
		}
	}
	return nil
}

func pvVEXSignedLine(vexPath, kid string) ([]byte, error) {
	body, err := pvReadRegular(vexPath)
	if err != nil {
		return nil, err
	}
	if err := pvCheckVEX(filepath.Base(vexPath), body); err != nil {
		return nil, err
	}
	priv, err := pvLoadPinnedKey()
	if err != nil {
		return nil, err
	}
	sig := supplychain.SignDetached(supplychain.VEXPayloadType, body, priv, kid)
	if err := supplychain.VerifyDetached(sig, supplychain.VEXPayloadType, body, pinnedPubkeyHex); err != nil {
		return nil, err
	}
	return json.Marshal(sig)
}

func runVEXSign(args []string, stdout, stderr io.Writer) int {
	const cmd = "vex-sign"
	var vexPath, kid string
	fs := pvFlagSet(cmd, stderr)
	fs.StringVar(&vexPath, "vex", "", "VEX file (<name>.openvex.json)")
	fs.StringVar(&kid, "kid", pvDefaultKid, "key id recorded in the signature")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	switch {
	case fs.NArg() != 0:
		return pvUsage(stderr, cmd, "unexpected argument "+fs.Arg(0))
	case vexPath == "":
		return pvUsage(stderr, cmd, "--vex is required")
	case !strings.HasSuffix(filepath.Base(vexPath), pvVEXDocSuffix):
		return pvUsage(stderr, cmd, "--vex must be a file named *"+pvVEXDocSuffix)
	case !pvKidRE.MatchString(kid):
		return pvUsage(stderr, cmd, "--kid must match ^[a-z0-9][a-z0-9._-]*$")
	}

	line, err := pvVEXSignedLine(vexPath, kid)
	if err != nil {
		return pvRefuse(stderr, cmd, err)
	}
	sigPath := vexPath + pvVEXSigSuffix
	if err := pvWriteFile(sigPath, append(line, '\n')); err != nil {
		return pvRefuse(stderr, cmd, err)
	}
	fmt.Fprintf(stdout, "%s: wrote %s (kid %s)\n", cmd, sigPath, kid)
	return 0
}
