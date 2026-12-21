package synchash

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

var gitPipeWaitDelay = 500 * time.Millisecond

const (
	OutputPrefix = "ssg-sync-source-v1-sha256:"

	MaxCandidateFiles   = 4096
	MaxSourceBytes      = 8 * 1024 * 1024
	MaxTotalSourceBytes = 64 * 1024 * 1024

	syncHashTimeout      = 20 * time.Second
	maxGitStderrBytes    = 8 * 1024
	maxRootOutputBytes   = 64 * 1024
	maxOIDOutputBytes    = 256
	maxConfigOutputBytes = 256 * 1024
	maxTreeOutputBytes   = 16 * 1024 * 1024
	maxTreePathBytes     = 16 * 1024
	maxBatchHeaderBytes  = 256
	maxBatchRawBytes     = 2 * MaxTotalSourceBytes

	detailCutMark      = "...[cut]"
	maxDetailPathBytes = 1024
	maxDetailMsgBytes  = 512

	policyRoot     = ".sigmashake/rules"
	policyPrefix   = policyRoot + "/"
	reservedPolicy = policyPrefix + "autopilot.rules"
)

type Code string

const (
	CodeGitUnavailable          Code = "git_unavailable"
	CodeRepositoryUnavailable   Code = "repository_unavailable"
	CodeMissingRoot             Code = "missing_root"
	CodeInvalidTree             Code = "invalid_tree"
	CodeInvalidPath             Code = "invalid_path"
	CodeUnsafeEntry             Code = "unsafe_entry"
	CodeUnreadable              Code = "unreadable"
	CodeInvalidUTF8             Code = "invalid_utf8"
	CodeInvalidSyntax           Code = "invalid_syntax"
	CodeDuplicatePath           Code = "duplicate_path"
	CodeDuplicateID             Code = "duplicate_id"
	CodeEmptyCorpus             Code = "empty_corpus"
	CodeSizeLimit               Code = "size_limit"
	CodeTimeout                 Code = "timeout"
	CodeExecError               Code = "exec_error"
	CodePartialCloneUnsupported Code = "partial_clone_unsupported"
)

type Error struct {
	Code   Code
	Detail string
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Detail == "" {
		return "ssg-sync-error:" + string(e.Code)
	}
	return "ssg-sync-error:" + string(e.Code) + ": " + e.Detail
}

func syncError(code Code, detail string) *Error {
	return &Error{Code: code, Detail: detail}
}

func Marker(err error) string {
	var typed *Error
	if errors.As(err, &typed) {
		return typed.Error()
	}
	return syncError(CodeExecError, "sync source probe failed").Error()
}

type treeEntry struct {
	mode string
	typ  string
	oid  string
	size uint64
	path string
}

type corpusFile struct {
	path   string
	source []byte
}

type blobData struct {
	rawSize uint64
	source  []byte
}

type commandRequest struct {
	exe         string
	dir         string
	args        []string
	env         []string
	stdoutLimit int
	stderrLimit int
}

type commandResult struct {
	stdout   []byte
	stderr   []byte
	exitCode int
	overflow bool
	err      error
}

type dependencies struct {
	lookPath func(string) (string, error)
	environ  func() []string
	run      func(context.Context, commandRequest) commandResult
	batch    func(context.Context, commandRequest, []treeEntry) ([]blobData, error)
}

func defaultDependencies() dependencies {
	return dependencies{
		lookPath: exec.LookPath,
		environ:  os.Environ,
		run:      runBoundedCommand,
		batch:    readBlobBatch,
	}
}

func Compute(ctx context.Context, cwd string) (string, error) {
	return computeWithDependencies(ctx, cwd, defaultDependencies())
}

