package spaota

import (
	"archive/tar"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	verifyRuns atomic.Int64
	hashRuns   atomic.Int64
)

var logf = func(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
}

type signedFile struct {
	sum  string
	size int64
}

type otaState struct {
	key   string
	gen   uint64
	files map[string]signedFile
	bad   atomic.Bool
}

var (
	otaMu            sync.Mutex
	otaBuildMu       sync.Mutex
	otaEpoch         uint64
	otaCur           *otaState
	otaPrev          *otaState
	otaGen           uint64
	otaBadKeys       = map[string]bool{}
	otaRejected      = map[string]bool{}
	otaRejectedOrder []string
)

const maxRejected = 8

var readSignedCopy = readBoundedCopy

var afterSignedCopyStat = func() {}

var beforeSignedOpen = func(path string) {}

func readBoundedCopy(path string, maxBytes int) ([]byte, error) {
	f, err := openSignedCopy(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	size := fi.Size()
	if size > int64(maxBytes) {
		return nil, fmt.Errorf("larger than %d bytes", maxBytes)
	}
	afterSignedCopyStat()
	body, err := io.ReadAll(io.LimitReader(f, size+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) != size {
		return nil, errors.New("the file changed while it was read")
	}
	return body, nil
}

func bundleRejected(cacheDir, version string, pub ed25519.PublicKey) bool {
	otaMu.Lock()
	defer otaMu.Unlock()
	return otaRejected[otaStateKey(cacheDir, version, pub)]
}

func rejectBundle(cacheDir, version string, pub ed25519.PublicKey) {
	key := otaStateKey(cacheDir, version, pub)
	otaMu.Lock()
	defer otaMu.Unlock()
	if otaRejected[key] {
		for i, k := range otaRejectedOrder {
			if k == key {
				otaRejectedOrder = append(otaRejectedOrder[:i], otaRejectedOrder[i+1:]...)
				break
			}
		}
	}
	otaRejected[key] = true
	otaRejectedOrder = append(otaRejectedOrder, key)
	for len(otaRejectedOrder) > maxRejected {
		delete(otaRejected, otaRejectedOrder[0])
		otaRejectedOrder = otaRejectedOrder[1:]
	}
}

func LiveDigest(digest string) bool {
	otaMu.Lock()
	defer otaMu.Unlock()
	for _, st := range []*otaState{otaCur, otaPrev} {
		if st == nil {
			continue
		}
		for _, f := range st.files {
			if f.sum == digest {
				return true
			}
		}
	}
	return false
}

func bundleCopyPath(cacheDir, version string) string {
	return filepath.Join(cacheDir, "spa-"+version+".tar.gz")
}

func sigCopyPath(cacheDir, version string) string {
	return filepath.Join(cacheDir, "spa-"+version+".sig")
}

func persistSignedMaterial(cacheDir, version string, bundle, sig []byte) error {
	if err := osWriteFile(bundleCopyPath(cacheDir, version), bundle, 0o644); err != nil {
		return err
	}
	return osWriteFile(sigCopyPath(cacheDir, version), sig, 0o644)
}

func resetOTAState() {
	otaMu.Lock()
	otaCur, otaPrev = nil, nil
	otaGen++
	otaEpoch++
	otaBadKeys = map[string]bool{}
	otaRejected = map[string]bool{}
	otaRejectedOrder = nil
	otaMu.Unlock()
}

func forgetOTAState() {
	otaMu.Lock()
	otaCur, otaPrev = nil, nil
	otaEpoch++
	otaMu.Unlock()
}

func markBad(st *otaState) bool {
	if !st.bad.CompareAndSwap(false, true) {
		return false
	}
	otaMu.Lock()
	if st.gen == otaGen {
		otaBadKeys[st.key] = true
	}
	otaMu.Unlock()
	return true
}

func currentOTAState() *otaState {
	otaMu.Lock()
	defer otaMu.Unlock()
	return otaCur
}

func otaStateKey(cacheDir, version string, pub ed25519.PublicKey) string {
	return cacheDir + "\x00" + version + "\x00" + hex.EncodeToString(pub)
}

func cachedStateLocked(key string) *otaState {
	var st *otaState
	switch {
	case otaCur != nil && otaCur.key == key:
		st = otaCur
	case otaPrev != nil && otaPrev.key == key:
		otaPrev, otaCur = otaCur, otaPrev
		st = otaCur
	default:
		return nil
	}
	if otaBadKeys[key] {
		st.bad.Store(true)
	}
	return st
}

func cachedState(key string) *otaState {
	otaMu.Lock()
	defer otaMu.Unlock()
	return cachedStateLocked(key)
}

func stateFor(cacheDir, version string, pub ed25519.PublicKey) *otaState {
	key := otaStateKey(cacheDir, version, pub)
	if st := cachedState(key); st != nil {
		return st
	}

	otaBuildMu.Lock()
	defer otaBuildMu.Unlock()
	otaMu.Lock()
	if st := cachedStateLocked(key); st != nil {
		otaMu.Unlock()
		return st
	}
	gen, epoch := otaGen, otaEpoch
	otaMu.Unlock()

	st := &otaState{key: key, gen: gen}
	verifyRuns.Add(1)
	files, err := loadSignedFiles(bundleCopyPath(cacheDir, version), sigCopyPath(cacheDir, version), pub)
	if err != nil {
		logf("[serve] spaota: no verifiable signed bundle for OTA version %s (%v); serving the embedded dashboard", version, err)
	} else {
		st.files = files
	}

	otaMu.Lock()
	defer otaMu.Unlock()
	if otaEpoch != epoch {
		return &otaState{key: key, gen: gen}
	}
	otaPrev, otaCur = otaCur, st
	if otaBadKeys[key] {
		st.bad.Store(true)
	}
	return st
}

func versionIsBad(cacheDir, version string, pub ed25519.PublicKey) bool {
	otaMu.Lock()
	defer otaMu.Unlock()
	key := otaStateKey(cacheDir, version, pub)
	return otaBadKeys[key] || (otaCur != nil && otaCur.key == key && otaCur.bad.Load())
}

func activeVersion() (cacheDir, ver string, st *otaState, ok bool) {
	if !Enabled() {
		return "", "", nil, false
	}
	cacheDir = loadCacheDir()
	ver = readCachedVersion(cacheDir)
	if ver == "" {
		return "", "", nil, false
	}
	pub, err := decodePublicKey(loadPubKeyHex())
	if err != nil {
		return "", "", nil, false
	}
	st = stateFor(cacheDir, ver, pub)
	if st.files == nil || st.bad.Load() {
		return "", "", nil, false
	}
	return cacheDir, ver, st, true
}

func activeState() (dir string, st *otaState, ok bool) {
	cacheDir, ver, st, ok := activeVersion()
	if !ok {
		return "", nil, false
	}
	return cachedBundleDir(cacheDir, ver), st, true
}

func cacheHealthy(cacheDir, version string) bool {
	pub, err := decodePublicKey(loadPubKeyHex())
	if err != nil || version == "" {
		return false
	}
	st := stateFor(cacheDir, version, pub)
	return st.files != nil && !st.bad.Load()
}

type readResult int

const (
	readOK readResult = iota
	readMismatch
	readTransient
)

func ReadVerified(rel string) (body []byte, digest string, ok bool) {
	dir, st, active := activeState()
	if !active {
		return nil, "", false
	}
	want, listed := st.files[rel]
	if !listed {
		return nil, "", false
	}
	path := filepath.Join(dir, filepath.FromSlash(rel))
	body, sum, res, why := readSignedFile(path, want)
	switch res {
	case readOK:
		return body, sum, true
	case readMismatch:
		if markBad(st) {
			logf("[serve] spaota: OTA dashboard file %s is not the signed file (%s); serving the embedded dashboard", rel, why)
		}
	}
	return nil, "", false
}

func readSignedFile(path string, want signedFile) (body []byte, sum string, res readResult, why string) {
	beforeSignedOpen(path)
	f, err := openSignedCopy(path)
	if err != nil {
		return classifyOpenError(path, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, "", readTransient, ""
	}
	if !fi.Mode().IsRegular() {
		return nil, "", readMismatch, "not a regular file"
	}
	if fi.Size() != want.size {
		return nil, "", readMismatch, "size changed"
	}
	body, err = io.ReadAll(io.LimitReader(f, want.size+1))
	if err != nil {
		return nil, "", readTransient, ""
	}
	if int64(len(body)) != want.size {
		return nil, "", readMismatch, "size changed"
	}
	hashRuns.Add(1)
	sum = sha256Hex(body)
	if sum != want.sum {
		return nil, "", readMismatch, "digest changed"
	}
	return body, sum, readOK, ""
}

func classifyOpenError(path string, openErr error) (body []byte, sum string, res readResult, why string) {
	if errors.Is(openErr, fs.ErrNotExist) {
		return nil, "", readMismatch, "file is missing"
	}
	if li, err := os.Lstat(path); err == nil && !li.Mode().IsRegular() {
		return nil, "", readMismatch, "not a regular file"
	}
	return nil, "", readTransient, ""
}

func hashSignedCopy(path string, maxBytes int64) (string, error) {
	f, err := openSignedCopy(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	size := fi.Size()
	if size > maxBytes {
		return "", fmt.Errorf("larger than %d bytes", maxBytes)
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, size+1))
	if err != nil {
		return "", err
	}
	if n != size {
		return "", errors.New("the file changed while it was read")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func loadSignedFiles(bundlePath, sigPath string, pub ed25519.PublicKey) (map[string]signedFile, error) {
	bundle, err := readRegularFile(bundlePath, maxBundleBytes)
	if err != nil {
		return nil, fmt.Errorf("signed bundle copy: %w", err)
	}
	sig, err := readRegularFile(sigPath, ed25519.SignatureSize)
	if err != nil {
		return nil, fmt.Errorf("signature copy: %w", err)
	}
	if len(sig) != ed25519.SignatureSize {
		return nil, fmt.Errorf("signature must be %d bytes, got %d", ed25519.SignatureSize, len(sig))
	}
	if !ed25519.Verify(pub, bundle, sig) {
		return nil, errors.New("signature does not match the pinned key")
	}
	files, err := bundleFiles(bundle)
	if err != nil {
		return nil, fmt.Errorf("read signed bundle: %w", err)
	}
	return files, nil
}

func verifyDir(dir, bundlePath, sigPath string, pub ed25519.PublicKey) error {
	files, err := loadSignedFiles(bundlePath, sigPath, pub)
	if err != nil {
		return err
	}
	want := make(map[string]string, len(files))
	for name, f := range files {
		want[name] = f.sum
	}
	got, err := dirFileHashes(dir, files)
	if err != nil {
		return fmt.Errorf("read folder: %w", err)
	}
	if canonicalDigest(want) != canonicalDigest(got) {
		return describeMismatch(want, got)
	}
	return nil
}

func readRegularFile(path string, maxBytes int) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if fi.Size() > int64(maxBytes) {
		return nil, fmt.Errorf("larger than %d bytes", maxBytes)
	}
	return readSignedCopy(path, maxBytes)
}

func bundleFiles(bundle []byte) (map[string]signedFile, error) {
	gr, err := gzip.NewReader(&bytesReader{data: bundle})
	if err != nil {
		return nil, err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	out := map[string]signedFile{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		clean := filepath.Clean(hdr.Name)
		if strings.Contains(clean, "..") {
			return nil, fmt.Errorf("path traversal rejected: %s", hdr.Name)
		}
		name := strings.TrimLeft(filepath.ToSlash(clean), "/")
		if hdr.Typeflag != tar.TypeReg || name == "" || name == "." {
			continue
		}
		h := sha256.New()
		n, err := io.Copy(h, tr)
		if err != nil {
			return nil, err
		}
		out[name] = signedFile{sum: hex.EncodeToString(h.Sum(nil)), size: n}
	}
}

func dirFileHashes(dir string, signed map[string]signedFile) (map[string]string, error) {
	root, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !root.IsDir() {
		return nil, errors.New("folder is not a real directory")
	}
	out := map[string]string{}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p)
		}
		rel, relErr := filepath.Rel(dir, p)
		if relErr != nil {
			return relErr
		}
		name := filepath.ToSlash(rel)
		limit := int64(maxBundleBytes)
		if sf, listed := signed[name]; listed {
			limit = sf.size
		}
		beforeSignedOpen(p)
		sum, hashErr := hashSignedCopy(p, limit)
		if hashErr != nil {
			return fmt.Errorf("%s: %w", name, hashErr)
		}
		out[name] = sum
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func canonicalDigest(files map[string]string) string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write([]byte(files[name]))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func describeMismatch(want, got map[string]string) error {
	for name, sum := range want {
		g, ok := got[name]
		if !ok {
			return fmt.Errorf("file %s is missing", name)
		}
		if g != sum {
			return fmt.Errorf("file %s changed", name)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			return fmt.Errorf("file %s is not in the signed bundle", name)
		}
	}
	return errors.New("digest mismatch")
}

func pruneOtherVersionCopies(cacheDir, keep string) {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if isTempCopyName(e.Name()) {
			removeIfStale(filepath.Join(cacheDir, e.Name()))
			continue
		}
		v, ok := copyVersion(e.Name())
		if !ok || v == keep {
			continue
		}
		_ = os.Remove(filepath.Join(cacheDir, e.Name()))
	}
}

// staleTempAge is the age after which a leftover temp file is removed.
// A younger file may belong to a write that is still running.
const staleTempAge = time.Hour

// isTempCopyName reports whether name is a temp file that
// writeFileViaTempAndRename can leave behind. The pattern is exact:
// ".<cache file>.tmp-<digits>". CreateTemp makes the digits.
func isTempCopyName(name string) bool {
	rest, ok := strings.CutPrefix(name, ".")
	if !ok {
		return false
	}
	i := strings.LastIndex(rest, ".tmp-")
	if i < 0 {
		return false
	}
	base, digits := rest[:i], rest[i+len(".tmp-"):]
	if digits == "" {
		return false
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return false
		}
	}
	if base == "current-version.txt" || base == "current-digest.txt" {
		return true
	}
	_, isCopy := copyVersion(base)
	return isCopy
}

func removeIfStale(path string) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	if time.Since(info.ModTime()) < staleTempAge {
		return
	}
	_ = os.Remove(path)
}

func copyVersion(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, "spa-")
	if !ok {
		return "", false
	}
	for _, suffix := range []string{".tar.gz", ".sig"} {
		if v, found := strings.CutSuffix(rest, suffix); found && validVersion(v) {
			return v, true
		}
	}
	return "", false
}

const extractionTempPrefix = ".spa-tmp-"

var (
	liveExtractionsMu sync.Mutex
	liveExtractions   = map[string]struct{}{}
)

func markExtractionLive(dir string) {
	liveExtractionsMu.Lock()
	liveExtractions[filepath.Clean(dir)] = struct{}{}
	liveExtractionsMu.Unlock()
}

func unmarkExtractionLive(dir string) {
	liveExtractionsMu.Lock()
	delete(liveExtractions, filepath.Clean(dir))
	liveExtractionsMu.Unlock()
}

func extractionIsLive(dir string) bool {
	liveExtractionsMu.Lock()
	defer liveExtractionsMu.Unlock()
	_, live := liveExtractions[filepath.Clean(dir)]
	return live
}

func pruneStaleExtractionDirs(cacheDir string) {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), extractionTempPrefix) || !e.IsDir() {
			continue
		}
		path := filepath.Join(cacheDir, e.Name())
		if extractionIsLive(path) {
			continue
		}
		info, lerr := os.Lstat(path)
		if lerr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if time.Since(info.ModTime()) < staleTempAge {
			continue
		}
		_ = os.RemoveAll(path)
	}
}
