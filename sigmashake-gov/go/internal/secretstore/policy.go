package secretstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type marker struct {
	Backend string `json:"backend"`
	Since   string `json:"since"`
}

type policyStore struct {
	mode Mode
	file *fileStore
	os   osBackend
	now  func() time.Time
}

func newPolicyStore(mode Mode, home string, osb osBackend) *policyStore {
	return &policyStore{mode: mode, file: newFileStore(home), os: osb, now: time.Now}
}

func (p *policyStore) keychainRequired() bool {
	data, rerr := p.file.readPath(p.file.markerPath())
	if errors.Is(rerr, ErrNotFound) {
		return false
	}
	if rerr != nil {
		return true
	}
	var m marker
	if json.Unmarshal(data, &m) != nil {
		return true
	}
	return m.Backend == BackendKeychain
}

func (p *policyStore) ensureKeychain() (osBackend, error) {
	if p.os == nil {
		return nil, &UnavailableError{
			Reason:      ReasonToolMissing,
			Remediation: "no OS keychain backend is available on this system; use token_store=file to keep the 0600 file",
		}
	}
	if err := p.os.probe(); err != nil {
		var ue *UnavailableError
		if errors.As(err, &ue) {
			return nil, ue
		}
		return nil, &UnavailableError{Reason: ReasonDenied, Remediation: "the OS keychain probe failed; unlock the keychain or use token_store=file", Cause: err}
	}
	return p.os, nil
}

func (p *policyStore) resolve() (osBackend, error) {
	switch p.mode {
	case ModeFile:
		return nil, nil
	case ModeKeychain:
		return p.ensureKeychain()
	case ModeAuto:
		if p.keychainRequired() {
			return p.ensureKeychain()
		}
		if p.os != nil && p.os.probe() == nil {
			return p.os, nil
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("secretstore: unknown token store mode %q", string(p.mode))
	}
}

func (p *policyStore) Get(it Item) ([]byte, error) {
	if err := validateItem(it); err != nil {
		return nil, err
	}
	osb, err := p.resolve()
	if err != nil {
		return nil, err
	}
	if osb == nil {
		return p.file.Get(it)
	}
	return osb.get(it)
}

func (p *policyStore) Put(it Item, v []byte) error {
	if err := validateItem(it); err != nil {
		return err
	}
	osb, err := p.resolve()
	if err != nil {
		return err
	}
	if osb == nil {
		return p.file.Put(it, v)
	}
	if len(v) == 0 {
		return errors.New("secretstore: empty secret")
	}
	if err := osb.put(it, v); err != nil {
		return err
	}
	return p.writeMarker()
}

func (p *policyStore) Delete(it Item) error {
	if err := validateItem(it); err != nil {
		return err
	}
	osb, err := p.resolve()
	if err != nil {
		return err
	}
	if osb == nil {
		return p.file.Delete(it)
	}
	if err := osb.delete(it); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	return nil
}

func (p *policyStore) Backend() string {
	osb, err := p.resolve()
	if err != nil {
		return BackendUnavailable
	}
	if osb == nil {
		return BackendFile
	}
	return BackendKeychain
}

func (p *policyStore) writeMarker() error {
	if p.keychainRequiredStrict() {
		return nil
	}
	data, err := json.Marshal(marker{Backend: BackendKeychain, Since: p.now().UTC().Format(time.RFC3339)})
	if err != nil {
		return err
	}
	return p.file.writeNamed(markerFile, data)
}

func (p *policyStore) keychainRequiredStrict() bool {
	data, err := p.file.readPath(p.file.markerPath())
	if err != nil {
		return false
	}
	var m marker
	return json.Unmarshal(data, &m) == nil && m.Backend == BackendKeychain
}