func computeWithDependencies(parent context.Context, cwd string, deps dependencies) (string, error) {
	ctx, cancel := context.WithTimeout(parent, syncHashTimeout)
	defer cancel()

	gitPath, err := resolveGitPath(deps)
	if err != nil {
		return "", err
	}
	requested, err := resolveRequestedPath(cwd)
	if err != nil {
		return "", err
	}
	env := sanitizedGitEnvironment(deps.environ())

	invoke := func(repo string, stdoutLimit int, args ...string) commandResult {
		fullArgs := make([]string, 0, len(args)+3)
		fullArgs = append(fullArgs, "--no-replace-objects", "-C", repo)
		fullArgs = append(fullArgs, args...)
		return deps.run(ctx, commandRequest{
			exe: gitPath, dir: repo, args: fullArgs, env: env,
			stdoutLimit: stdoutLimit, stderrLimit: maxGitStderrBytes,
		})
	}

	repoRoot, err := resolveRepoRoot(ctx, invoke, requested)
	if err != nil {
		return "", err
	}

	partial, err := inspectPartialRepository(ctx, repoRoot, invoke)
	if err != nil {
		return "", err
	}
	if partial {
		return "", syncError(CodePartialCloneUnsupported, "partial or promisor repositories are unsupported")
	}

	commitOID, err := captureCommit(ctx, invoke, repoRoot)
	if err != nil {
		return "", err
	}
	entries, err := readPolicyEntries(ctx, invoke, repoRoot, commitOID)
	if err != nil {
		return "", err
	}

	batchArgs := []string{"--no-replace-objects", "-C", repoRoot, "cat-file", "--batch"}
	blobs, err := readPolicyBlobs(ctx, deps, commandRequest{
		exe: gitPath, dir: repoRoot, args: batchArgs, env: env,
		stderrLimit: maxGitStderrBytes,
	}, entries)
	if err != nil {
		return "", err
	}

	corpus, err := validateCorpus(entries, blobs)
	if err != nil {
		return "", err
	}
	return OutputPrefix + hashCorpus(corpus), nil
}

func readPolicyBlobs(ctx context.Context, deps dependencies, req commandRequest, entries []treeEntry) ([]blobData, error) {
	blobs, err := deps.batch(ctx, req, entries)
	if err != nil {
		if ctx.Err() != nil {
			return nil, syncError(CodeTimeout, "Git object read timed out")
		}
		return nil, typedOrSyncError(err, CodeExecError, "Git object reader failed")
	}
	return blobs, nil
}

func resolveRequestedPath(cwd string) (string, error) {
	requested, err := filepath.Abs(cwd)
	if err != nil || !filepath.IsAbs(requested) {
		return "", syncError(CodeRepositoryUnavailable, "requested repository path is unavailable")
	}
	return requested, nil
}

type gitInvoker = func(repo string, stdoutLimit int, args ...string) commandResult

func resolveGitPath(deps dependencies) (string, error) {
	gitPath, err := deps.lookPath("git")
	if err != nil || gitPath == "" {
		return "", syncError(CodeGitUnavailable, "Git executable was not found")
	}
	gitPath, err = filepath.Abs(gitPath)
	if err != nil || !filepath.IsAbs(gitPath) {
		return "", syncError(CodeGitUnavailable, "Git executable could not be resolved absolutely")
	}
	return gitPath, nil
}

func resolveRepoRoot(ctx context.Context, invoke gitInvoker, requested string) (string, error) {
	rootResult := invoke(requested, maxRootOutputBytes, "rev-parse", "--show-toplevel")
	if err := commandFailure(ctx, rootResult, CodeRepositoryUnavailable, "repository root could not be resolved"); err != nil {
		return "", err
	}
	repoRoot, ok := oneGitLine(rootResult.stdout)
	if !ok || !utf8.ValidString(repoRoot) || !filepath.IsAbs(repoRoot) {
		return "", syncError(CodeRepositoryUnavailable, "repository root output was invalid")
	}
	return repoRoot, nil
}

func captureCommit(ctx context.Context, invoke gitInvoker, repoRoot string) (string, error) {
	oidResult := invoke(repoRoot, maxOIDOutputBytes, "rev-parse", "--verify", "HEAD^{commit}")
	if err := commandFailure(ctx, oidResult, CodeRepositoryUnavailable, "repository commit could not be captured"); err != nil {
		return "", err
	}
	commitOID, ok := oneGitLine(oidResult.stdout)
	if !ok || !validOID(commitOID) {
		return "", syncError(CodeInvalidTree, "captured commit object ID was invalid")
	}
	return commitOID, nil
}

