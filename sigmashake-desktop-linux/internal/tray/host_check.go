package tray

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const statusNotifierWatcherName = "org.kde.StatusNotifierWatcher"

const notificationHostCheckTimeout = 2 * time.Second

var hasNotificationHost = detectNotificationHost

func HostAvailable() bool { return hasNotificationHost() }

func detectNotificationHost() bool {
	if !sessionBusPresent() {
		return false
	}
	done := make(chan bool, 1)
	query := queryNotificationHost
	go func() { done <- query() }()
	timer := time.NewTimer(hostCheckBound)
	defer timer.Stop()
	select {
	case owned := <-done:
		return owned
	case <-timer.C:
		return false
	}
}

var hostCheckBound = notificationHostCheckTimeout

var (
	sessionBusPresent     = func() bool { return sessionBusConfigured(os.Getenv, os.Stat, os.Getuid()) }
	queryNotificationHost = queryWatcherOwner
)

func sessionBusConfigured(getenv func(string) string, stat func(string) (os.FileInfo, error), uid int) bool {
	if connectableBusAddress(getenv("DBUS_SESSION_BUS_ADDRESS")) {
		return true
	}
	_, err := stat(fmt.Sprintf("/run/user/%d/bus", uid))
	return err == nil
}

func connectableBusAddress(addr string) bool {
	for _, entry := range strings.Split(addr, ";") {
		entry = strings.TrimSpace(entry)
		if entry != "" && !strings.HasPrefix(entry, "autolaunch:") {
			return true
		}
	}
	return false
}

func queryWatcherOwner() bool {
	conn, err := dbus.SessionBus()
	if err != nil {
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), notificationHostCheckTimeout)
	defer cancel()

	var owned bool
	call := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, statusNotifierWatcherName)
	if call.Err != nil {
		return false
	}
	if err := call.Store(&owned); err != nil {
		return false
	}
	return owned
}
