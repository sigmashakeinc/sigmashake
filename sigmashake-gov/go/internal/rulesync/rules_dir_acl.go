package rulesync

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	sidAdministrators   = "S-1-5-32-544"
	sidSystem           = "S-1-5-18"
	sidCreatorOwner     = "S-1-3-0"
	sidTrustedInstaller = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
)

const (
	aceFileWriteData      uint32 = 0x00000002
	aceFileAppendData     uint32 = 0x00000004
	aceFileWriteEA        uint32 = 0x00000010
	aceFileDeleteChild    uint32 = 0x00000040
	aceFileWriteAttrs     uint32 = 0x00000100
	aceDelete             uint32 = 0x00010000
	aceWriteDAC           uint32 = 0x00040000
	aceWriteOwner         uint32 = 0x00080000
	aceGenericAll         uint32 = 0x10000000
	aceGenericWrite       uint32 = 0x40000000
	aceTypeAllowed        uint8  = 0
	aceTypeDenied         uint8  = 1
	aceTypeDeniedObject   uint8  = 6
	aceTypeAllowedCB      uint8  = 9
	aceTypeDeniedCB       uint8  = 10
	aceTypeDeniedCBObject uint8  = 12
	aceInheritOnly        uint8  = 0x08
)

const entryWriteMask = aceFileWriteData | aceFileAppendData | aceFileWriteEA | aceFileDeleteChild |
	aceFileWriteAttrs | aceDelete | aceWriteDAC | aceWriteOwner | aceGenericWrite | aceGenericAll

const ancestorWriteMask = aceFileDeleteChild | aceDelete | aceWriteDAC | aceWriteOwner |
	aceGenericWrite | aceGenericAll

type aceInfo struct {
	Type  uint8
	Flags uint8
	Mask  uint32
	SID   string
}

type daclInfo struct {
	Null bool
	ACEs []aceInfo
}

func trustedSIDs(self string) map[string]bool {
	set := map[string]bool{sidAdministrators: true, sidSystem: true, sidTrustedInstaller: true, sidCreatorOwner: true}
	if self != "" {
		set[self] = true
	}
	return set
}

func trustedOwner(owner, self string) bool {
	if owner == "" {
		return false
	}
	switch owner {
	case sidAdministrators, sidSystem, sidTrustedInstaller:
		return true
	}
	return self != "" && owner == self
}

func daclWriteRefusal(d daclInfo, trusted map[string]bool, mask uint32) string {
	if d.Null {
		return "has no DACL (every user has full access)"
	}
	for _, a := range d.ACEs {
		switch a.Type {
		case aceTypeAllowed, aceTypeAllowedCB:
			if a.Flags&aceInheritOnly != 0 {
				continue
			}
			if hit := a.Mask & mask; hit != 0 && !trusted[a.SID] {
				return fmt.Sprintf("grants write access (rights 0x%08x) to %s, which is not the current user, Administrators, SYSTEM or TrustedInstaller", hit, a.SID)
			}
		case aceTypeDenied, aceTypeDeniedObject, aceTypeDeniedCB, aceTypeDeniedCBObject:
			continue
		default:
			return fmt.Sprintf("has an ACE of type %d that cannot be checked", a.Type)
		}
	}
	return ""
}

const reparseNameSurrogate uint32 = 0x20000000

func reparseTagIsLink(tag uint32) bool {
	return tag&reparseNameSurrogate != 0
}

func reparseRefusal(candidate, stop string, fold bool, tagOf func(path string) (tag uint32, reparse bool, err error)) string {
	for _, p := range ancestorsOf(candidate) {
		if filepath.Dir(p) == p {
			break
		}
		if stop != "" && pathsEqual(p, cleanAbs(stop), fold) {
			break
		}
		tag, reparse, err := tagOf(p)
		if err != nil {
			return fmt.Sprintf("%s cannot be checked for a link: %v", p, err)
		}
		if reparse && reparseTagIsLink(tag) {
			return fmt.Sprintf("%s is a symbolic link or junction", p)
		}
	}
	return ""
}

func pathsEqual(a, b string, fold bool) bool {
	return underDirMode(a, b, fold) && underDirMode(b, a, fold)
}

const integrityMedium uint32 = 0x2000

type labelInfo struct {
	Present bool
	RID     uint32
}

func integrityRID(sid string) (uint32, bool) {
	const prefix = "S-1-16-"
	rest, ok := strings.CutPrefix(sid, prefix)
	if !ok || rest == "" {
		return 0, false
	}
	n, err := strconv.ParseUint(rest, 10, 32)
	if err != nil {
		return 0, false
	}
	return uint32(n), true
}

func labelRefusal(path string, l labelInfo) string {
	if !l.Present || l.RID >= integrityMedium {
		return ""
	}
	return fmt.Sprintf("%s has the mandatory integrity level 0x%04x, below Medium", path, l.RID)
}

func tokenAncestorStop(cwd, profile string, fold bool) string {
	if profile != "" && underDirMode(cwd, profile, fold) {
		return profile
	}
	return ""
}
