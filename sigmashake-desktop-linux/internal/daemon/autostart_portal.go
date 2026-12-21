package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	portalBusName          = "org.freedesktop.portal.Desktop"
	portalObjectPath       = "/org/freedesktop/portal/desktop"
	portalBackgroundMethod = "org.freedesktop.portal.Background.RequestBackground"
	portalRequestIface     = "org.freedesktop.portal.Request"
	portalResponseMember   = "Response"
	portalRequestBase      = "/org/freedesktop/portal/desktop/request/"

	portalAppCommand = "sigmashake-desktop"

	portalReason = "Start SigmaShake Desktop at login so the ssg guardrails stay supervised."

	portalResponseTimeout = 90 * time.Second

	portalMarkerName = "sigmashake-desktop-autostart.portal"

	flatpakInfoPath = "/.flatpak-info"
)

var (
	ErrAutostartDenied = errors.New(
		"start at login was not enabled: the desktop declined the Background request. " +
			"Allow SigmaShake in your system settings (Apps, Background) and choose Start at login again")

	ErrPortalUnavailable = errors.New(
		"start at login needs the XDG Background portal: " +
			"install and start xdg-desktop-portal with a desktop backend, then try again")

	ErrPortalBusy = errors.New("a start at login request is already waiting for your answer")
)

var (
	flatpakSandboxed = func() bool {
		_, err := os.Stat(flatpakInfoPath)
		return err == nil
	}

	openPortalConn = openSessionPortalConn

	requestBackgroundFn = requestBackgroundPortal
)

var portalBusy atomic.Bool

func AutostartUsesPortal() bool {
	return goos == "linux" && flatpakSandboxed()
}

func RequestBackground(enabled bool) error {
	if !portalBusy.CompareAndSwap(false, true) {
		return ErrPortalBusy
	}
	defer portalBusy.Store(false)
	return requestBackgroundFn(enabled)
}

type portalOptions struct {
	HandleToken string
	Reason      string
	Autostart   bool
	Commandline []string
}

type portalResponse struct {
	Code         uint32
	Autostart    bool
	HasAutostart bool
}

type portalConn interface {
	UniqueName() string
	Subscribe(path string) (responses <-chan portalResponse, cancel func(), err error)
	Request(ctx context.Context, opts portalOptions) error
}

func requestBackgroundPortal(enabled bool) error {
	conn, err := openPortalConn()
	if err != nil {
		return fmt.Errorf("%w (%v)", ErrPortalUnavailable, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), portalResponseTimeout)
	defer cancel()
	return requestBackgroundVia(ctx, conn, enabled)
}

func requestBackgroundVia(ctx context.Context, conn portalConn, enabled bool) error {
	token, err := newHandleToken()
	if err != nil {
		return fmt.Errorf("start at login: %w", err)
	}
	path := portalRequestPath(conn.UniqueName(), token)

	responses, unsubscribe, err := conn.Subscribe(path)
	if err != nil {
		return fmt.Errorf("%w (%v)", ErrPortalUnavailable, err)
	}
	defer unsubscribe()

	opts := portalOptions{
		HandleToken: token,
		Reason:      portalReason,
		Autostart:   enabled,
		Commandline: []string{portalAppCommand},
	}
	if err := conn.Request(ctx, opts); err != nil {
		return fmt.Errorf("%w (%v)", ErrPortalUnavailable, err)
	}

	select {
	case resp, ok := <-responses:
		if !ok {
			return fmt.Errorf("start at login: the portal closed the request without an answer")
		}
		return mapPortalResponse(resp, enabled)
	case <-ctx.Done():
		return fmt.Errorf("start at login: no answer from the desktop within %s; autostart left unchanged", portalResponseTimeout)
	}
}

func mapPortalResponse(resp portalResponse, enabled bool) error {
	switch resp.Code {
	case 0:
		if enabled && !(resp.HasAutostart && resp.Autostart) {
			return ErrAutostartDenied
		}
		return nil
	case 1:
		return ErrAutostartDenied
	default:
		return fmt.Errorf("start at login: the portal request ended with code %d; autostart left unchanged", resp.Code)
	}
}

