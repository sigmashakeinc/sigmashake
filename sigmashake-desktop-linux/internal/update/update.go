//go:build !mas

package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
)

const UPDATE_SIGNING_PUBKEY = "302a300506032b65700321009b793c03ec6af9c64fcd5c1c6bb8423a0a343e2935a289e41848cc9629c3de65"

var signingPubkeyForVerify = UPDATE_SIGNING_PUBKEY

const UPDATE_MANIFEST_SCHEMA = 1

const UPDATE_BASE_URL = "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/"

const (
	manifestFileName    = "desktop-linux-update.json"
	sigManifestFileName = "desktop-linux-update.sig.json"
)

var baseURL = UPDATE_BASE_URL

var maxManifestBytes int64 = 1 << 20

var maxBundleBytes int64 = 512 << 20

func isSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func updateURLAllowed(base, rawURL string) bool {
	return sameOrigin(base, rawURL) || ReleaseHostAllowed(rawURL)
}

func sameOrigin(base, rawURL string) bool {
	b, err := url.Parse(base)
	if err != nil || b.Host == "" {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.User != nil {
		return false
	}
	return u.Scheme == b.Scheme && u.Host == b.Host
}

var flatpakInfoPath = "/.flatpak-info"

func inFlatpak() bool {
	_, err := os.Stat(flatpakInfoPath)
	return err == nil
}

func IsFlatpak() bool {
	return inFlatpak()
}

type UpdateManifest struct {
	Version  string  `json:"version"`
	Hash     string  `json:"hash"`
	Platform string  `json:"platform"`
	Arch     string  `json:"arch"`
	URL      string  `json:"url"`
	Notice   *Notice `json:"notice,omitempty"`
}

type SignedManifest struct {
	Schema    int    `json:"schema"`
	Version   string `json:"version"`
	Hash      string `json:"hash"`
	Platform  string `json:"platform"`
	TarSha256 string `json:"tar_sha256"`
}

type SignedUpdateDoc struct {
	Schema    int            `json:"schema"`
	Kid       string         `json:"kid"`
	Manifest  SignedManifest `json:"manifest"`
	Signature string         `json:"signature"`
}

type VerifyOutcome struct {
	OK      bool
	Mode    string
	Reason  string
	Version string
}

func CanonicalManifest(m SignedManifest) string {
	arr := []interface{}{m.Schema, m.Version, m.Hash, m.Platform, m.TarSha256}
	b, _ := json.Marshal(arr)
	return string(b)
}

func SHA256Hex(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func IsDowngrade(candidate, current string) bool {
	splitVer := func(v string) []int {
		var parts []int
		for _, s := range strings.FieldsFunc(v, func(r rune) bool {
			return r == '.' || r == '+' || r == '-'
		}) {
			n, err := strconv.Atoi(s)
			if err == nil {
				parts = append(parts, n)
			}
		}
		return parts
	}
	a := splitVer(candidate)
	b := splitVer(current)
	n := len(a)
	if len(b) > n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x < y
		}
	}
	return false
}

func VerifySignedUpdate(doc *SignedUpdateDoc, expected struct {
	Hash           string
	TarSha256      string
	CurrentVersion string
}, pubkeyHex string) VerifyOutcome {
	if pubkeyHex == "" {
		return VerifyOutcome{OK: true, Mode: "disabled"}
	}
	m := doc.Manifest
	if m.Schema != UPDATE_MANIFEST_SCHEMA {
		return VerifyOutcome{OK: false, Reason: fmt.Sprintf("unsupported manifest schema %d", m.Schema)}
	}
	if reason := checkManifestSignature(m, doc.Signature, pubkeyHex); reason != "" {
		return VerifyOutcome{OK: false, Reason: reason}
	}
	if want := runningPlatform(); m.Platform != want {
		return VerifyOutcome{OK: false, Reason: fmt.Sprintf(
			"signed manifest platform %q != running platform %q", m.Platform, want)}
	}
	if m.Hash != expected.Hash {
		return VerifyOutcome{OK: false, Reason: fmt.Sprintf(
			"signed manifest hash %s != staged update %s", m.Hash, expected.Hash)}
	}
	if !strings.EqualFold(m.TarSha256, expected.TarSha256) {
		return VerifyOutcome{OK: false, Reason: "staged bundle SHA-256 does not match the signed manifest"}
	}
	if IsDowngrade(m.Version, expected.CurrentVersion) {
		return VerifyOutcome{OK: false, Reason: fmt.Sprintf(
			"refusing downgrade %s -> %s", expected.CurrentVersion, m.Version)}
	}
	return VerifyOutcome{OK: true, Mode: "verified", Version: m.Version}
}