func readPolicyEntries(ctx context.Context, invoke gitInvoker, repoRoot, commitOID string) ([]treeEntry, error) {
	rootTreeResult := invoke(repoRoot, maxRootOutputBytes,
		"ls-tree", "-z", "--full-tree", commitOID, "--", policyRoot)
	if err := commandFailure(ctx, rootTreeResult, CodeInvalidTree, "policy root tree could not be read"); err != nil {
		return nil, err
	}
	if err := validatePolicyRoot(rootTreeResult.stdout); err != nil {
		return nil, err
	}

	treeResult := invoke(repoRoot, maxTreeOutputBytes,
		"ls-tree", "-r", "-z", "-l", "--full-tree", commitOID, "--", policyRoot)
	if err := commandFailure(ctx, treeResult, CodeInvalidTree, "policy tree could not be enumerated"); err != nil {
		return nil, err
	}
	entries, err := parseRecursiveTree(treeResult.stdout)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, syncError(CodeEmptyCorpus, "committed policy corpus has no rule sources")
	}

	var minimumNormalized uint64
	for _, entry := range entries {
		minimumNormalized += (entry.size + 1) / 2
		if minimumNormalized > MaxTotalSourceBytes {
			return nil, syncError(CodeSizeLimit, "committed policy corpus exceeds the total source limit")
		}
	}
	return entries, nil
}

func inspectPartialRepository(ctx context.Context, repoRoot string, invoke func(string, int, ...string) commandResult) (bool, error) {
	extension := invoke(repoRoot, maxConfigOutputBytes,
		"config", "--local", "--no-includes", "--get", "extensions.partialClone")
	if err := configProbeFailure(ctx, extension); err != nil {
		return false, err
	}
	if extension.exitCode == 0 && extension.err == nil {
		return true, nil
	}
	if extension.exitCode != 1 {
		return false, syncError(CodeRepositoryUnavailable, "partial-clone configuration could not be inspected")
	}

	promisor := invoke(repoRoot, maxConfigOutputBytes,
		"config", "--local", "--no-includes", "--type=bool", "--get-regexp", `^remote\..*\.promisor$`)
	if err := configProbeFailure(ctx, promisor); err != nil {
		return false, err
	}
	if promisor.exitCode == 1 {
		return false, nil
	}
	if promisor.exitCode != 0 || promisor.err != nil {
		return false, syncError(CodeRepositoryUnavailable, "promisor configuration could not be inspected")
	}
	return promisorOutputIsPartial(promisor.stdout)
}

func configProbeFailure(ctx context.Context, result commandResult) error {
	if ctx.Err() != nil {
		return syncError(CodeTimeout, "Git configuration inspection timed out")
	}
	if result.overflow {
		return syncError(CodeSizeLimit, "Git configuration output exceeded its limit")
	}
	return nil
}

func promisorOutputIsPartial(stdout []byte) (bool, error) {
	lines := bytes.Split(bytes.TrimSuffix(stdout, []byte{'\n'}), []byte{'\n'})
	for _, line := range lines {
		fields := bytes.Fields(line)
		if len(fields) != 2 {
			return false, syncError(CodeRepositoryUnavailable, "promisor configuration output was invalid")
		}
		switch strings.ToLower(string(fields[1])) {
		case "true":
			return true, nil
		case "false":
		default:
			return false, syncError(CodeRepositoryUnavailable, "promisor configuration value was invalid")
		}
	}
	return false, nil
}

func commandFailure(ctx context.Context, result commandResult, code Code, detail string) error {
	if ctx.Err() != nil {
		return syncError(CodeTimeout, detail)
	}
	if result.overflow {
		return syncError(CodeSizeLimit, detail)
	}
	if result.err != nil || result.exitCode != 0 {
		return syncError(code, detail)
	}
	return nil
}

func oneGitLine(raw []byte) (string, bool) {
	if bytes.IndexByte(raw, 0) >= 0 {
		return "", false
	}
	raw = bytes.TrimSuffix(raw, []byte{'\n'})
	raw = bytes.TrimSuffix(raw, []byte{'\r'})
	if len(raw) == 0 || bytes.IndexAny(raw, "\r\n") >= 0 {
		return "", false
	}
	return string(raw), true
}

