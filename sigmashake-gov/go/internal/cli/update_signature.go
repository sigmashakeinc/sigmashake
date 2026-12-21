package cli

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
)

const updateSigSchema = 1

const updateSigPlatformAll = "all"

var UpdateSigningPublicKeyHex = ""

var updateSigGOOS = runtime.GOOS

func updateSigningRequiredOn(goos string) bool {
	return goos == "windows"
}

func updateSigningBlocked() bool {
	return strings.TrimSpace(UpdateSigningPublicKeyHex) == "" && updateSigningRequiredOn(updateSigGOOS)
}

var (
	updateInstallMethodOnce   sync.Once
	updateInstallMethodCached string
)

var updateInstallMethodNow = func() string {
	updateInstallMethodOnce.Do(func() {
		updateInstallMethodCached = updateDetectInstallMethod(updateExecPath())
	})
	return updateInstallMethodCached
}

func updateStandaloneSigningBlocked() bool {
	return updateSigningBlocked() && updateInstallMethodNow() == "standalone"
}

const updateSigningNoKeyReason = "this Windows build has no update signing public key, so it cannot verify the update (refusing an unsigned update)"

const updateSigningReinstallHint = updateInstallPs1Cmd

var updateCDNSigJSONFmt = updateReleasesBase + "/download/ssg-v%s/checksums.sha256.sig.json"

type updateSigManifest struct {
	Schema   int    `json:"schema"`
	Version  string `json:"version"`
	SHA256   string `json:"sha256"`
	Platform string `json:"platform"`
}

type updateSigDoc struct {
	Schema    int               `json:"schema"`
	Kid       string            `json:"kid,omitempty"`
	Manifest  updateSigManifest `json:"manifest"`
	Signature string            `json:"signature"`
}

func updateCanonicalManifest(m updateSigManifest) ([]byte, error) {
	return json.Marshal([]any{m.Schema, m.Version, m.SHA256, m.Platform})
}

const (
	updateSigStatusVerified = "true"
	updateSigStatusFailed   = "false"
	updateSigStatusInert    = "inert"
)

func updateVerifySignature(checksumsBytes []byte, version, platform string) (status string, err error) {
	if strings.TrimSpace(UpdateSigningPublicKeyHex) == "" {
		return updateVerifySignatureNoKey()
	}

	sigURL := fmt.Sprintf(updateCDNSigJSONFmt, version)
	sigBytes, dlErr := updateHTTPGetBytes(sigURL, 30_000)
	if dlErr != nil {
		return "", fmt.Errorf("could not fetch update signature: %s", dlErr.Error())
	}

	var doc updateSigDoc
	if jErr := json.Unmarshal(sigBytes, &doc); jErr != nil {
		return "", fmt.Errorf("malformed signature document: %s", jErr.Error())
	}

	if doc.Schema != updateSigSchema || doc.Manifest.Schema != updateSigSchema {
		return "", fmt.Errorf("signature schema mismatch (doc=%d manifest=%d, want %d)",
			doc.Schema, doc.Manifest.Schema, updateSigSchema)
	}

	pub, pkErr := updateBakedPublicKey()
	if pkErr != nil {
		return "", pkErr
	}
	if sigErr := updateCheckManifestSignature(pub, doc); sigErr != nil {
		return "", sigErr
	}

	if bindErr := updateCheckReleaseBinding(doc, version, platform); bindErr != nil {
		return "", bindErr
	}

	got := sha256.Sum256(checksumsBytes)
	gotHex := hex.EncodeToString(got[:])
	if !strings.EqualFold(doc.Manifest.SHA256, gotHex) {
		return "", fmt.Errorf("signature hash-binding mismatch: checksums.sha256 does not match the signed manifest")
	}

	return updateSigStatusVerified, nil
}

func updateVerifySignatureNoKey() (status string, err error) {
	if updateSigningRequiredOn(updateSigGOOS) {
		return "", errors.New(updateSigningNoKeyReason)
	}
	fmt.Fprintln(os.Stderr, "[ssg] signature verification inert — no public key baked")
	return updateSigStatusInert, nil
}

func updateBakedPublicKey() (ed25519.PublicKey, error) {
	pubDER, hexErr := hex.DecodeString(strings.TrimSpace(UpdateSigningPublicKeyHex))
	if hexErr != nil {
		return nil, fmt.Errorf("invalid baked public key: %s", hexErr.Error())
	}
	pubAny, parseErr := x509.ParsePKIXPublicKey(pubDER)
	if parseErr != nil {
		return nil, fmt.Errorf("invalid baked public key: %s", parseErr.Error())
	}
	pub, ok := pubAny.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("baked public key is not Ed25519")
	}
	return pub, nil
}

func updateCheckManifestSignature(pub ed25519.PublicKey, doc updateSigDoc) error {
	message, mErr := updateCanonicalManifest(doc.Manifest)
	if mErr != nil {
		return fmt.Errorf("could not canonicalize manifest: %s", mErr.Error())
	}
	sigRaw, sErr := hex.DecodeString(strings.TrimSpace(doc.Signature))
	if sErr != nil {
		return fmt.Errorf("invalid signature hex: %s", sErr.Error())
	}
	if !ed25519.Verify(pub, message, sigRaw) {
		return fmt.Errorf("signature verification failed")
	}
	return nil
}

func updateCheckReleaseBinding(doc updateSigDoc, version, platform string) error {
	if doc.Manifest.Version != version {
		return fmt.Errorf("signed version %q does not match the update version %q (refusing a replayed release)",
			doc.Manifest.Version, version)
	}
	if doc.Manifest.Platform != updateSigPlatformAll && doc.Manifest.Platform != platform {
		return fmt.Errorf("signed platform %q does not match this platform %q",
			doc.Manifest.Platform, platform)
	}
	return nil
}
