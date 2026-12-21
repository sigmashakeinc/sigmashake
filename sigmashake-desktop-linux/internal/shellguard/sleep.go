package shellguard

import (
	"context"

	"github.com/godbus/dbus/v5"
)

const (
	logindPath   = dbus.ObjectPath("/org/freedesktop/login1")
	logindIface  = "org.freedesktop.login1.Manager"
	logindMember = "PrepareForSleep"
	logindSignal = logindIface + "." + logindMember
)

type signalBus interface {
	AddMatchSignal(options ...dbus.MatchOption) error
	Signal(ch chan<- *dbus.Signal)
	RemoveSignal(ch chan<- *dbus.Signal)
	Close() error
}

var connectSystemBus = func() (signalBus, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	return conn, nil
}

func IsResume(sig *dbus.Signal) bool {
	if sig == nil || sig.Name != logindSignal || len(sig.Body) != 1 {
		return false
	}
	sleeping, ok := sig.Body[0].(bool)
	return ok && !sleeping
}

func WatchSleep(ctx context.Context, onResume func()) error {
	bus, err := connectSystemBus()
	if err != nil {
		return err
	}
	signals := make(chan *dbus.Signal, 8)
	bus.Signal(signals)
	err = bus.AddMatchSignal(
		dbus.WithMatchObjectPath(logindPath),
		dbus.WithMatchInterface(logindIface),
		dbus.WithMatchMember(logindMember),
	)
	if err != nil {
		bus.RemoveSignal(signals)
		_ = bus.Close()
		return err
	}
	go func() {
		defer func() { _ = bus.Close() }()
		defer bus.RemoveSignal(signals)
		for {
			select {
			case <-ctx.Done():
				return
			case sig, open := <-signals:
				if !open {
					return
				}
				if IsResume(sig) {
					onResume()
				}
			}
		}
	}()
	return nil
}
