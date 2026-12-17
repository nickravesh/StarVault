package main

import (
	"github.com/godbus/dbus/v5"
)

// trayHostAvailable reports whether the desktop shows tray icons: some
// Linux desktops (GNOME without an extension) have no StatusNotifier host,
// and an icon there would be invisible (assumption P2).
func trayHostAvailable() bool {
	conn, err := dbus.SessionBus()
	if err != nil {
		return false
	}
	var has bool
	err = conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.kde.StatusNotifierWatcher").Store(&has)
	return err == nil && has
}
