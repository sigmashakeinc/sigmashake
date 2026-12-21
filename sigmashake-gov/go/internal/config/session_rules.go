package config

import (
	"path/filepath"
	"strings"
)

const sessionRulesIDMaxLen = 128

var windowsReservedNames = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true,
	"com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true,
	"lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

func ValidSessionRulesID(id string) bool {
	if id == "" || len(id) > sessionRulesIDMaxLen {
		return false
	}
	if id == "." || id == ".." {
		return false
	}
	for i := 0; i < len(id); i++ {
		if !sessionRulesIDByteOK(id[i]) {
			return false
		}
	}
	stem := id
	if dot := strings.IndexByte(stem, '.'); dot >= 0 {
		stem = stem[:dot]
	}
	return !windowsReservedNames[strings.ToLower(stem)]
}

func sessionRulesIDByteOK(c byte) bool {
	switch c {
	case '.', '_', '-':
		return true
	}
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

func SessionRulesDir() string { return Path("session-rules") }

func SessionRulesPath(id string) (string, bool) {
	if !ValidSessionRulesID(id) {
		return "", false
	}
	return filepath.Join(SessionRulesDir(), id+".rules"), true
}
