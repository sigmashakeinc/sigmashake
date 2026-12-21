//go:build linux

package bookmarks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

const (
	docsBusName = "org.freedesktop.portal.Documents"
	docsPath    = "/org/freedesktop/portal/documents"
	docsIface   = "org.freedesktop.portal.Documents"

	addReuseExisting   uint32 = 1
	addPersistent      uint32 = 2
	addExportDirectory uint32 = 8

	defaultAppID = "com.sigmashake.Desktop"
)

type busDocs struct {
	conn   *dbus.Conn
	appID  string
	invoke func(ctx context.Context, method string, args ...any) *dbus.Call
}

func newBusDocs(conn *dbus.Conn, appID string) *busDocs {
	if appID == "" {
		appID = defaultAppID
	}
	return &busDocs{conn: conn, appID: appID}
}

func OpenSessionDocs() (Docs, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, fmt.Errorf("no session bus: %w", err)
	}
	return newBusDocs(conn, os.Getenv("FLATPAK_ID")), nil
}

func (b *busDocs) call(ctx context.Context, method string, args ...any) *dbus.Call {
	if b.invoke != nil {
		return b.invoke(ctx, method, args...)
	}
	return b.conn.Object(docsBusName, dbus.ObjectPath(docsPath)).CallWithContext(ctx, docsIface+"."+method, 0, args...)
}

func bytestring(path string) []byte { return append([]byte(path), 0) }

func (b *busDocs) Lookup(ctx context.Context, path string) (string, error) {
	var id string
	if err := b.call(ctx, "Lookup", bytestring(path)).Store(&id); err != nil {
		return "", err
	}
	return id, nil
}

func (b *busDocs) Info(ctx context.Context, docID string) (string, error) {
	var raw []byte
	var apps map[string][]string
	if err := b.call(ctx, "Info", docID).Store(&raw, &apps); err != nil {
		return "", err
	}
	return strings.TrimRight(string(raw), "\x00"), nil
}

func (b *busDocs) Persist(ctx context.Context, path string) (string, error) {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", path, err)
	}
	defer unix.Close(fd)
	var ids []string
	var extra map[string]dbus.Variant
	err = b.call(ctx, "AddFull",
		[]dbus.UnixFD{dbus.UnixFD(fd)},
		addReuseExisting|addPersistent|addExportDirectory,
		b.appID,
		[]string{"read", "write"},
	).Store(&ids, &extra)
	if err != nil {
		return "", err
	}
	if len(ids) != 1 || ids[0] == "" {
		return "", errors.New("the portal returned no document id")
	}
	return ids[0], nil
}
