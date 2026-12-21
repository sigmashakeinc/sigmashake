package cli

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

func fleetDeviceKeyDir() string         { return config.Path("keys") }
func fleetDeviceKeyPrivatePath() string { return filepath.Join(fleetDeviceKeyDir(), "device.key") }
func fleetDeviceKeyPublicPath() string  { return filepath.Join(fleetDeviceKeyDir(), "device.pub") }

const fleetDeviceProofPrefix = "ssg-fleet-enroll-v1\n"

func fleetEnsureDeviceKey() (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(fleetDeviceKeyPrivatePath())
	if err == nil {
		return fleetDeviceKeyFromPrivate(raw)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read device key: %w", err)
	}
	priv, privDER, pubDER, err := fleetNewDeviceKeyDER()
	if err != nil {
		return nil, err
	}
	return fleetPersistDeviceKey(priv, privDER, pubDER)
}

func fleetNewDeviceKeyDER() (priv ed25519.PrivateKey, privDER, pubDER []byte, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("generate device key: %w", err)
	}
	privDER, err = x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("encode device key: %w", err)
	}
	pubDER, err = x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("encode device key: %w", err)
	}
	return priv, privDER, pubDER, nil
}

func fleetPersistDeviceKey(priv ed25519.PrivateKey, privDER, pubDER []byte) (ed25519.PrivateKey, error) {
	if err := os.MkdirAll(fleetDeviceKeyDir(), 0o700); err != nil {
		return nil, fmt.Errorf("create key directory: %w", err)
	}
	keysHardenWindowsACL(fleetDeviceKeyDir())
	f, err := os.OpenFile(fleetDeviceKeyPrivatePath(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			raw, rerr := os.ReadFile(fleetDeviceKeyPrivatePath())
			if rerr != nil {
				return nil, fmt.Errorf("read device key: %w", rerr)
			}
			return fleetDeviceKeyFromPrivate(raw)
		}
		return nil, fmt.Errorf("write device key: %w", err)
	}
	_, werr := f.Write(privDER)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(fleetDeviceKeyPrivatePath())
		return nil, fmt.Errorf("write device key: %w", errors.Join(werr, cerr))
	}
	_ = os.WriteFile(fleetDeviceKeyPublicPath(), pubDER, 0o644)
	return priv, nil
}

func fleetDeviceKeyFromPrivate(privDER []byte) (ed25519.PrivateKey, error) {
	parsed, err := x509.ParsePKCS8PrivateKey(privDER)
	if err != nil {
		return nil, fmt.Errorf("device key is not valid PKCS#8: %w", err)
	}
	priv, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("device key is not an Ed25519 key")
	}
	pubDER, err := x509.MarshalPKIXPublicKey(priv.Public())
	if err != nil {
		return nil, fmt.Errorf("encode device key: %w", err)
	}
	if cur, rerr := os.ReadFile(fleetDeviceKeyPublicPath()); rerr != nil || string(cur) != string(pubDER) {
		_ = os.WriteFile(fleetDeviceKeyPublicPath(), pubDER, 0o644)
	}
	return priv, nil
}

func fleetDeviceProofMessage(fingerprint, ts string) []byte {
	return []byte(fleetDeviceProofPrefix + fingerprint + "\n" + ts)
}

var fleetDeviceProofNow = func() time.Time { return time.Now() }

func fleetAddDevicePubkey(payload map[string]string) {
	fingerprint := payload["fingerprint"]
	if fingerprint == "" {
		fmt.Fprintln(os.Stderr, "Warning: no device proof for this enrollment — the fingerprint is empty")
		return
	}
	priv, err := fleetEnsureDeviceKey()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: no device key for this enrollment — %v\n", err)
		return
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return
	}
	ts := strconv.FormatInt(fleetDeviceProofNow().Unix(), 10)
	sig := ed25519.Sign(priv, fleetDeviceProofMessage(fingerprint, ts))
	payload["device_pubkey"] = base64.RawURLEncoding.EncodeToString(pub)
	payload["device_proof_ts"] = ts
	payload["device_proof"] = base64.RawURLEncoding.EncodeToString(sig)
}
