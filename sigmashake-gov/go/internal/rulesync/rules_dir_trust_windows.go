//go:build windows

package rulesync

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	windowsOwnerOf    = windowsOwnerSID
	windowsSelfSID    = windowsCurrentUserSID
	windowsProfileDir = windowsUserProfileDir
	windowsProfileRaw = windowsUserProfileDirRaw
	windowsDACLOf     = windowsDACL
	windowsLinkTag    = windowsReparseTag
	windowsLabelOf    = windowsLabel
)

func ancestorCheckStop(cwd, walkStop string) string {
	return tokenAncestorStop(cleanDirKey(cwd), windowsProfileDir(), true)
}

func windowsTrust() (ownerTrust, error) {
	self, err := windowsSelfSID()
	if err != nil {
		return ownerTrust{}, fmt.Errorf("the SID of the current user cannot be read: %w", err)
	}
	return ownerTrust{
		self:       self,
		profile:    windowsProfileDir(),
		profileRaw: windowsProfileRaw(),
		ownerOf:    windowsOwnerOf,
		fold:       true,
		daclOf:     windowsDACLOf,
		linkTag:    windowsLinkTag,
		labelOf:    windowsLabelOf,
	}, nil
}

func candidateTrustedOS(candidate string) bool {
	return refusalReason(candidate) == ""
}

func refusalReason(candidate string) string {
	if rootLevelCandidate(candidate) {
		return candidate + " is at the root of a volume, which any local user can create"
	}
	t, err := windowsTrust()
	if err != nil {
		return candidate + ": " + err.Error()
	}
	return t.refusal(candidate)
}

func ancestorRefusalOS(candidate, stop string) string {
	t, err := windowsTrust()
	if err != nil {
		return "ancestor " + candidate + ": " + err.Error()
	}
	return t.ancestorRefusal(candidate, stop)
}

func entryRefusalOS(path string) string {
	t, err := windowsTrust()
	if err != nil {
		return path + ": " + err.Error()
	}
	return t.entryRefusal(path)
}

func sharedWritableDir(string) bool { return false }

func windowsOwnerSID(path string) (string, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return "", err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return "", err
	}
	if owner == nil {
		return "", errors.New("the security descriptor has no owner")
	}
	return owner.String(), nil
}

func windowsDACL(path string) (daclInfo, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return daclInfo{}, err
	}
	defer runtime.KeepAlive(sd)
	acl, _, err := sd.DACL()
	if err != nil {
		return daclInfo{}, err
	}
	if acl == nil {
		return daclInfo{Null: true}, nil
	}
	out := daclInfo{ACEs: make([]aceInfo, 0, acl.AceCount)}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return daclInfo{}, err
		}
		info := aceInfo{Type: ace.Header.AceType, Flags: ace.Header.AceFlags}
		if info.Type == aceTypeAllowed || info.Type == aceTypeAllowedCB {
			info.Mask = uint32(ace.Mask)
			info.SID = (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		}
		out.ACEs = append(out.ACEs, info)
	}
	return out, nil
}

func windowsReparseTag(path string) (uint32, bool, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, false, err
	}
	var fd windows.Win32finddata
	h, err := windows.FindFirstFile(p, &fd)
	if err != nil {
		return 0, false, err
	}
	_ = windows.FindClose(h)
	if fd.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		return 0, false, nil
	}
	return fd.Reserved0, true, nil
}

func windowsCurrentUserSID() (string, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}

func windowsUserProfileDirRaw() string {
	tok, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return ""
	}
	defer tok.Close()
	dir, err := tok.GetUserProfileDirectory()
	if err != nil {
		return ""
	}
	return dir
}

func windowsUserProfileDir() string {
	dir := windowsUserProfileDirRaw()
	if dir == "" {
		return ""
	}
	real, err := resolveReal(dir)
	if err != nil {
		return ""
	}
	return real
}

const systemMandatoryLabelACEType = 0x11

func windowsLabel(path string) (labelInfo, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.LABEL_SECURITY_INFORMATION)
	if err != nil {
		return labelInfo{}, err
	}
	defer runtime.KeepAlive(sd)
	acl, _, err := sd.SACL()
	if err != nil {
		if errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) {
			return labelInfo{}, nil
		}
		return labelInfo{}, err
	}
	if acl == nil {
		return labelInfo{}, nil
	}
	return labelFromACL(acl)
}

func labelFromACL(acl *windows.ACL) (labelInfo, error) {
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return labelInfo{}, err
		}
		if ace.Header.AceType != systemMandatoryLabelACEType || ace.Header.AceFlags&aceInheritOnly != 0 {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		rid, ok := integrityRID(sid)
		if !ok {
			return labelInfo{}, fmt.Errorf("the integrity label SID %q cannot be read", sid)
		}
		return labelInfo{Present: true, RID: rid}, nil
	}
	return labelInfo{}, nil
}
