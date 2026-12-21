//go:build windows

package secretstore

import (
	"errors"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/sigmashakeinc/ssg-go/internal/hostguard"
)

var dpapiEntropy = []byte("com.sigmashake.ssg/v1")

const cryptProtectUIForbidden = 0x1

const dpapiSuffix = ".dpapi"

type dpapiBackend struct {
	home  string
	files *fileStore
}

func defaultOSBackend(home string) osBackend {
	return &dpapiBackend{home: home, files: newFileStore(home)}
}

func (b *dpapiBackend) name() string { return "windows-dpapi" }

func (b *dpapiBackend) probe() error { return nil }

func (b *dpapiBackend) blobItem(it Item) Item {
	return Item{Service: it.Service, Account: it.Account + dpapiSuffix}
}

func (b *dpapiBackend) check(it Item) error {
	if err := validateItem(it); err != nil {
		return err
	}
	hostguard.Check(filepath.Join(b.home, it.Account+dpapiSuffix))
	return nil
}

func (b *dpapiBackend) get(it Item) ([]byte, error) {
	if err := b.check(it); err != nil {
		return nil, err
	}
	blob, err := b.files.Get(b.blobItem(it))
	if err != nil {
		return nil, err
	}
	plain, err := dpapiUnprotect(blob)
	if err != nil {
		return nil, &UnavailableError{
			Reason:      ReasonDenied,
			Remediation: "the DPAPI blob of this secret cannot be opened (made by another Windows user or damaged); run the token store migration again, or use token_store=file",
			Cause:       err,
		}
	}
	return plain, nil
}

func (b *dpapiBackend) put(it Item, v []byte) error {
	if err := b.check(it); err != nil {
		return err
	}
	if len(v) == 0 {
		return errors.New("secretstore: empty secret")
	}
	blob, err := dpapiProtect(v)
	if err != nil {
		return &UnavailableError{
			Reason:      ReasonDenied,
			Remediation: "DPAPI could not protect the secret; use token_store=file",
			Cause:       err,
		}
	}
	return b.files.writeNamed(it.Account+dpapiSuffix, blob)
}

func (b *dpapiBackend) delete(it Item) error {
	if err := b.check(it); err != nil {
		return err
	}
	if _, err := b.files.Get(b.blobItem(it)); errors.Is(err, ErrNotFound) {
		return ErrNotFound
	}
	return b.files.Delete(b.blobItem(it))
}

func dpapiProtect(plain []byte) ([]byte, error) {
	in := windows.DataBlob{Size: uint32(len(plain)), Data: &plain[0]}
	ent := windows.DataBlob{Size: uint32(len(dpapiEntropy)), Data: &dpapiEntropy[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, &ent, 0, nil, cryptProtectUIForbidden, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}

func dpapiUnprotect(blob []byte) ([]byte, error) {
	if len(blob) == 0 {
		return nil, errors.New("empty DPAPI blob")
	}
	in := windows.DataBlob{Size: uint32(len(blob)), Data: &blob[0]}
	ent := windows.DataBlob{Size: uint32(len(dpapiEntropy)), Data: &dpapiEntropy[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, &ent, 0, nil, cryptProtectUIForbidden, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
