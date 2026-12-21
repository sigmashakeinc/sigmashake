package attention

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	notifAppName      = "SigmaShake"
	notifDesktopEntry = "sigmashake-desktop"
	notifCategory     = "device"

	notifBusName = "org.freedesktop.Notifications"
	notifPath    = dbus.ObjectPath("/org/freedesktop/Notifications")
	notifIface   = "org.freedesktop.Notifications"

	notifSigActionInvoked = notifIface + ".ActionInvoked"
	notifSigClosed        = notifIface + ".NotificationClosed"

	notifDefaultAction = "default"

	maxTrackedNotifications = 256

	dbusTimeout    = 2 * time.Second
	dbusRetryAfter = 60 * time.Second

	transportDBus       = "dbus"
	transportNotifySend = "notify-send"
	transportNone       = "none"
)

var errBusRetryPause = errors.New("session bus connect failed recently")

var errBusConnectTimeout = errors.New("session bus connect timed out")

var dbusConnect = connectSessionBus

func connectSessionBus() (*dbus.Conn, error) {
	type result struct {
		conn *dbus.Conn
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		c, err := dbus.ConnectSessionBus()
		ch <- result{c, err}
	}()
	select {
	case r := <-ch:
		return r.conn, r.err
	case <-time.After(dbusTimeout):
		go func() {
			if r := <-ch; r.conn != nil {
				_ = r.conn.Close()
			}
		}()
		return nil, errBusConnectTimeout
	}
}

type NotifierOptions struct {
	OnActivate func(id string)
	Log        func(string)
}

type DBusNotifier struct {
	opts NotifierOptions

	mu        sync.Mutex
	conn      *dbus.Conn
	done      chan struct{}
	retryAt   time.Time
	byID      map[string]uint32
	byDBus    map[uint32]string
	order     []string
	transport string
	lastDBus  uint32
}

func NewProductionNotifier(opts NotifierOptions) Notifier {
	return newDBusNotifier(opts)
}

func newDBusNotifier(opts NotifierOptions) *DBusNotifier {
	return &DBusNotifier{
		opts:   opts,
		byID:   make(map[string]uint32),
		byDBus: make(map[uint32]string),
	}
}

func (n *DBusNotifier) logf(msg string) {
	if n.opts.Log != nil {
		n.opts.Log(msg)
	}
}

func (n *DBusNotifier) Notify(id, title, body string) {
	n.mu.Lock()
	defer n.mu.Unlock()

	dbusID, err := n.notifyDBus(id, title, body)
	if err == nil {
		n.transport = transportDBus
		n.lastDBus = dbusID
		return
	}
	n.logf("attention: dbus notify unavailable (id=" + id + "): " + err.Error() + " - using notify-send")
	n.lastDBus = 0
	if err := notifySendRunner(title, body); err != nil {
		n.transport = transportNone
		n.logf("attention: notify-send unavailable (id=" + id + "): " + err.Error() + " - relying on tray pulse")
		return
	}
	n.transport = transportNotifySend
	n.logf("attention: notified id=" + id + " title=" + title)
}

func (n *DBusNotifier) notifyDBus(id, title, body string) (uint32, error) {
	if err := n.ensureConn(); err != nil {
		return 0, err
	}
	hints := map[string]dbus.Variant{
		"desktop-entry": dbus.MakeVariant(notifDesktopEntry),
		"category":      dbus.MakeVariant(notifCategory),
	}
	ctx, cancel := context.WithTimeout(context.Background(), dbusTimeout)
	defer cancel()
	call := n.conn.Object(notifBusName, notifPath).CallWithContext(ctx,
		notifIface+".Notify", 0,
		notifAppName, n.byID[id], "", title, body,
		[]string{notifDefaultAction, "Open"}, hints, int32(-1))
	var dbusID uint32
	if err := call.Store(&dbusID); err != nil {
		n.dropConn()
		return 0, err
	}
	n.track(id, dbusID)
	return dbusID, nil
}

func (n *DBusNotifier) ensureConn() error {
	if n.conn != nil {
		return nil
	}
	if time.Now().Before(n.retryAt) {
		return errBusRetryPause
	}
	conn, err := dbusConnect()
	if err != nil {
		n.retryAt = time.Now().Add(dbusRetryAfter)
		return err
	}
	err = conn.AddMatchSignal(
		dbus.WithMatchInterface(notifIface),
		dbus.WithMatchObjectPath(notifPath),
	)
	if err != nil {
		_ = conn.Close()
		n.retryAt = time.Now().Add(dbusRetryAfter)
		return err
	}
	sigCh := make(chan *dbus.Signal, 32)
	conn.Signal(sigCh)
	n.conn = conn
	n.done = make(chan struct{})
	go n.readSignals(sigCh, n.done)
	return nil
}

