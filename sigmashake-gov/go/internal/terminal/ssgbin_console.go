package terminal

import (
	"debug/pe"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	peSubsystemWindowsGUI = 2
	peSubsystemWindowsCUI = 3
)

var ssgBinIsWindows = runtime.GOOS == "windows"

func resolveSsgBin() (string, error) {
	p, err := resolveSsgBinPath()
	if err != nil {
		return "", err
	}
	return preferConsoleSsgBin(p), nil
}

func preferConsoleSsgBin(path string) string {
	if !ssgBinIsWindows || peSubsystem(path) != peSubsystemWindowsGUI {
		return path
	}
	ext := filepath.Ext(path)
	twin := strings.TrimSuffix(path, ext) + "-console" + ext
	if peSubsystem(twin) != peSubsystemWindowsCUI {
		return path
	}
	return twin
}

func peSubsystem(path string) uint16 {
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
		return 0
	}
	f, err := pe.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	switch oh := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		return oh.Subsystem
	case *pe.OptionalHeader32:
		return oh.Subsystem
	}
	return 0
}