func checkManifestSignature(m SignedManifest, sigHex, pubkeyHex string) string {
	pubDER, err := hex.DecodeString(pubkeyHex)
	if err != nil {
		return "invalid public key hex: " + err.Error()
	}
	pub, err := x509.ParsePKIXPublicKey(pubDER)
	if err != nil {
		return "failed to parse SPKI public key: " + err.Error()
	}
	edPub, ok := pub.(ed25519.PublicKey)
	if !ok {
		return "public key is not Ed25519"
	}
	sig, err := hex.DecodeString(sigHex)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return "invalid signature hex"
	}
	if !ed25519.Verify(edPub, []byte(CanonicalManifest(m)), sig) {
		return "Ed25519 signature does not verify"
	}
	return ""
}

func VerifyStagedBundle(tarPath, expectedHash, manifestURL, currentVersion string) (VerifyOutcome, error) {
	if signingPubkeyForVerify == "" {
		return VerifyOutcome{OK: true, Mode: "disabled"}, nil
	}
	if _, statErr := os.Stat(tarPath); statErr != nil {
		return VerifyOutcome{OK: false, Reason: "staged update bundle missing: " + tarPath}, nil
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(manifestURL)
	if err != nil {
		return VerifyOutcome{OK: false, Reason: "signed manifest fetch failed: " + err.Error()}, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return VerifyOutcome{OK: false, Reason: fmt.Sprintf("signed manifest unavailable (HTTP %d)", resp.StatusCode)}, nil
	}
	var doc SignedUpdateDoc
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxManifestBytes)).Decode(&doc); err != nil {
		return VerifyOutcome{OK: false, Reason: "malformed signed-update document: " + err.Error()}, nil
	}

	pubHex, kidReason := updateKeyForKid(doc.Kid)
	if kidReason != "" {
		return VerifyOutcome{OK: false, Reason: kidReason}, nil
	}

	if pre := VerifySignedUpdate(&doc, struct {
		Hash           string
		TarSha256      string
		CurrentVersion string
	}{expectedHash, doc.Manifest.TarSha256, currentVersion}, pubHex); !pre.OK {
		return pre, nil
	}

	tarSha256, err := stagedTarHasher(tarPath)
	if err != nil {
		if _, statErr := os.Stat(tarPath); statErr != nil {
			return VerifyOutcome{OK: false, Reason: "staged update bundle missing: " + tarPath}, nil
		}
		return VerifyOutcome{OK: false, Reason: "staged update bundle is not a readable gzip stream: " + err.Error()}, nil
	}
	return VerifySignedUpdate(&doc, struct {
		Hash           string
		TarSha256      string
		CurrentVersion string
	}{expectedHash, tarSha256, currentVersion}, pubHex), nil
}

var stagedTarHasher = sha256GunzipFile

var runningPlatform = func() string { return currentOS() + "-" + currentArch() }

type Updater struct {
	ctx                  context.Context
	daemonHandles        interface{ GetDashboardPort() int }
	ssgPath              string
	channel              string
	os                   string
	arch                 string
	currentVersion       string
	pendingUpdateHash    string
	pendingUpdateVersion string

	onReady         func(version string)
	onNotice        func(Notice) bool
	mu              sync.Mutex
	daemonTokenFunc func() string

	updateReadyToApply bool
	readyFired         bool
	checkInFlight      bool
}

func NewUpdater(ctx context.Context, handles interface{ GetDashboardPort() int }, ssgPath, version string, onReady func(version string)) *Updater {
	return &Updater{
		ctx:            ctx,
		daemonHandles:  handles,
		ssgPath:        ssgPath,
		channel:        "stable",
		os:             currentOS(),
		arch:           currentArch(),
		currentVersion: strings.TrimSpace(version),
		onReady:        onReady,
	}
}

