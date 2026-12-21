//go:build windows

package config

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"

	"golang.org/x/sys/windows"
)

func HardenFileACL(path string) error {
	tokenUser, err := hardenFileACLTokenUser()
	if err != nil {
		return err
	}
	sid := tokenUser.User.Sid

	oldSD, oldDACL, restoreInfo, err := hardenFileACLSnapshot(path)
	if err != nil {
		return err
	}

	acl, err := hardenFileACLBuild(sid)
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, acl, nil); err != nil {
		return fmt.Errorf("config: cannot set the ACL: %w", err)
	}

	if err := hardenFileACLReadBack(path, restoreInfo, oldDACL, oldSD); err != nil {
		return err
	}
	runtime.KeepAlive(tokenUser)
	runtime.KeepAlive(acl)
	runtime.KeepAlive(oldSD)
	return nil
}

func hardenFileACLTokenUser() (*windows.Tokenuser, error) {
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("config: cannot read the user of the process token: %w", err)
	}
	sid := tokenUser.User.Sid
	if sid == nil || !sid.IsValid() {
		return nil, errors.New("config: the user SID of the process is not valid, the ACL is not changed")
	}
	return tokenUser, nil
}

func hardenFileACLSnapshot(path string) (*windows.SECURITY_DESCRIPTOR, *windows.ACL, windows.SECURITY_INFORMATION, error) {
	oldSD, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("config: cannot read the current ACL, the file is not changed: %w", err)
	}
	oldDACL, _, derr := oldSD.DACL()
	if derr != nil && !errors.Is(derr, windows.ERROR_OBJECT_NOT_FOUND) {
		return nil, nil, 0, fmt.Errorf("config: cannot read the current DACL, the file is not changed: %w", derr)
	}
	oldControl, _, cerr := oldSD.Control()
	if cerr != nil {
		return nil, nil, 0, fmt.Errorf("config: cannot read the current ACL flags, the file is not changed: %w", cerr)
	}
	restoreInfo := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.UNPROTECTED_DACL_SECURITY_INFORMATION)
	if oldControl&windows.SE_DACL_PROTECTED != 0 {
		restoreInfo = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	return oldSD, oldDACL, restoreInfo, nil
}

func hardenFileACLBuild(sid *windows.SID) (*windows.ACL, error) {
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.GENERIC_ALL,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(sid),
		},
	}}, nil)
	if err != nil {
		return nil, fmt.Errorf("config: cannot build the ACL: %w", err)
	}
	if acl == nil {
		return nil, errors.New("config: the ACL is empty, the file is not changed")
	}
	if acl.AceCount != 1 {
		return nil, fmt.Errorf("config: the ACL has %d entries, want 1: the file is not changed", acl.AceCount)
	}
	return acl, nil
}

func hardenFileACLReadBack(path string, restoreInfo windows.SECURITY_INFORMATION, oldDACL *windows.ACL, oldSD *windows.SECURITY_DESCRIPTOR) error {
	rerr := withoutPath(hardenReadCheck(path))
	switch {
	case rerr == nil:
	case isSharingViolation(rerr):
	case !isAccessDenied(rerr):
		return fmt.Errorf("config: the read-back check after the ACL change failed (the ACL stays as set): %w", rerr)
	default:
		if perr := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, restoreInfo,
			nil, nil, oldDACL, nil); perr != nil {
			return fmt.Errorf("config: the harden was rolled back, but the old ACL could not be put back (%v) after: %w", perr, rerr)
		}
		runtime.KeepAlive(oldSD)
		return fmt.Errorf("config: the harden was rolled back: the owner could not open the file after the ACL change: %w", rerr)
	}
	return nil
}

var hardenReadCheck = func(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return f.Close()
}

func isSharingViolation(err error) bool {
	return errors.Is(err, syscall.Errno(windows.ERROR_SHARING_VIOLATION)) ||
		errors.Is(err, syscall.Errno(windows.ERROR_LOCK_VIOLATION))
}

func withoutPath(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

func isAccessDenied(err error) bool {
	return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.Errno(windows.ERROR_ACCESS_DENIED))
}