func validOID(oid string) bool {
	if len(oid) != 40 && len(oid) != 64 {
		return false
	}
	for i := range len(oid) {
		c := oid[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func validatePolicyRoot(raw []byte) error {
	if len(raw) == 0 {
		return syncError(CodeMissingRoot, "committed policy root is missing")
	}
	records, err := splitNULRecords(raw)
	if err != nil || len(records) != 1 {
		return syncError(CodeInvalidTree, "policy root tree record was invalid")
	}
	entry, err := parseTreeRecord(records[0], false)
	if err != nil {
		return err
	}
	if entry.path != policyRoot {
		return syncError(CodeInvalidPath, "policy root path was invalid")
	}
	if entry.mode != "040000" || entry.typ != "tree" {
		return syncError(CodeUnsafeEntry, "policy root is not a regular Git tree")
	}
	return nil
}

func parseRecursiveTree(raw []byte) ([]treeEntry, error) {
	records, err := splitNULRecords(raw)
	if err != nil {
		return nil, syncError(CodeInvalidTree, "policy tree listing was truncated")
	}
	scan := &treeScan{
		seenPath:   make(map[string]struct{}, len(records)),
		seenFold:   make(map[string]string, len(records)),
		candidates: make([]treeEntry, 0, min(len(records), MaxCandidateFiles)),
	}

	for _, record := range records {
		if err := scan.addRecord(record); err != nil {
			return nil, err
		}
	}

	candidates := scan.candidates
	sort.Slice(candidates, func(i, j int) bool {
		return bytes.Compare([]byte(candidates[i].path), []byte(candidates[j].path)) < 0
	})
	return candidates, nil
}

type treeScan struct {
	seenPath   map[string]struct{}
	seenFold   map[string]string
	candidates []treeEntry
}

func (s *treeScan) addRecord(record []byte) error {
	entry, err := parseTreeRecord(record, true)
	if err != nil {
		return err
	}
	if err := validateTreePath(entry.path); err != nil {
		return err
	}
	if err := s.noteUnique(entry.path); err != nil {
		return err
	}
	if err := checkRegularBlob(entry); err != nil {
		return err
	}
	if entry.path == reservedPolicy || !strings.HasSuffix(entry.path, ".rules") {
		return nil
	}
	if entry.size > MaxSourceBytes {
		return syncError(CodeSizeLimit, "policy source exceeds the per-file limit")
	}
	if len(s.candidates) == MaxCandidateFiles {
		return syncError(CodeSizeLimit, "policy corpus exceeds the file-count limit")
	}
	s.candidates = append(s.candidates, entry)
	return nil
}

func checkRegularBlob(entry treeEntry) error {
	if entry.mode != "100644" && entry.mode != "100755" {
		return syncError(CodeUnsafeEntry, "policy tree contains a non-regular entry")
	}
	if entry.typ != "blob" {
		return syncError(CodeUnsafeEntry, "policy tree entry is not a blob")
	}
	return nil
}

func (s *treeScan) noteUnique(path string) error {
	if _, exists := s.seenPath[path]; exists {
		return syncError(CodeDuplicatePath, "policy tree contains a duplicate path")
	}
	s.seenPath[path] = struct{}{}
	folded := simpleFoldKey(path)
	if previous, exists := s.seenFold[folded]; exists && previous != path {
		return syncError(CodeDuplicatePath, "policy tree contains a Unicode case-fold collision")
	}
	s.seenFold[folded] = path
	return nil
}

func splitNULRecords(raw []byte) ([][]byte, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if raw[len(raw)-1] != 0 {
		return nil, io.ErrUnexpectedEOF
	}
	parts := bytes.Split(raw[:len(raw)-1], []byte{0})
	for _, part := range parts {
		if len(part) == 0 {
			return nil, errors.New("empty tree record")
		}
	}
	return parts, nil
}

func parseTreeRecord(record []byte, withSize bool) (treeEntry, error) {
	tab := bytes.IndexByte(record, '\t')
	if tab <= 0 || tab == len(record)-1 {
		return treeEntry{}, syncError(CodeInvalidTree, "policy tree record framing was invalid")
	}
	header := bytes.Fields(record[:tab])
	wantFields := 3
	if withSize {
		wantFields = 4
	}
	if len(header) != wantFields {
		return treeEntry{}, syncError(CodeInvalidTree, "policy tree record header was invalid")
	}
	entry := treeEntry{
		mode: string(header[0]), typ: string(header[1]), oid: string(header[2]),
		path: string(record[tab+1:]),
	}
	if !validOID(entry.oid) {
		return treeEntry{}, syncError(CodeInvalidTree, "policy tree object ID was invalid")
	}
	if withSize {
		size, err := parseTreeSize(header[3])
		if err != nil {
			return treeEntry{}, err
		}
		entry.size = size
	}
	return entry, nil
}

func parseTreeSize(field []byte) (uint64, error) {
	if len(field) == 0 {
		return 0, syncError(CodeInvalidTree, "policy tree object size was invalid")
	}
	for _, c := range field {
		if c < '0' || c > '9' {
			return 0, syncError(CodeUnsafeEntry, "policy tree contains an unsized non-blob entry")
		}
	}
	size, err := strconv.ParseUint(string(field), 10, 64)
	if err != nil {
		return 0, syncError(CodeSizeLimit, "policy tree object size exceeded its bound")
	}
	return size, nil
}

func validateTreePath(path string) error {
	if err := validateTreePathForm(path); err != nil {
		return err
	}
	return validateTreePathParts(path)
}

func validateTreePathForm(path string) error {
	if !utf8.ValidString(path) {
		return syncError(CodeInvalidUTF8, "policy tree path is not valid UTF-8")
	}
	if len(path) > maxTreePathBytes {
		return syncError(CodeSizeLimit, "policy tree path exceeds its limit")
	}
	if strings.ContainsRune(path, '\\') || strings.ContainsRune(path, 0) || strings.HasPrefix(path, "/") {
		return syncError(CodeInvalidPath, "policy tree path uses an unsafe form")
	}
	if !strings.HasPrefix(path, policyPrefix) {
		return syncError(CodeInvalidPath, "policy tree path escaped the policy root")
	}
	return nil
}

func validateTreePathParts(path string) error {
	parts := strings.Split(path, "/")
	if len(parts) < 3 || parts[0] != ".sigmashake" || parts[1] != "rules" {
		return syncError(CodeInvalidPath, "policy tree path escaped the policy root")
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return syncError(CodeInvalidPath, "policy tree path contains an unsafe component")
		}
	}
	return nil
}

func simpleFoldKey(value string) string {
	var b strings.Builder
	for _, r := range value {
		minimum := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			if next < minimum {
				minimum = next
			}
		}
		b.WriteRune(minimum)
	}
	return b.String()
}

func validateCorpus(entries []treeEntry, blobs []blobData) ([]corpusFile, error) {
	return validateCorpusWithLimit(entries, blobs, MaxTotalSourceBytes)
}

func validateCorpusWithLimit(entries []treeEntry, blobs []blobData, totalLimit int) ([]corpusFile, error) {
	if len(entries) == 0 || len(entries) != len(blobs) {
		return nil, syncError(CodeUnreadable, "Git blob batch did not match the policy tree")
	}
	corpus := make([]corpusFile, 0, len(entries))
	seenIDs := make(map[string]struct{})
	total := 0
	gatingRules := 0
	for i, entry := range entries {
		blob := blobs[i]
		if err := checkCorpusBlob(entry, blob, total, totalLimit); err != nil {
			return nil, err
		}
		total += len(blob.source)

		gating, err := countGatingRules(entry, blob, seenIDs)
		if err != nil {
			return nil, err
		}
		gatingRules += gating
		corpus = append(corpus, corpusFile{path: entry.path, source: blob.source})
	}
	if gatingRules == 0 {
		return nil, syncError(CodeEmptyCorpus, "policy corpus has no non-ambient gating rules")
	}
	return corpus, nil
}

func checkCorpusBlob(entry treeEntry, blob blobData, total, totalLimit int) error {
	if blob.rawSize != entry.size {
		return syncError(CodeUnreadable, "Git blob size did not match the policy tree")
	}
	if !utf8.Valid(blob.source) {
		return syncError(CodeInvalidUTF8, "policy source is not valid UTF-8")
	}
	if totalLimit < total || len(blob.source) > MaxSourceBytes || len(blob.source) > totalLimit-total {
		return syncError(CodeSizeLimit, "normalized policy corpus exceeds its source limit")
	}
	return nil
}

func countGatingRules(entry treeEntry, blob blobData, seenIDs map[string]struct{}) (int, error) {
	parsed, err := rules.ParseRulesTextStrict(string(blob.source), entry.path)
	if err != nil {
		var limitErr *rules.ParseLimitError
		if errors.As(err, &limitErr) {
			return 0, syncError(CodeSizeLimit, "policy source exceeded the strict parser allocation limit")
		}
		return 0, syncError(CodeInvalidSyntax, strictSyntaxDetail(entry.path, err))
	}
	gating := 0
	for _, rule := range parsed {
		if _, exists := seenIDs[rule.ID]; exists {
			return 0, syncError(CodeDuplicateID, "policy corpus contains a duplicate rule ID")
		}
		seenIDs[rule.ID] = struct{}{}
		if !rule.Ambient {
			gating++
		}
	}
	return gating, nil
}

func strictSyntaxDetail(path string, err error) string {
	detail := "policy source failed strict syntax validation: " + capDetail(syncDetailText(path), maxDetailPathBytes)
	ruleErr := rules.AsRuleError(err)
	if ruleErr.Line > 0 {
		detail += ":" + strconv.Itoa(ruleErr.Line)
	}
	if ruleErr.Message != "" {
		detail += ": " + capDetail(syncDetailText(ruleErr.Message), maxDetailMsgBytes)
	}
	return detail
}

func capDetail(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + detailCutMark
}

func syncDetailText(detail string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, detail)
}