func portalRequestPath(uniqueName, token string) string {
	sender := strings.ReplaceAll(strings.TrimPrefix(uniqueName, ":"), ".", "_")
	return portalRequestBase + sender + "/" + token
}

func newHandleToken() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "ssd" + hex.EncodeToString(b[:]), nil
}

func parseResponseSignal(s *dbus.Signal, path string) (portalResponse, bool) {
	if s == nil || string(s.Path) != path || s.Name != portalRequestIface+"."+portalResponseMember {
		return portalResponse{}, false
	}
	if len(s.Body) < 1 {
		return portalResponse{}, false
	}
	code, ok := s.Body[0].(uint32)
	if !ok {
		return portalResponse{}, false
	}
	resp := portalResponse{Code: code}
	if len(s.Body) > 1 {
		if results, ok := s.Body[1].(map[string]dbus.Variant); ok {
			if v, found := results["autostart"]; found {
				if b, isBool := v.Value().(bool); isBool {
					resp.Autostart, resp.HasAutostart = b, true
				}
			}
		}
	}
	return resp, true
}

type busPortalConn struct{ conn *dbus.Conn }

func openSessionPortalConn() (portalConn, error) {
	if err := guardAutostartGlobal("the real session bus"); err != nil {
		return nil, err
	}
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, err
	}
	return &busPortalConn{conn: conn}, nil
}

func (b *busPortalConn) UniqueName() string {
	names := b.conn.Names()
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

func (b *busPortalConn) Subscribe(path string) (<-chan portalResponse, func(), error) {
	match := []dbus.MatchOption{
		dbus.WithMatchObjectPath(dbus.ObjectPath(path)),
		dbus.WithMatchInterface(portalRequestIface),
		dbus.WithMatchMember(portalResponseMember),
	}
	if err := b.conn.AddMatchSignal(match...); err != nil {
		return nil, nil, err
	}
	sigCh := make(chan *dbus.Signal, 8)
	b.conn.Signal(sigCh)
	out := make(chan portalResponse, 1)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sigCh:
				if resp, ok := parseResponseSignal(s, path); ok {
					out <- resp
					return
				}
			case <-done:
				return
			}
		}
	}()
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			close(done)
			b.conn.RemoveSignal(sigCh)
			_ = b.conn.RemoveMatchSignal(match...)
		})
	}
	return out, cancel, nil
}

func (b *busPortalConn) Request(ctx context.Context, opts portalOptions) error {
	options := map[string]dbus.Variant{
		"handle_token":     dbus.MakeVariant(opts.HandleToken),
		"reason":           dbus.MakeVariant(opts.Reason),
		"autostart":        dbus.MakeVariant(opts.Autostart),
		"commandline":      dbus.MakeVariant(opts.Commandline),
		"dbus-activatable": dbus.MakeVariant(false),
	}
	obj := b.conn.Object(portalBusName, dbus.ObjectPath(portalObjectPath))
	return obj.CallWithContext(ctx, portalBackgroundMethod, 0, "", options).Err
}

func portalMarkerPath() string {
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" {
		return filepath.Join(v, portalMarkerName)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", portalMarkerName)
}

func portalMarkerExists() bool {
	_, err := os.Stat(portalMarkerPath())
	return err == nil
}

func writePortalMarker() error {
	p := portalMarkerPath()
	if err := guardAutostartPath(p); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte("granted via org.freedesktop.portal.Background\n"), 0o644)
}

func removePortalMarker() {
	p := portalMarkerPath()
	if guardAutostartPath(p) != nil {
		return
	}
	_ = os.Remove(p)
}

func syncPortalMarker(enabled bool) error {
	if enabled {
		return writePortalMarker()
	}
	removePortalMarker()
	return nil
}
