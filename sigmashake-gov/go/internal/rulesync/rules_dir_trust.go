package rulesync

import (
	"fmt"
	"path/filepath"
)

var candidateTrusted = candidateTrustedOS

var ancestorRefusal = ancestorRefusalOS

var entryRefusal = entryRefusalOS

type ownerTrust struct {
	self       string
	profile    string
	ownerOf    func(path string) (string, error)
	fold       bool
	daclOf     func(path string) (daclInfo, error)
	linkTag    func(path string) (tag uint32, reparse bool, err error)
	profileRaw string
	labelOf    func(path string) (labelInfo, error)
}

func (o ownerTrust) linkStop() string {
	if o.profileRaw != "" {
		return o.profileRaw
	}
	return o.profile
}

func (o ownerTrust) trusts(candidate string) bool {
	return o.refusal(candidate) == ""
}

func (o ownerTrust) refusal(candidate string) string {
	if o.linkTag != nil {
		if reason := reparseRefusal(candidate, o.linkStop(), o.fold, o.linkTag); reason != "" {
			return reason
		}
	}
	for _, p := range []string{candidate, filepath.Dir(candidate)} {
		if reason := o.candidateDirRefusal(p); reason != "" {
			return reason
		}
	}
	return ""
}

func (o ownerTrust) candidateDirRefusal(p string) string {
	real, err := resolveReal(p)
	if err != nil {
		return fmt.Sprintf("%s cannot be resolved: %v", p, err)
	}
	if o.profile == "" || !underDirMode(real, o.profile, o.fold) {
		if reason := o.ownerRefusal(real); reason != "" {
			return reason + " and is not in the profile of the current user"
		}
	}
	return o.writeRefusal(real, entryWriteMask)
}

func (o ownerTrust) writeRefusal(path string, mask uint32) string {
	if reason := o.daclRefusal(path, mask); reason != "" {
		return reason
	}
	return o.labelRefusal(path)
}

func (o ownerTrust) labelRefusal(path string) string {
	if o.labelOf == nil {
		return ""
	}
	l, err := o.labelOf(path)
	if err != nil {
		return fmt.Sprintf("the integrity label of %s cannot be read: %v", path, err)
	}
	return labelRefusal(path, l)
}

func (o ownerTrust) ownerRefusal(path string) string {
	owner, err := o.ownerOf(path)
	if err != nil {
		return fmt.Sprintf("the owner of %s cannot be read: %v", path, err)
	}
	if o.self == "" {
		return fmt.Sprintf("%s cannot be checked: the SID of the current user is unknown", path)
	}
	if !trustedOwner(owner, o.self) {
		return fmt.Sprintf("%s is owned by %q, not by the current user, Administrators, SYSTEM or TrustedInstaller", path, owner)
	}
	return ""
}

func (o ownerTrust) daclRefusal(path string, mask uint32) string {
	if o.daclOf == nil {
		return ""
	}
	d, err := o.daclOf(path)
	if err != nil {
		return fmt.Sprintf("the DACL of %s cannot be read: %v", path, err)
	}
	if reason := daclWriteRefusal(d, trustedSIDs(o.self), mask); reason != "" {
		return path + " " + reason
	}
	return ""
}

func (o ownerTrust) ancestorRefusal(candidate, stop string) string {
	real, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return fmt.Sprintf("ancestor %s cannot be resolved: %v", candidate, err)
	}
	inHome := stop != "" && underDirMode(real, stop, o.fold)
	for _, a := range ancestorsOf(real) {
		if reason := o.ownerRefusal(a); reason != "" {
			return "ancestor " + reason
		}
		if reason := o.writeRefusal(a, ancestorWriteMask); reason != "" {
			return "ancestor " + reason
		}
		if inHome && pathsEqual(a, stop, o.fold) {
			break
		}
	}
	return ""
}

func (o ownerTrust) entryRefusal(path string) string {
	real, err := resolveReal(path)
	if err != nil {
		return fmt.Sprintf("%s cannot be resolved: %v", path, err)
	}
	if reason := o.ownerRefusal(real); reason != "" {
		return reason
	}
	return o.writeRefusal(real, entryWriteMask)
}

func rootLevelCandidate(candidate string) bool {
	parent := filepath.Dir(filepath.Dir(filepath.Clean(candidate)))
	return filepath.Dir(parent) == parent
}