var (
	updateStartInitialDelay   = 5 * time.Second
	updateStartTickerInterval = 4 * time.Hour
)

func (u *Updater) Start() {
	if inFlatpak() {
		return
	}
	time.Sleep(updateStartInitialDelay)
	u.checkOnce()

	ticker := time.NewTicker(updateStartTickerInterval)
	defer ticker.Stop()
	for {
		select {
		case <-u.ctx.Done():
			return
		case <-ticker.C:
			u.checkOnce()
		}
	}
}

func (u *Updater) checkOnce() {
	u.mu.Lock()
	if u.checkInFlight {
		u.mu.Unlock()
		return
	}
	u.checkInFlight = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.checkInFlight = false
		u.mu.Unlock()
	}()

	manifest, available, err := u.fetchUpdateManifest()
	if err != nil {
		return
	}
	if manifest == nil {
		return
	}
	_ = recordChannelPoll(manifest.Version, manifest.Hash)
	u.surfaceNotice(manifest.Notice)
	if !available {
		return
	}
	u.stageManifest(manifest)
}

func (u *Updater) SetNoticeHandler(fn func(Notice) bool) {
	u.mu.Lock()
	u.onNotice = fn
	u.mu.Unlock()
}

func (u *Updater) surfaceNotice(n *Notice) {
	if n == nil || !n.Valid() || n.ID != NoticeID {
		return
	}
	shown := BuiltinNotice()
	u.mu.Lock()
	cb := u.onNotice
	u.mu.Unlock()
	if cb == nil || !NoticePending(shown) {
		return
	}
	if cb(shown) {
		MarkNoticeSeen(shown)
	}
}

func manifestStageable(manifest *UpdateManifest) bool {
	if manifest.URL == "" || manifest.Hash == "" {
		return false
	}
	if !isSHA256Hex(manifest.Hash) || !updateURLAllowed(baseURL, manifest.URL) {
		log.Printf("[update] refusing update manifest: hash is not SHA-256 hex or url is outside the update channel")
		return false
	}
	return true
}

func alreadyStaged(manifest *UpdateManifest) bool {
	st, _ := readUpdateState()
	if st == nil || !strings.EqualFold(st.Sha256, manifest.Hash) {
		return false
	}
	_, err := os.Stat(st.Tarball)
	return err == nil
}

func (u *Updater) downloadAndVerify(manifest *UpdateManifest) string {
	tarPath := u.stagedTarPath(manifest.Hash)
	if err := downloadFile(manifest.URL, tarPath); err != nil {
		return ""
	}
	sum, err := sha256File(tarPath)
	if err != nil || !strings.EqualFold(sum, manifest.Hash) {
		_ = os.Remove(tarPath)
		ReportVerifyFailed(manifest.Version, "bundle SHA-256 does not match update.json")
		return ""
	}

	if outcome, _ := VerifyStagedBundle(tarPath, manifest.Hash, u.sigManifestURL(), u.currentVersion); !outcome.OK {
		_ = os.Remove(tarPath)
		ReportVerifyFailed(manifest.Version, outcome.Reason)
		return ""
	}
	return tarPath
}

var (
	auditMu sync.RWMutex
	auditFn func(event, severity string, fields map[string]string)
)

func SetAudit(f func(event, severity string, fields map[string]string)) {
	auditMu.Lock()
	auditFn = f
	auditMu.Unlock()
}

func ReportVerifyFailed(version, reason string) {
	audit("update_verify_failed", "high", map[string]string{"version": version, "reason": reason})
}

func audit(event, severity string, fields map[string]string) {
	auditMu.RLock()
	f := auditFn
	auditMu.RUnlock()
	if f != nil {
		f(event, severity, fields)
	}
}

func (u *Updater) stageManifest(manifest *UpdateManifest) {
	if !manifestStageable(manifest) {
		return
	}

	if alreadyStaged(manifest) {
		u.markReady(manifest.Version, manifest.Hash)
		return
	}

	tarPath := u.downloadAndVerify(manifest)
	if tarPath == "" {
		return
	}

	if err := writeUpdateState(stagedState{
		Version: manifest.Version,
		Tarball: tarPath,
		Sha256:  manifest.Hash,
	}); err != nil {
		return
	}
	u.markReady(manifest.Version, manifest.Hash)
}

