package config

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
)

func SidecarRequireSig() bool {
	return os.Getenv("SSG_MAS_SIDECAR_REQUIRE_SIG") == "1"
}

func InstallID() string {
	raw, err := os.ReadFile(Path("install.id"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func SidecarHMACKey(installID string) []byte {
	if installID == "" {
		return nil
	}
	ikm, err := hex.DecodeString(installID)
	if err != nil {
		return nil
	}
	const info = "ssg-sidecar-v1"
	h := hmac.New(sha256.New, []byte(info))
	h.Write(ikm)
	return h.Sum(nil)
}

func SidecarMAC(key []byte, filename string, content []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(filename))
	h.Write([]byte(":"))
	h.Write(content)
	return h.Sum(nil)
}

func SidecarRead(name string) (string, bool) {
	contentBytes, err := os.ReadFile(Path(name))
	if err != nil {
		return "", false
	}

	key := SidecarHMACKey(InstallID())
	if key == nil {
		return "", false
	}

	sigBytes, err := os.ReadFile(Path(name + ".sig"))
	if err != nil {
		return "", false
	}

	gotMAC, err := hex.DecodeString(strings.TrimSpace(string(sigBytes)))
	if err != nil {
		return "", false
	}
	wantMAC := SidecarMAC(key, name, contentBytes)
	if !hmac.Equal(wantMAC, gotMAC) {
		return "", false
	}
	return strings.TrimSpace(string(contentBytes)), true
}
