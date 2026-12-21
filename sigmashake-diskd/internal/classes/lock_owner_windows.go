//go:build windows

package classes

import (
	"os"
	"syscall"
	"unsafe"
)

var procGetNamedSecurityInfoW = syscall.NewLazyDLL("advapi32.dll").NewProc("GetNamedSecurityInfoW")

const (
	seFileObject             = 1
	ownerSecurityInformation = 1
)

func ownedByMe(path string, _ os.FileInfo) bool {
	me, err := currentUserSID()
	if err != nil {
		return false
	}
	owner, err := fileOwnerSID(path)
	return err == nil && owner == me
}

func currentUserSID() (string, error) {
	tok, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer tok.Close()
	u, err := tok.GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String()
}

func fileOwnerSID(path string) (string, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	var owner *syscall.SID
	var sd uintptr
	r, _, _ := procGetNamedSecurityInfoW.Call(
		uintptr(unsafe.Pointer(p)),
		seFileObject,
		ownerSecurityInformation,
		uintptr(unsafe.Pointer(&owner)),
		0, 0, 0,
		uintptr(unsafe.Pointer(&sd)),
	)
	if r != 0 {
		return "", syscall.Errno(r)
	}
	defer syscall.LocalFree(syscall.Handle(sd))
	return owner.String()
}