func (u *Updater) markReady(version, hash string) {
	u.mu.Lock()
	u.updateReadyToApply = true
	u.pendingUpdateVersion = version
	u.pendingUpdateHash = hash
	fireReady := !u.readyFired && u.onReady != nil
	if fireReady {
		u.readyFired = true
	}
	cb := u.onReady
	u.mu.Unlock()
	if fireReady {
		cb(version)
	}
	u.notifyDaemon(hash, version)
}

const (
	notifyMaxHashLen    = 128
	notifyMaxVersionLen = 64
)

func (u *Updater) SetDaemonTokenFunc(fn func() string) {
	u.mu.Lock()
	u.daemonTokenFunc = fn
	u.mu.Unlock()
}

func (u *Updater) notifyDaemon(hash, version string) {
	if u.daemonHandles == nil {
		return
	}
	if hash == "" || version == "" || len(hash) > notifyMaxHashLen || len(version) > notifyMaxVersionLen {
		return
	}
	port := u.daemonHandles.GetDashboardPort()
	if port <= 0 {
		return
	}
	req := newNotifyRequest(port, hash, version)
	if req == nil {
		return
	}
	u.setNotifyToken(req)
	client := &http.Client{Timeout: 3 * time.Second}
	if resp, err := client.Do(req); err == nil {
		_ = resp.Body.Close()
	}
}

func newNotifyRequest(port int, hash, version string) *http.Request {
	payload, err := json.Marshal(struct {
		Hash    string `json:"hash"`
		Version string `json:"version"`
	}{Hash: hash, Version: version})
	if err != nil {
		return nil
	}
	req, err := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/api/notify-desktop-update", port), bytes.NewReader(payload))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	return req
}

func (u *Updater) setNotifyToken(req *http.Request) {
	u.mu.Lock()
	tokenFn := u.daemonTokenFunc
	u.mu.Unlock()
	if tokenFn == nil {
		return
	}
	if tok := tokenFn(); tok != "" {
		req.Header.Set("X-SigmaShake-Token", tok)
	}
}

func (u *Updater) fetchUpdateManifest() (manifest *UpdateManifest, available bool, err error) {
	url := baseURL + manifestFileName
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		log.Printf("[update] update manifest unavailable (HTTP %d)", resp.StatusCode)
		return nil, false, fmt.Errorf("Updates are unavailable right now, and this version still runs")
	}
	var m UpdateManifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxManifestBytes)).Decode(&m); err != nil {
		return nil, false, fmt.Errorf("malformed update manifest: %w", err)
	}
	if daemon.IsDevBuildVersion(u.currentVersion) {
		log.Printf("[update] dev build %q does not self-update to published %s", u.currentVersion, m.Version)
		return &m, false, nil
	}
	if u.currentVersion != "" && !IsDowngrade(u.currentVersion, m.Version) {
		return &m, false, nil
	}
	return &m, true, nil
}

func (u *Updater) prefix() string {
	return fmt.Sprintf("%s-%s-%s", u.channel, u.os, u.arch)
}

func (u *Updater) sigManifestURL() string {
	return baseURL + sigManifestFileName
}

func (u *Updater) stagedTarPath(hash string) string {
	dir, err := appDataDir()
	if err != nil {
		dir = filepath.Join(os.TempDir(), "sigmashake-desktop-update")
	}
	return filepath.Join(dir, hash+".tar.gz")
}

func (u *Updater) ApplyUpdate() error {
	if daemon.IsDevBuildVersion(u.currentVersion) {
		log.Printf("[update] dev build %q refuses to apply a published update", u.currentVersion)
		return fmt.Errorf("dev builds do not apply published updates")
	}
	if inFlatpak() {
		return nil
	}
	st, err := readUpdateState()
	if err != nil {
		return err
	}
	if st == nil {
		return fmt.Errorf("no staged update to apply")
	}
	if rErr := retainPreviousBinaryForRollback(u.currentVersion); rErr != nil {
		log.Printf("[update] failed to retain previous binary for rollback (continuing): %v", rErr)
	}
	return applyStagedTarball(st.Tarball, st.Sha256)
}