func hashCorpus(corpus []corpusFile) string {
	sorted := append([]corpusFile(nil), corpus...)
	sort.Slice(sorted, func(i, j int) bool {
		return bytes.Compare([]byte(sorted[i].path), []byte(sorted[j].path)) < 0
	})
	h := sha256.New()
	writeFrame(h, 0x01, []byte("com.sigmashake.ssg.allowlist.sync-source"))
	var version [4]byte
	binary.BigEndian.PutUint32(version[:], 1)
	writeFrame(h, 0x02, version[:])
	var count [8]byte
	binary.BigEndian.PutUint64(count[:], uint64(len(sorted)))
	writeFrame(h, 0x03, count[:])
	for _, file := range sorted {
		writeFrame(h, 0x10, []byte(file.path))
		writeFrame(h, 0x11, file.source)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func writeFrame(h hash.Hash, tag byte, payload []byte) {
	_, _ = h.Write([]byte{tag})
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(payload)))
	_, _ = h.Write(length[:])
	_, _ = h.Write(payload)
}

func sanitizedGitEnvironment(ambient []string) []string {
	clean := make([]string, 0, len(ambient)+5)
	for _, item := range ambient {
		key, _, _ := strings.Cut(item, "=")
		upper := strings.ToUpper(key)
		if strings.HasPrefix(upper, "GIT_") || strings.EqualFold(key, "LC_ALL") {
			continue
		}
		clean = append(clean, item)
	}
	clean = append(clean,
		"GIT_NO_REPLACE_OBJECTS=1",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"LC_ALL=C",
	)
	return clean
}

