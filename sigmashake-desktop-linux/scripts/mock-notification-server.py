#!/usr/bin/env python3
"""Mock org.freedesktop.Notifications server for runtime-evidence.ts.

It owns org.freedesktop.Notifications on the session bus that
DBUS_SESSION_BUS_ADDRESS names. It must run on a private test bus only.

Usage:
  python3 -I mock-notification-server.py --log FILE [--control FILE]

Each Notify call adds one JSON line to the log file:
  {"event":"notify","id":1,"app_name":"...","summary":"...","body":"...",...}

ActionInvoked(id, "default") is sent for the last Notify id when:
  - the process gets SIGUSR1, or
  - the control file exists. The file can hold an id. The server removes it.
Each ActionInvoked adds the line {"event":"action_invoked","id":N}.

The server prints "ready" to stdout when it owns the bus name. It stops on
SIGTERM or SIGINT.
"""
import argparse
import json
import os
import signal
import sys
import time

import gi

gi.require_version("Gio", "2.0")
from gi.repository import Gio, GLib  # noqa: E402

BUS_NAME = "org.freedesktop.Notifications"
OBJ_PATH = "/org/freedesktop/Notifications"
IFACE = "org.freedesktop.Notifications"

INTROSPECTION = """
<node>
  <interface name="org.freedesktop.Notifications">
    <method name="GetCapabilities">
      <arg direction="out" type="as"/>
    </method>
    <method name="Notify">
      <arg direction="in" type="s" name="app_name"/>
      <arg direction="in" type="u" name="replaces_id"/>
      <arg direction="in" type="s" name="app_icon"/>
      <arg direction="in" type="s" name="summary"/>
      <arg direction="in" type="s" name="body"/>
      <arg direction="in" type="as" name="actions"/>
      <arg direction="in" type="a{sv}" name="hints"/>
      <arg direction="in" type="i" name="expire_timeout"/>
      <arg direction="out" type="u"/>
    </method>
    <method name="CloseNotification">
      <arg direction="in" type="u" name="id"/>
    </method>
    <method name="GetServerInformation">
      <arg direction="out" type="s"/>
      <arg direction="out" type="s"/>
      <arg direction="out" type="s"/>
      <arg direction="out" type="s"/>
    </method>
    <signal name="ActionInvoked">
      <arg type="u"/>
      <arg type="s"/>
    </signal>
    <signal name="NotificationClosed">
      <arg type="u"/>
      <arg type="u"/>
    </signal>
  </interface>
</node>
"""


class Server:
    def __init__(self, log_path, control_path):
        self.log_path = log_path
        self.control_path = control_path
        self.next_id = 1
        self.last_id = 0
        self.conn = None
        self.loop = GLib.MainLoop()

    def record(self, obj):
        obj["ts"] = int(time.time() * 1000)
        with open(self.log_path, "a", encoding="utf-8") as fh:
            fh.write(json.dumps(obj, default=str) + "\n")

    def on_method_call(self, conn, sender, path, iface, method, params, inv):
        if method == "GetCapabilities":
            inv.return_value(GLib.Variant("(as)", (["actions", "body"],)))
        elif method == "GetServerInformation":
            inv.return_value(GLib.Variant("(ssss)", ("mock", "sigmashake", "1", "1.2")))
        elif method == "CloseNotification":
            inv.return_value(None)
        elif method == "Notify":
            (app, replaces, icon, summary, body, actions, hints, timeout) = params.unpack()
            if replaces:
                nid = replaces
            else:
                nid = self.next_id
                self.next_id += 1
            self.last_id = nid
            self.record({
                "event": "notify", "id": nid, "app_name": app,
                "replaces_id": replaces, "app_icon": icon, "summary": summary,
                "body": body, "actions": list(actions), "hints": hints,
                "timeout": timeout,
            })
            inv.return_value(GLib.Variant("(u)", (nid,)))
        else:
            inv.return_dbus_error(
                "org.freedesktop.DBus.Error.UnknownMethod", "unknown method " + method)

    def emit_action(self, nid):
        if self.conn is None or nid <= 0:
            return
        self.conn.emit_signal(
            None, OBJ_PATH, IFACE, "ActionInvoked", GLib.Variant("(us)", (nid, "default")))
        self.record({"event": "action_invoked", "id": nid})

    def on_usr1(self):
        self.emit_action(self.last_id)
        return GLib.SOURCE_CONTINUE

    def on_term(self):
        self.loop.quit()
        return GLib.SOURCE_REMOVE

    def poll_control(self):
        if self.control_path and os.path.exists(self.control_path):
            try:
                with open(self.control_path, encoding="utf-8") as fh:
                    text = fh.read().strip()
                os.remove(self.control_path)
            except OSError:
                return GLib.SOURCE_CONTINUE
            self.emit_action(int(text) if text.isdigit() else self.last_id)
        return GLib.SOURCE_CONTINUE

    def on_bus_acquired(self, conn, name):
        self.conn = conn
        node = Gio.DBusNodeInfo.new_for_xml(INTROSPECTION)
        conn.register_object(OBJ_PATH, node.interfaces[0], self.on_method_call, None, None)

    def on_name_acquired(self, conn, name):
        print("ready", flush=True)

    def on_name_lost(self, conn, name):
        print("cannot own " + BUS_NAME, file=sys.stderr, flush=True)
        self.loop.quit()

    def run(self):
        Gio.bus_own_name(
            Gio.BusType.SESSION, BUS_NAME, Gio.BusNameOwnerFlags.NONE,
            self.on_bus_acquired, self.on_name_acquired, self.on_name_lost)
        GLib.unix_signal_add(GLib.PRIORITY_DEFAULT, signal.SIGUSR1, self.on_usr1)
        GLib.unix_signal_add(GLib.PRIORITY_DEFAULT, signal.SIGTERM, self.on_term)
        GLib.unix_signal_add(GLib.PRIORITY_DEFAULT, signal.SIGINT, self.on_term)
        GLib.timeout_add(100, self.poll_control)
        self.loop.run()


def main():
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--log", required=True)
    ap.add_argument("--control", default="")
    args = ap.parse_args()
    if not os.environ.get("DBUS_SESSION_BUS_ADDRESS"):
        print("DBUS_SESSION_BUS_ADDRESS is not set", file=sys.stderr)
        return 2
    Server(args.log, args.control).run()
    return 0


if __name__ == "__main__":
    sys.exit(main())
