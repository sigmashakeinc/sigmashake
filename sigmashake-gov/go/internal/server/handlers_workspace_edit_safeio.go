package server

import (
	"errors"
	"path/filepath"
)

var errWseditPathChanged = errors.New("workspace path changed during access")

var wseditPreAccessHook func()

func wseditRunPreAccessHook() {
	if h := wseditPreAccessHook; h != nil {
		h()
	}
}

func wseditRel(realRoot, target string) (string, error) {
	rel, err := filepath.Rel(realRoot, target)
	if err != nil {
		return "", errWseditPathChanged
	}
	return rel, nil
}

const wseditReadCap = wseditMaxEditBytes

func wseditReadFile(realRoot, target string) ([]byte, error) {
	rel, err := wseditRel(realRoot, target)
	if err != nil {
		return nil, err
	}
	return safeReadUnderRoot(realRoot, rel, wseditReadCap)
}

func wseditWriteFile(realRoot, target string, data []byte) error {
	rel, err := wseditRel(realRoot, target)
	if err != nil {
		return err
	}
	return safeWriteUnderRoot(realRoot, rel, data, 0o644)
}

func wseditReadPortable(realRoot, target string) ([]byte, error) {
	rel, err := wseditRel(realRoot, target)
	if err != nil {
		return nil, err
	}
	return safeReadPortable(realRoot, rel, wseditReadCap)
}

func wseditWritePortable(realRoot, target string, data []byte) error {
	rel, err := wseditRel(realRoot, target)
	if err != nil {
		return err
	}
	return safeWritePortable(realRoot, rel, data, 0o644)
}