type cappedBuffer struct {
	mu       sync.Mutex
	limit    int
	data     []byte
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - len(b.data)
	if remaining > 0 {
		take := min(remaining, len(p))
		b.data = append(b.data, p[:take]...)
	}
	if len(p) > remaining {
		b.overflow = true
	}
	return len(p), nil
}

func (b *cappedBuffer) snapshot() ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.data...), b.overflow
}

func runBoundedCommand(ctx context.Context, req commandRequest) commandResult {
	cmd := exec.CommandContext(ctx, req.exe, req.args...)
	winhide.Hide(cmd)
	cmd.WaitDelay = gitPipeWaitDelay
	cmd.Dir = req.dir
	cmd.Env = append([]string(nil), req.env...)
	stdout := &cappedBuffer{limit: req.stdoutLimit}
	stderr := &cappedBuffer{limit: req.stderrLimit}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	out, outOverflow := stdout.snapshot()
	errOut, errOverflow := stderr.snapshot()
	exitCode := -1
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}
	return commandResult{
		stdout: out, stderr: errOut, exitCode: exitCode,
		overflow: outOverflow || errOverflow, err: err,
	}
}

func readBlobBatch(ctx context.Context, req commandRequest, entries []treeEntry) ([]blobData, error) {
	if err := checkDeclaredRaw(entries); err != nil {
		return nil, err
	}
	batch, watchDone, err := startBlobBatch(ctx, req)
	if err != nil {
		return nil, err
	}
	defer close(watchDone)

	blobs, err := batch.readBlobs(ctx, entries)
	if err != nil {
		return nil, err
	}
	if err := batch.finish(ctx); err != nil {
		return nil, err
	}
	return blobs, nil
}

