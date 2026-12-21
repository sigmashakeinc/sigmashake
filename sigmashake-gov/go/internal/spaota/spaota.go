package spaota

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const maxBundleBytes = 50 * 1024 * 1024

const fetchTimeout = 60 * time.Second

type VersionManifest struct {
	Version   string `json:"version"`
	BundleURL string `json:"bundle_url"`
	SigURL    string `json:"sig_url"`
}

type VersionInfo struct {
	CurrentVersion  string
	LatestVersion   string
	UpdateAvailable bool
}

var isStoreBuild = func() bool {
	if os.Getenv("SSG_MAS") == "1" {
		return true
	}
	execPath, err := os.Executable()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(execPath), `\windowsapps\`)
}

var httpDoFunc = func(req *http.Request) (*http.Response, error) {
	return sharedHTTPClient.Do(req)
}

var sharedHTTPClient = &http.Client{Timeout: fetchTimeout}

var osMkdirAll = func(path string, perm os.FileMode) error {
	return os.MkdirAll(path, perm)
}

var osMkdirTemp = func(dir, pattern string) (string, error) {
	return os.MkdirTemp(dir, pattern)
}

var osRename = func(oldpath, newpath string) error {
	return os.Rename(oldpath, newpath)
}

var osRemoveAll = func(path string) error {
	return os.RemoveAll(path)
}

const (
	maxVersionFileBytes = 256
	maxDigestFileBytes  = 128
)

var osReadFile = func(name string, maxBytes int) ([]byte, error) {
	return readBoundedCopy(name, maxBytes)
}

var osWriteFile = writeFileViaTempAndRename

func writeFileViaTempAndRename(name string, data []byte, perm os.FileMode) (err error) {
	f, err := os.CreateTemp(filepath.Dir(name), "."+filepath.Base(name)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Chmod(perm); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, name)
}

var osStat = func(name string) (os.FileInfo, error) {
	return os.Stat(name)
}

var osOpenFile = func(name string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(name, flag, perm)
}

func loadBaseURL() string {
	return strings.TrimRight(os.Getenv("SSG_SPA_OTA_URL"), "/")
}

func loadPubKeyHex() string {
	return os.Getenv("SSG_SPA_OTA_PUBKEY")
}

func loadCacheDir() string {
	if env := os.Getenv("SSG_SPA_OTA_CACHE_DIR"); env != "" {
		return env
	}
	return config.Path("spa-cache")
}

func Enabled() bool {
	if isStoreBuild() {
		return false
	}
	if loadBaseURL() == "" || loadPubKeyHex() == "" {
		return false
	}
	_, err := decodePublicKey(loadPubKeyHex())
	return err == nil
}

func FetchAndVerify(ctx context.Context) (string, error) {
	if isStoreBuild() {
		return "", errors.New("spaota: OTA disabled on store builds")
	}
	baseURL := loadBaseURL()
	if baseURL == "" {
		return "", errors.New("spaota: SSG_SPA_OTA_URL not set")
	}
	pubKey, err := decodePublicKey(loadPubKeyHex())
	if err != nil {
		return "", err
	}
	cacheDir := loadCacheDir()
	pruneStaleExtractionDirs(cacheDir)

	manifest, err := fetchVersionManifest(ctx, baseURL)
	if err != nil {
		return "", err
	}

	finalDir := cachedBundleDir(cacheDir, manifest.Version)
	if dir, hit, hitErr := cachedBundleHit(cacheDir, finalDir, manifest.Version); hit {
		return dir, hitErr
	}

	if bundleRejected(cacheDir, manifest.Version, pubKey) {
		return "", fmt.Errorf("spaota: bundle for version %s failed a signature or size check earlier; not downloading it again until the CDN version changes or ssg restarts", manifest.Version)
	}
	bundleBytes, sigBytes, err := fetchVerifiedBundleOrReject(ctx, cacheDir, manifest, pubKey)
	if err != nil {
		return "", err
	}

	if err := installBundle(cacheDir, finalDir, bundleBytes); err != nil {
		return "", err
	}

	recordInstalledBundle(cacheDir, manifest.Version, bundleBytes, sigBytes)

	return finalDir, nil
}

func fetchVerifiedBundleOrReject(ctx context.Context, cacheDir string, manifest VersionManifest, pubKey ed25519.PublicKey) (bundle, sig []byte, err error) {
	bundleBytes, sigBytes, err := fetchVerifiedBundle(ctx, manifest, pubKey)
	if err != nil {
		if errors.Is(err, errBadSignature) || errors.Is(err, errBadSigLength) || errors.Is(err, errTooLarge) {
			rejectBundle(cacheDir, manifest.Version, pubKey)
		}
		return nil, nil, err
	}
	return bundleBytes, sigBytes, nil
}

func recordInstalledBundle(cacheDir, version string, bundleBytes, sigBytes []byte) {
	persistErr := persistSignedMaterial(cacheDir, version, bundleBytes, sigBytes)
	if persistErr != nil {
		logf("[serve] spaota: could not save the signed bundle copy (%v); the dashboard folder will not be served until a new download saves it", persistErr)
	}
	writeErr := writeCachedVersion(cacheDir, version)
	_ = writeCachedDigest(cacheDir, sha256Hex(bundleBytes))
	resetOTAState()
	if persistErr == nil && writeErr == nil {
		pruneOtherVersionCopies(cacheDir, version)
	}
}

func fetchVersionManifest(ctx context.Context, baseURL string) (VersionManifest, error) {
	manifestURL := baseURL + "/spa/version.json"
	manifest, err := fetchJSON[VersionManifest](ctx, manifestURL)
	if err != nil {
		return VersionManifest{}, fmt.Errorf("spaota: fetch version manifest: %w", err)
	}
	if manifest.Version == "" || manifest.BundleURL == "" || manifest.SigURL == "" {
		return VersionManifest{}, fmt.Errorf("spaota: incomplete version manifest from %s", manifestURL)
	}
	if !validVersion(manifest.Version) {
		return VersionManifest{}, fmt.Errorf("spaota: unsafe version in manifest from %s", manifestURL)
	}
	return manifest, nil
}

func cachedBundleHit(cacheDir, finalDir, version string) (dir string, hit bool, err error) {
	fi, statErr := osStat(finalDir)
	if statErr != nil || !fi.IsDir() {
		return "", false, nil
	}
	if _, idxErr := osStat(filepath.Join(finalDir, "index.html")); idxErr != nil {
		return "", false, nil
	}
	pub, keyErr := decodePublicKey(loadPubKeyHex())
	if keyErr != nil || versionIsBad(cacheDir, version, pub) {
		return "", false, nil
	}
	if verr := verifyDir(finalDir, bundleCopyPath(cacheDir, version), sigCopyPath(cacheDir, version), pub); verr != nil {
		logf("[serve] spaota: OTA dashboard folder %s failed the signed digest check (%v); downloading it again", finalDir, verr)
		return "", false, nil
	}
	if writeErr := writeCachedVersion(cacheDir, version); writeErr != nil {
		return "", true, fmt.Errorf("spaota: write cached version: %w", writeErr)
	}
	ensureCachedDigest(cacheDir, finalDir)
	// The check above passed with the signed copies as they are now. Drop a
	// map build that failed before (for example, a copy was not readable
	// then), so the next poll sees a healthy cache and does not apply again.
	forgetOTAState()
	return finalDir, true, nil
}

func ensureCachedDigest(cacheDir, finalDir string) {
	if readCachedDigest(cacheDir) != "" {
		return
	}
	if b, rerr := osReadFile(filepath.Join(finalDir, "index.html"), maxBundleBytes); rerr == nil {
		_ = writeCachedDigest(cacheDir, sha256Hex(b))
	}
}

var errBadSignature = errors.New("spaota: Ed25519 signature verification failed — bundle rejected")

var errBadSigLength = errors.New("spaota: signature has the wrong length")

var errTooLarge = errors.New("spaota: response too large")

func fetchVerifiedBundle(ctx context.Context, manifest VersionManifest, pubKey ed25519.PublicKey) (bundle, sig []byte, err error) {
	sigBytes, err := fetchBytes(ctx, manifest.SigURL, ed25519.SignatureSize)
	if err != nil {
		return nil, nil, fmt.Errorf("spaota: fetch signature: %w", err)
	}
	if len(sigBytes) != ed25519.SignatureSize {
		return nil, nil, fmt.Errorf("spaota: signature must be %d bytes, got %d: %w", ed25519.SignatureSize, len(sigBytes), errBadSigLength)
	}

	bundleBytes, err := fetchBytes(ctx, manifest.BundleURL, maxBundleBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("spaota: fetch bundle: %w", err)
	}

	if !ed25519.Verify(pubKey, bundleBytes, sigBytes) {
		return nil, nil, errBadSignature
	}
	return bundleBytes, sigBytes, nil
}

func installBundle(cacheDir, finalDir string, bundleBytes []byte) error {
	if mkErr := osMkdirAll(cacheDir, 0o755); mkErr != nil {
		return fmt.Errorf("spaota: create cache dir: %w", mkErr)
	}
	tmpDir, mkTmpErr := osMkdirTemp(cacheDir, ".spa-tmp-")
	if mkTmpErr != nil {
		return fmt.Errorf("spaota: create temp dir: %w", mkTmpErr)
	}
	markExtractionLive(tmpDir)
	defer unmarkExtractionLive(tmpDir)
	extractOK := false
	defer func() {
		if !extractOK {
			_ = osRemoveAll(tmpDir)
		}
	}()

	if extractErr := extractTarGz(bundleBytes, tmpDir); extractErr != nil {
		return fmt.Errorf("spaota: extract bundle: %w", extractErr)
	}

	if rmErr := osRemoveAll(finalDir); rmErr != nil {
		return fmt.Errorf("spaota: replace old bundle folder: %w", rmErr)
	}
	if renameErr := osRename(tmpDir, finalDir); renameErr != nil {
		return fmt.Errorf("spaota: install bundle: %w", renameErr)
	}
	extractOK = true
	return nil
}

func CheckLatest(ctx context.Context) (VersionInfo, error) {
	if !Enabled() {
		return VersionInfo{}, errors.New("spaota: OTA not enabled")
	}
	baseURL := loadBaseURL()
	cacheDir := loadCacheDir()

	manifestURL := baseURL + "/spa/version.json"
	manifest, err := fetchJSON[VersionManifest](ctx, manifestURL)
	if err != nil {
		return VersionInfo{}, fmt.Errorf("spaota: check latest: %w", err)
	}

	current := readCachedVersion(cacheDir)
	latest := manifest.Version
	return VersionInfo{
		CurrentVersion:  current,
		LatestVersion:   latest,
		UpdateAvailable: latest != "" && latest != current,
	}, nil
}

func CurrentVersion() string {
	_, ver, _, ok := activeVersion()
	if !ok {
		return ""
	}
	return ver
}

func CurrentDigest() string {
	cacheDir, _, _, ok := activeVersion()
	if !ok {
		return ""
	}
	if d := readCachedDigest(cacheDir); d != "" {
		return d
	}
	_, digest, ok := ReadVerified("index.html")
	if !ok {
		return ""
	}
	return digest
}

func ApplyIfNewer(ctx context.Context) (version, digest string, applied bool, err error) {
	info, err := CheckLatest(ctx)
	if err != nil {
		return "", "", false, err
	}
	if !info.UpdateAvailable && (info.LatestVersion == "" || cacheHealthy(loadCacheDir(), info.CurrentVersion)) {
		return CurrentVersion(), CurrentDigest(), false, nil
	}
	if _, ferr := FetchAndVerify(ctx); ferr != nil {
		return "", "", false, ferr
	}
	return CurrentVersion(), CurrentDigest(), true, nil
}

func decodePublicKey(hexKey string) (ed25519.PublicKey, error) {
	raw, err := hex.DecodeString(hexKey)
	if err != nil {
		return nil, fmt.Errorf("spaota: public key hex decode: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("spaota: public key must be %d bytes, got %d", ed25519.PublicKeySize, len(raw))
	}
	return ed25519.PublicKey(raw), nil
}

func cachedVersionPath(cacheDir string) string {
	return filepath.Join(cacheDir, "current-version.txt")
}

func cachedDigestPath(cacheDir string) string {
	return filepath.Join(cacheDir, "current-digest.txt")
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func readCachedDigest(cacheDir string) string {
	b, err := osReadFile(cachedDigestPath(cacheDir), maxDigestFileBytes)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func writeCachedDigest(cacheDir, digest string) error {
	if digest == "" {
		return nil
	}
	return osWriteFile(cachedDigestPath(cacheDir), []byte(digest+"\n"), 0o644)
}

func cachedBundleDir(cacheDir, version string) string {
	return filepath.Join(cacheDir, "spa-"+version)
}

func readCachedVersion(cacheDir string) string {
	b, err := osReadFile(cachedVersionPath(cacheDir), maxVersionFileBytes)
	if err != nil {
		return ""
	}
	ver := strings.TrimSpace(string(b))
	if !validVersion(ver) {
		return ""
	}
	return ver
}

func validVersion(v string) bool {
	if v == "" || v == "." || v == ".." {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c >= '0' && c <= '9', c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

func writeCachedVersion(cacheDir, version string) error {
	return osWriteFile(cachedVersionPath(cacheDir), []byte(version+"\n"), 0o644)
}

func fetchJSON[T any](ctx context.Context, url string) (T, error) {
	var zero T
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return zero, err
	}
	resp, err := httpDoFunc(req)
	if err != nil {
		return zero, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return zero, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	var out T
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return zero, err
	}
	return out, nil
}

func fetchBytes(ctx context.Context, url string, maxBytes int) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpDoFunc(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	lr := io.LimitReader(resp.Body, int64(maxBytes)+1)
	b, err := io.ReadAll(lr)
	if err != nil {
		return nil, err
	}
	if len(b) > maxBytes {
		return nil, fmt.Errorf("response from %s exceeds %d bytes: %w", url, maxBytes, errTooLarge)
	}
	return b, nil
}

func extractTarGz(bundleBytes []byte, destDir string) error {
	gr, err := gzip.NewReader(&bytesReader{data: bundleBytes})
	if err != nil {
		return fmt.Errorf("gzip: %w", err)
	}
	defer gr.Close()

	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("tar: %w", err)
		}

		dest, err := tarEntryDest(destDir, hdr)
		if err != nil {
			return err
		}
		if err := extractTarEntry(tr, hdr, dest); err != nil {
			return err
		}
	}
	return nil
}

func tarEntryDest(destDir string, hdr *tar.Header) (string, error) {
	cleanName := filepath.Clean(hdr.Name)
	if strings.Contains(cleanName, "..") {
		return "", fmt.Errorf("tar: path traversal rejected: %s", hdr.Name)
	}
	dest := filepath.Join(destDir, cleanName)
	if !strings.HasPrefix(dest+string(os.PathSeparator), destDir+string(os.PathSeparator)) {
		return "", fmt.Errorf("tar: path escapes destDir: %s", hdr.Name)
	}
	return dest, nil
}

func extractTarEntry(tr *tar.Reader, hdr *tar.Header, dest string) error {
	switch hdr.Typeflag {
	case tar.TypeDir:
		return osMkdirAll(dest, 0o755)
	case tar.TypeReg:
		if err := osMkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		f, err := osOpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, os.FileMode(hdr.Mode)&0o755)
		if err != nil {
			return err
		}
		_, cpErr := io.Copy(f, tr)
		_ = f.Close()
		return cpErr
	default:
		return nil
	}
}

type bytesReader struct {
	data []byte
	pos  int
}

func (br *bytesReader) Read(p []byte) (int, error) {
	if br.pos >= len(br.data) {
		return 0, io.EOF
	}
	n := copy(p, br.data[br.pos:])
	br.pos += n
	return n, nil
}