func (n *DBusNotifier) dropConn() {
	if n.conn == nil {
		return
	}
	close(n.done)
	_ = n.conn.Close()
	n.conn = nil
	n.byID = make(map[string]uint32)
	n.byDBus = make(map[uint32]string)
	n.order = nil
}

func (n *DBusNotifier) Close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.dropConn()
}

func (n *DBusNotifier) last() (string, uint32) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.transport == "" {
		return transportNone, 0
	}
	return n.transport, n.lastDBus
}

func (n *DBusNotifier) track(id string, dbusID uint32) {
	if old, ok := n.byID[id]; ok {
		delete(n.byDBus, old)
		n.removeOrder(id)
	}
	for len(n.order) >= maxTrackedNotifications {
		oldest := n.order[0]
		n.forgetLocked(oldest)
	}
	n.byID[id] = dbusID
	n.byDBus[dbusID] = id
	n.order = append(n.order, id)
}

func (n *DBusNotifier) forgetLocked(id string) {
	if dbusID, ok := n.byID[id]; ok {
		delete(n.byDBus, dbusID)
	}
	delete(n.byID, id)
	n.removeOrder(id)
}

func (n *DBusNotifier) removeOrder(id string) {
	for i, v := range n.order {
		if v == id {
			n.order = append(n.order[:i], n.order[i+1:]...)
			return
		}
	}
}

func (n *DBusNotifier) readSignals(ch <-chan *dbus.Signal, done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		case sig, ok := <-ch:
			if !ok {
				return
			}
			n.handleSignal(sig)
		}
	}
}

func notifOwner(conn *dbus.Conn) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dbusTimeout)
	defer cancel()
	var owner string
	err := conn.BusObject().CallWithContext(ctx,
		"org.freedesktop.DBus.GetNameOwner", 0, notifBusName).Store(&owner)
	if err != nil {
		return "", err
	}
	return owner, nil
}

func (n *DBusNotifier) handleSignal(sig *dbus.Signal) {
	if sig == nil {
		return
	}
	switch sig.Name {
	case notifSigActionInvoked:
		n.handleActionInvoked(sig)
	case notifSigClosed:
		n.handleClosed(sig)
	}
}

func defaultActionID(sig *dbus.Signal) (id uint32, ok bool) {
	if len(sig.Body) < 2 {
		return 0, false
	}
	dbusID, ok1 := sig.Body[0].(uint32)
	action, ok2 := sig.Body[1].(string)
	if !ok1 || !ok2 || action != notifDefaultAction {
		return 0, false
	}
	return dbusID, true
}

func (n *DBusNotifier) senderIsOwner(conn *dbus.Conn, sig *dbus.Signal) bool {
	owner, err := notifOwner(conn)
	if err != nil {
		n.logf("attention: cannot find the owner of " + notifBusName + ": " + err.Error() + " - ignoring click signal")
		return false
	}
	return sig.Sender == owner
}

func (n *DBusNotifier) handleActionInvoked(sig *dbus.Signal) {
	dbusID, ok := defaultActionID(sig)
	if !ok {
		return
	}
	n.mu.Lock()
	_, known := n.byDBus[dbusID]
	conn := n.conn
	n.mu.Unlock()
	if !known || conn == nil {
		return
	}
	if !n.senderIsOwner(conn, sig) {
		return
	}
	n.mu.Lock()
	id, tracked := n.byDBus[dbusID]
	if tracked {
		n.forgetLocked(id)
	}
	n.mu.Unlock()
	if tracked && n.opts.OnActivate != nil {
		n.opts.OnActivate(id)
	}
}

func (n *DBusNotifier) handleClosed(sig *dbus.Signal) {
	if len(sig.Body) < 1 {
		return
	}
	dbusID, ok := sig.Body[0].(uint32)
	if !ok {
		return
	}
	n.mu.Lock()
	if id, tracked := n.byDBus[dbusID]; tracked {
		n.forgetLocked(id)
	}
	n.mu.Unlock()
}