func checkDeclaredRaw(entries []treeEntry) error {
	var declaredRaw uint64
	for _, entry := range entries {
		if entry.size > MaxSourceBytes {
			return syncError(CodeSizeLimit, "policy source exceeds the per-file limit")
		}
		declaredRaw += entry.size
		if declaredRaw > maxBatchRawBytes {
			return syncError(CodeSizeLimit, "Git blob batch exceeds its allocation limit")
		}
	}
	return nil
}

type blobBatch struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr *cappedBuffer
	reader *bufio.Reader
}

func startBlobBatch(ctx context.Context, req commandRequest) (*blobBatch, chan struct{}, error) {
	cmd := exec.CommandContext(ctx, req.exe, req.args...)
	winhide.Hide(cmd)
	cmd.WaitDelay = gitPipeWaitDelay
	cmd.Dir = req.dir
	cmd.Env = append([]string(nil), req.env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, syncError(CodeExecError, "Git object reader stdin was unavailable")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, syncError(CodeExecError, "Git object reader stdout was unavailable")
	}
	stderr := &cappedBuffer{limit: req.stderrLimit}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, nil, syncError(CodeExecError, "Git object reader could not start")
	}
	watchDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = stdin.Close()
			_ = stdout.Close()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		case <-watchDone:
		}
	}()
	reader := bufio.NewReaderSize(stdout, 32*1024)
	return &blobBatch{cmd: cmd, stdin: stdin, stdout: stdout, stderr: stderr, reader: reader}, watchDone, nil
}

func (b *blobBatch) kill() {
	_ = b.stdin.Close()
	_ = b.stdout.Close()
	if b.cmd.Process != nil {
		_ = b.cmd.Process.Kill()
	}
	_ = b.cmd.Wait()
}

func (b *blobBatch) readBlobs(ctx context.Context, entries []treeEntry) ([]blobData, error) {
	blobs := make([]blobData, 0, len(entries))
	totalNormalized := 0
	for _, entry := range entries {
		if _, err := io.WriteString(b.stdin, entry.oid+"\n"); err != nil {
			b.kill()
			return nil, syncError(CodeUnreadable, "Git object request was truncated")
		}
		blob, err := readBlobResponse(b.reader, entry, MaxTotalSourceBytes-totalNormalized)
		if err != nil {
			b.kill()
			if ctx.Err() != nil {
				return nil, syncError(CodeTimeout, "Git object read timed out")
			}
			return nil, typedOrSyncError(err, CodeUnreadable, "Git object response was truncated")
		}
		totalNormalized += len(blob.source)
		blobs = append(blobs, blob)
	}
	return blobs, nil
}

func (b *blobBatch) finish(ctx context.Context) error {
	if err := b.stdin.Close(); err != nil {
		b.kill()
		return syncError(CodeUnreadable, "Git object reader did not close cleanly")
	}
	if err := b.expectEOF(ctx); err != nil {
		return err
	}
	waitErr := b.cmd.Wait()
	_, stderrOverflow := b.stderr.snapshot()
	if ctx.Err() != nil {
		return syncError(CodeTimeout, "Git object read timed out")
	}
	if stderrOverflow {
		return syncError(CodeSizeLimit, "Git object reader stderr exceeded its limit")
	}
	if waitErr != nil {
		return syncError(CodeExecError, "Git object reader exited unsuccessfully")
	}
	return nil
}

func (b *blobBatch) expectEOF(ctx context.Context) error {
	if extra, err := b.reader.ReadByte(); err == nil || extra != 0 {
		b.kill()
		return syncError(CodeUnreadable, "Git object reader returned extra output")
	} else if !errors.Is(err, io.EOF) {
		b.kill()
		if ctx.Err() != nil {
			return syncError(CodeTimeout, "Git object read timed out")
		}
		return syncError(CodeUnreadable, "Git object reader output failed")
	}
	return nil
}