func ApplyStagedUpdateIfReady(currentVersion string) (bool, error) {
	cleanupOldBinary()
	st, err := readUpdateState()
	if err != nil || st == nil {
		return false, nil
	}
	if daemon.IsDevBuildVersion(currentVersion) {
		log.Printf("[update] dev build %q discards staged update %s", currentVersion, st.Version)
		_ = os.Remove(st.Tarball)
		clearUpdateState()
		return false, nil
	}
	if v := strings.TrimSpace(currentVersion); v != "" && !IsDowngrade(v, st.Version) {
		_ = os.Remove(st.Tarball)
		clearUpdateState()
		return false, nil
	}
	if _, err := os.Stat(st.Tarball); err != nil {
		clearUpdateState()
		return false, nil
	}
	if rErr := retainPreviousBinaryForRollback(currentVersion); rErr != nil {
		log.Printf("[update] failed to retain previous binary for rollback (continuing): %v", rErr)
	}
	if err := applyStagedTarball(st.Tarball, st.Sha256); err != nil {
		return false, err
	}
	return true, nil
}

var (
	osExit       = os.Exit
	osExecutable = os.Executable

	relaunchCommand = exec.Command
)

func applyStagedTarball(tarPath, expectedSha string) error {
	if runtime.GOOS == "windows" {
		return fmt.Errorf("self-update not supported on windows for the Wails build")
	}
	if err := verifyStagedSha(tarPath, expectedSha); err != nil {
		return err
	}

	exePath, err := runningExePath()
	if err != nil {
		return err
	}

	newBin, mode, err := extractBinaryFromTarGz(tarPath, filepath.Base(exePath))
	if err != nil {
		return err
	}
	if len(newBin) == 0 {
		return fmt.Errorf("update bundle contained no %q binary", filepath.Base(exePath))
	}
	if mode == 0 {
		mode = 0o755
	}

	dir := filepath.Dir(exePath)
	tmpName, err := writeTempBinary(dir, newBin, mode)
	if err != nil {
		return err
	}
	if err := swapBinary(exePath, tmpName); err != nil {
		return err
	}

	refreshBundledSsg(tarPath, dir)

	clearUpdateState()
	_ = os.Remove(tarPath)

	return relaunchBinary(exePath)
}

func verifyStagedSha(tarPath, expectedSha string) error {
	sum, err := sha256File(tarPath)
	if err != nil {
		return err
	}
	if !strings.EqualFold(sum, expectedSha) {
		return fmt.Errorf("staged bundle failed re-verification (sha256 mismatch)")
	}
	return nil
}

func runningExePath() (string, error) {
	exePath, err := osExecutable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}
	return exePath, nil
}

func writeTempBinary(dir string, newBin []byte, mode os.FileMode) (string, error) {
	tmp, err := os.CreateTemp(dir, ".ssgdesk-new-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(newBin); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := os.Chmod(tmpName, mode|0o111); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return tmpName, nil
}

func swapBinary(exePath, tmpName string) error {
	oldName := exePath + ".old"
	_ = os.Remove(oldName)
	if err := os.Rename(exePath, oldName); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, exePath); err != nil {
		_ = os.Rename(oldName, exePath)
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func relaunchBinary(exePath string) error {
	cmd := relaunchCommand(exePath, os.Args[1:]...)
	cmd.Env = os.Environ()
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	if err := cmd.Start(); err != nil {
		return err
	}
	osExit(0)
	return nil
}

type stagedState struct {
	Version string `json:"version"`
	Tarball string `json:"tarball"`
	Sha256  string `json:"sha256"`
}

func appDataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".sigmashake", "desktop-update-state")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func updateStatePath() (string, error) {
	dir, err := appDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "staged-update.json"), nil
}

func readUpdateState() (*stagedState, error) {
	p, err := updateStatePath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, nil
	}
	var s stagedState
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	if s.Tarball == "" || s.Sha256 == "" || s.Version == "" {
		return nil, nil
	}
	return &s, nil
}

func writeUpdateState(s stagedState) error {
	p, err := updateStatePath()
	if err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}

