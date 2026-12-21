package fleetsig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var TrustedKeysJSON string

const KeyringVersion = 1

type PinnedKey struct {
	Kid      string `json:"kid"`
	SPKIHex  string `json:"spki_hex"`
	PinnedAt int64  `json:"pinned_at"`
}

type Keyring struct {
	Version  int         `json:"version"`
	FleetURL string      `json:"fleet_url"`
	OrgID    string      `json:"org_id"`
	Keys     []PinnedKey `json:"keys"`
}

var ErrKeyringMismatch = errors.New("fleetsig: pinned keyring belongs to another fleet or org")

func LoadTrustSet(keyringPath string, fetch func() ([]Key, error)) (*TrustSet, Source, error) {
	return LoadTrustSetFor(keyringPath, "", "", fetch)
}

func LoadTrustSetFor(keyringPath, fleetURL, orgID string, fetch func() ([]Key, error)) (*TrustSet, Source, error) {
	none := newTrustSet(SourceNone)

	if s := strings.TrimSpace(TrustedKeysJSON); s != "" {
		return loadBakedTrustSet(none, s)
	}

	if keyringPath != "" {
		if ts, src, done, err := loadPinnedTrustSet(none, keyringPath, fleetURL, orgID); done {
			return ts, src, err
		}
	}

	if fetch == nil || keyringPath == "" {
		return none, SourceNone, nil
	}
	return pinTrustSetTOFU(none, keyringPath, fleetURL, orgID, fetch)
}

func loadBakedTrustSet(none *TrustSet, s string) (*TrustSet, Source, error) {
	var keys []Key
	if err := json.Unmarshal([]byte(s), &keys); err != nil {
		return none, SourceNone, fmt.Errorf("fleetsig: baked key list is not valid JSON")
	}
	ts, err := newSetFromKeys(SourceBaked, keys)
	if err != nil {
		return none, SourceNone, err
	}
	return ts, SourceBaked, nil
}

func loadPinnedTrustSet(none *TrustSet, keyringPath, fleetURL, orgID string) (ts *TrustSet, src Source, done bool, err error) {
	kr, err := readKeyring(keyringPath)
	switch {
	case err == nil:
		ts, src, err := pinnedKeyringSet(none, kr, fleetURL, orgID)
		return ts, src, true, err
	case errors.Is(err, os.ErrNotExist):
		return nil, SourceNone, false, nil
	default:
		return none, SourceNone, true, err
	}
}

func pinnedKeyringSet(none *TrustSet, kr *Keyring, fleetURL, orgID string) (*TrustSet, Source, error) {
	if (kr.FleetURL != "" && fleetURL != "" && kr.FleetURL != fleetURL) ||
		(kr.OrgID != "" && orgID != "" && kr.OrgID != orgID) {
		return none, SourceNone, ErrKeyringMismatch
	}
	keys := make([]Key, 0, len(kr.Keys))
	for _, k := range kr.Keys {
		keys = append(keys, Key{Kid: k.Kid, SPKIHex: k.SPKIHex})
	}
	ts, err := newSetFromKeys(SourcePinned, keys)
	if err != nil {
		return none, SourceNone, err
	}
	return ts, SourcePinned, nil
}

func pinTrustSetTOFU(none *TrustSet, keyringPath, fleetURL, orgID string, fetch func() ([]Key, error)) (*TrustSet, Source, error) {
	keys, err := fetch()
	if err != nil {
		return none, SourceNone, fmt.Errorf("fleetsig: signing key fetch failed: %w", err)
	}
	ts, err := newSetFromKeys(SourcePinned, keys)
	if err != nil {
		return none, SourceNone, err
	}
	kr := Keyring{Version: KeyringVersion, FleetURL: fleetURL, OrgID: orgID}
	now := time.Now().UnixMilli()
	for _, kid := range ts.kids {
		kr.Keys = append(kr.Keys, PinnedKey{Kid: kid, SPKIHex: ts.spki[kid], PinnedAt: now})
	}
	if err := writeKeyringAtomic(keyringPath, kr); err != nil {
		return none, SourceNone, err
	}
	return ts, SourcePinned, nil
}

const maxKeyringBytes = 64 << 10

func readKeyring(path string) (*Keyring, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxKeyringBytes {
		return nil, fmt.Errorf("fleetsig: keyring is not a regular file of bounded size")
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("fleetsig: keyring is group or world writable")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var kr Keyring
	if err := json.Unmarshal(raw, &kr); err != nil {
		return nil, fmt.Errorf("fleetsig: keyring is not valid JSON")
	}
	if kr.Version != KeyringVersion {
		return nil, fmt.Errorf("fleetsig: keyring version %d is not supported", kr.Version)
	}
	return &kr, nil
}

func writeKeyringAtomic(path string, kr Keyring) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("fleetsig: cannot create keyring directory")
	}
	raw, err := json.MarshalIndent(kr, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(dir, ".fleet-keyring-*.tmp")
	if err != nil {
		return fmt.Errorf("fleetsig: cannot create keyring file")
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := fillKeyringTemp(tmp, raw); err != nil {
		cleanup()
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		cleanup()
		return fmt.Errorf("fleetsig: keyring already exists")
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return fmt.Errorf("fleetsig: cannot save keyring")
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func fillKeyringTemp(tmp *os.File, raw []byte) error {
	if err := tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		_ = tmp.Close()
		return fmt.Errorf("fleetsig: cannot set keyring mode")
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("fleetsig: cannot write keyring")
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("fleetsig: cannot sync keyring")
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("fleetsig: cannot close keyring")
	}
	return nil
}