func readBlobResponse(reader *bufio.Reader, entry treeEntry, totalRemaining int) (blobData, error) {
	header, err := readLineBounded(reader, maxBatchHeaderBytes)
	if err != nil {
		return blobData{}, syncError(CodeUnreadable, "Git object header was truncated")
	}
	size, err := parseBlobHeader(header, entry)
	if err != nil {
		return blobData{}, err
	}
	normalized, err := readNormalizedBlob(reader, size, totalRemaining)
	if err != nil {
		return blobData{}, typedOrSyncError(err, CodeUnreadable, "Git object body was truncated")
	}
	terminator, err := reader.ReadByte()
	if err != nil || terminator != '\n' {
		return blobData{}, syncError(CodeUnreadable, "Git object body framing was invalid")
	}
	return blobData{rawSize: size, source: normalized}, nil
}

func parseBlobHeader(header string, entry treeEntry) (uint64, error) {
	fields := strings.Fields(header)
	if len(fields) != 3 || fields[0] != entry.oid || fields[1] != "blob" {
		return 0, syncError(CodeUnreadable, "Git object header did not match the tree")
	}
	size, err := strconv.ParseUint(fields[2], 10, 64)
	if err != nil || size != entry.size || size > MaxSourceBytes {
		return 0, syncError(CodeUnreadable, "Git object size did not match the tree")
	}
	return size, nil
}

func typedOrSyncError(err error, code Code, detail string) error {
	var typed *Error
	if errors.As(err, &typed) {
		return typed
	}
	return syncError(code, detail)
}

func readNormalizedBlob(reader io.Reader, rawSize uint64, totalRemaining int) ([]byte, error) {
	if rawSize > MaxSourceBytes || totalRemaining < 0 {
		return nil, syncError(CodeSizeLimit, "policy source exceeds its normalized size limit")
	}
	capacity := int(rawSize)
	if capacity > 64*1024 {
		capacity = 64 * 1024
	}
	norm := &crlfNormalizer{normalized: make([]byte, 0, capacity), totalRemaining: totalRemaining}
	remaining := rawSize
	buffer := make([]byte, 32*1024)
	for remaining > 0 {
		want := uint64(len(buffer))
		if remaining < want {
			want = remaining
		}
		n, err := io.ReadFull(reader, buffer[:int(want)])
		if err != nil {
			return nil, err
		}
		remaining -= uint64(n)
		if err := norm.feed(buffer[:n]); err != nil {
			return nil, err
		}
	}
	if norm.pendingCR {
		if err := norm.appendByte('\r'); err != nil {
			return nil, err
		}
	}
	return norm.normalized, nil
}

type crlfNormalizer struct {
	normalized     []byte
	totalRemaining int
	pendingCR      bool
}

func (n *crlfNormalizer) appendByte(b byte) error {
	if len(n.normalized) >= MaxSourceBytes || len(n.normalized) >= n.totalRemaining {
		return syncError(CodeSizeLimit, "normalized policy corpus exceeds its source limit")
	}
	n.normalized = append(n.normalized, b)
	return nil
}

func (n *crlfNormalizer) feed(chunk []byte) error {
	for _, b := range chunk {
		if err := n.feedByte(b); err != nil {
			return err
		}
	}
	return nil
}

func (n *crlfNormalizer) feedByte(b byte) error {
	if n.pendingCR {
		if b == '\n' {
			if err := n.appendByte('\n'); err != nil {
				return err
			}
			n.pendingCR = false
			return nil
		}
		if err := n.appendByte('\r'); err != nil {
			return err
		}
		n.pendingCR = false
	}
	if b == '\r' {
		n.pendingCR = true
		return nil
	}
	return n.appendByte(b)
}

func readLineBounded(reader *bufio.Reader, limit int) (string, error) {
	buf := make([]byte, 0, min(limit, 128))
	for len(buf) <= limit {
		b, err := reader.ReadByte()
		if err != nil {
			return "", err
		}
		if b == '\n' {
			return string(buf), nil
		}
		buf = append(buf, b)
	}
	return "", errors.New("line exceeds limit")
}