func clearUpdateState() {
	if p, err := updateStatePath(); err == nil {
		_ = os.Remove(p)
	}
}

type channelPollState struct {
	NotifiedVersion string `json:"notifiedVersion"`
	NotifiedHash    string `json:"notifiedHash"`
	NotifiedAt      string `json:"notifiedAt"`
}

func channelStatePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".sigmashake")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, "desktop-update-state.json"), nil
}

func recordChannelPoll(version, hash string) error {
	p, err := channelStatePath()
	if err != nil {
		return err
	}
	data, err := json.Marshal(channelPollState{
		NotifiedVersion: version,
		NotifiedHash:    hash,
		NotifiedAt:      time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}

func cleanupOldBinary() {
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		_ = os.Remove(exe + ".old")
	}
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

var maxUncompressedTarBytes int64 = 4 << 30

func sha256GunzipFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer gz.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(gz, maxUncompressedTarBytes+1))
	if err != nil {
		return "", err
	}
	if n > maxUncompressedTarBytes {
		return "", fmt.Errorf("uncompressed bundle exceeds %d bytes", maxUncompressedTarBytes)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func refreshBundledSsg(tarPath, exeDir string) {
	data, mode, err := extractBinaryFromTarGz(tarPath, "ssg")
	if err != nil || len(data) == 0 {
		return
	}
	if mode == 0 {
		mode = 0o755
	}
	binDir := filepath.Join(exeDir, "binaries")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(binDir, ".ssg-new-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	if err := os.Chmod(tmpName, mode|0o111); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	_ = os.Rename(tmpName, filepath.Join(binDir, "ssg"))
}

func extractBinaryFromTarGz(tarPath, wantBase string) ([]byte, os.FileMode, error) {
	f, err := os.Open(tarPath)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, 0, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if filepath.Base(hdr.Name) != wantBase {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, 256<<20))
		if err != nil {
			return nil, 0, err
		}
		return data, os.FileMode(hdr.Mode), nil
	}
	return nil, 0, fmt.Errorf("no %q entry found in update bundle", wantBase)
}

func downloadFile(url, dstPath string) (err error) {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return err
	}
	client := &http.Client{
		Timeout: 10 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			if !updateURLAllowed(baseURL, req.URL.String()) {
				return fmt.Errorf("redirect leaves the update channel origin")
			}
			return nil
		},
	}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("download failed (HTTP %d)", resp.StatusCode)
	}
	f, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		_ = f.Close()
		if err != nil {
			_ = os.Remove(dstPath)
		}
	}()
	n, err := io.Copy(f, io.LimitReader(resp.Body, maxBundleBytes+1))
	if err != nil {
		return err
	}
	if n > maxBundleBytes {
		return fmt.Errorf("download exceeds the %d byte limit", maxBundleBytes)
	}
	return nil
}

func currentOS() string {
	switch strings.ToLower(goOS()) {
	case "darwin":
		return "macos"
	case "windows":
		return "win"
	default:
		return "linux"
	}
}

func currentArch() string {
	switch strings.ToLower(goArch()) {
	case "arm64":
		return "arm64"
	default:
		return "x64"
	}
}

var goOS = func() string { return strings.ToLower(goRuntimeOS()) }
var goArch = func() string { return strings.ToLower(goRuntimeArch()) }

func goRuntimeOS() string {
	return runtime.GOOS
}

func goRuntimeArch() string {
	return runtime.GOARCH
}

var updateKeyTable = map[string]string{
	"desktop-update-v1": UPDATE_SIGNING_PUBKEY,
}

const maxKidReasonLen = 64

func updateKeyForKid(kid string) (pubHex, reason string) {
	if signingPubkeyForVerify != UPDATE_SIGNING_PUBKEY {
		return signingPubkeyForVerify, ""
	}
	if kid == "" {
		return "", "signed manifest has an empty kid"
	}
	if key := updateKeyTable[kid]; key != "" {
		return key, ""
	}
	shown := kid
	if len(shown) > maxKidReasonLen {
		shown = shown[:maxKidReasonLen] + "..."
	}
	return "", fmt.Sprintf("signed manifest kid %q is not a known update-signing key id", shown)
}
