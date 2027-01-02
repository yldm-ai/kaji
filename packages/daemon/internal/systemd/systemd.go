//go:build linux && !android

// Package systemd finds the systemd that Kaji may ask, and connects to it.
package systemd

import (
	"context"
	"os"
	"path/filepath"
	"strconv"

	"github.com/coreos/go-systemd/v22/dbus"
	godbus "github.com/godbus/dbus/v5"
)

// Available reports whether there is a systemd that Kaji may ask: the one of the user, or that of the system for a daemon that is a service of root.
func Available() bool { return ofUser() || OfSystem() }

// OfSystem reports whether the systemd of the system is the one to ask. A service of root has no runtime directory and no message bus of a user, and root may use the socket of the system's.
func OfSystem() bool {
	return !ofUser() && os.Geteuid() == 0 && exists("/run/systemd/system") && exists("/run/systemd/private")
}

// Connect connects to the systemd that Available found.
func Connect(ctx context.Context) (*dbus.Conn, error) {
	if OfSystem() {
		return dbus.NewSystemdConnectionContext(ctx)
	}
	return userConn(ctx)
}

// ofUser reports whether the user's programs have a systemd that can be asked. The library would start a message bus where there is none.
func ofUser() bool {
	return exists("/run/systemd/system") && (UserBus() || exists(Socket()))
}

// UserBus reports whether the user has a message bus. Debian and Ubuntu have one only with the package dbus-user-session, which a minimal server lacks.
func UserBus() bool {
	return os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" || exists(RuntimeFile("bus"))
}

// Socket is where the user's systemd listens itself, as systemctl uses it.
func Socket() string { return RuntimeFile("systemd/private") }

// RuntimeFile returns the path of a file in the runtime directory of the user, or nothing when there is none.
func RuntimeFile(name string) string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, name)
}

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

// userConn connects to the user's systemd, over the message bus or, where the user has none, directly.
func userConn(ctx context.Context) (*dbus.Conn, error) {
	if UserBus() {
		return dbus.NewUserConnectionContext(ctx)
	}
	return dbus.NewConnection(func() (*godbus.Conn, error) {
		conn, err := godbus.Dial("unix:path="+godbus.EscapeBusAddressValue(Socket()), godbus.WithContext(ctx))
		if err != nil {
			return nil, err
		}
		// There is no bus that wants a Hello.
		if err := conn.Auth([]godbus.Auth{godbus.AuthExternal(strconv.Itoa(os.Getuid()))}); err != nil {
			_ = conn.Close()
			return nil, err
		}
		return conn, nil
	})
}
