package secretstore

import (
	"errors"
	"fmt"
	"strings"
)

type Item struct {
	Service string
	Account string
}

var ItemDashboardToken = Item{Service: "com.sigmashake.ssg", Account: "dashboard.token"}

type Mode string

const (
	ModeAuto     Mode = "auto"
	ModeKeychain Mode = "keychain"
	ModeFile     Mode = "file"
)

func ParseMode(s string) (Mode, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", string(ModeAuto):
		return ModeAuto, nil
	case string(ModeKeychain):
		return ModeKeychain, nil
	case string(ModeFile):
		return ModeFile, nil
	}
	return "", fmt.Errorf("secretstore: unknown token store mode %q (want auto, keychain or file)", s)
}

const (
	BackendFile        = "file"
	BackendKeychain    = "keychain"
	BackendUnavailable = "unavailable"
)

type Store interface {
	Get(Item) ([]byte, error)
	Put(Item, []byte) error
	Delete(Item) error
	Backend() string
}

var (
	ErrNotFound     = errors.New("secretstore: item not found")
	ErrInsecureFile = errors.New("secretstore: insecure secret file")
)

type Reason string

const (
	ReasonToolMissing  Reason = "tool_missing"
	ReasonNoSessionBus Reason = "no_session_bus"
	ReasonLocked       Reason = "locked"
	ReasonTimeout      Reason = "timeout"
	ReasonDenied       Reason = "denied"
)

type UnavailableError struct {
	Reason      Reason
	Remediation string
	Cause       error
}

func (e *UnavailableError) Error() string {
	msg := "secretstore: keychain unavailable (" + string(e.Reason) + ")"
	if e.Remediation != "" {
		msg += ": " + e.Remediation
	}
	return msg
}

func (e *UnavailableError) Unwrap() error { return e.Cause }

type osBackend interface {
	name() string
	probe() error
	get(Item) ([]byte, error)
	put(Item, []byte) error
	delete(Item) error
}

func Open(mode Mode, home string) (Store, error) {
	return open(mode, home, defaultOSBackend(home))
}

func open(mode Mode, home string, osb osBackend) (Store, error) {
	if strings.TrimSpace(home) == "" {
		return nil, errors.New("secretstore: empty home directory")
	}
	m, err := ParseMode(string(mode))
	if err != nil {
		return nil, err
	}
	return newPolicyStore(m, home, osb), nil
}
