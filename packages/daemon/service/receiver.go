//go:build !js && !ios && !android

package service

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
)

// ReceiverUnitName is the systemd user unit of `kaji control receive`.
const ReceiverUnitName = "kaji-control-receiver.service"

// ErrReceiverUnsupported is returned on systems without systemd.
var ErrReceiverUnsupported = errors.New("the receiver runs as a service on Linux with systemd only; elsewhere, start `kaji control receive` with what starts your other programs")

// RenderReceiverUnit renders the unit of the receiver, whose command line is args. It is started again whatever ended it, without a limit: the binary or the file can be on a disk that is mounted late.
func RenderReceiverUnit(args []string) string {
	var b strings.Builder
	b.WriteString("[Unit]\nDescription=Kaji control event receiver\nAfter=network.target\nStartLimitIntervalSec=0\n\n[Service]\nType=simple\nExecStart=")
	for i, a := range args {
		if i > 0 {
			b.WriteByte(' ')
		}
		writeSystemdQuoted(&b, a)
	}
	b.WriteString("\nRestart=always\nRestartSec=2\n\n[Install]\nWantedBy=default.target\n")
	return b.String()
}

func receiverUnitPath() (string, error) {
	if runtime.GOOS != "linux" {
		return "", ErrReceiverUnsupported
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(FilePath("linux", home)), ReceiverUnitName), nil
}

// InstallReceiver writes the unit of the receiver, enables it and (re)starts it. It returns the path of the unit.
func InstallReceiver(args []string) (string, error) {
	path, err := receiverUnitPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(RenderReceiverUnit(args)), 0o644); err != nil {
		return "", err
	}
	for _, cmd := range [][]string{{"daemon-reload"}, {"enable", ReceiverUnitName}, {"restart", ReceiverUnitName}} {
		if _, err := run("systemctl", append([]string{"--user"}, cmd...)...); err != nil {
			return path, err
		}
	}
	return path, nil
}

// UninstallReceiver stops the receiver and removes its unit.
func UninstallReceiver() error {
	path, err := receiverUnitPath()
	if err != nil {
		return err
	}
	_, _ = run("systemctl", "--user", "disable", "--now", ReceiverUnitName)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, _ = run("systemctl", "--user", "daemon-reload")
	return nil
}

// Lingers reports whether the services of this user run without a login, and so from the boot on.
func Lingers() bool {
	u, err := user.Current()
	if err != nil {
		return false
	}
	out, err := run("loginctl", "show-user", u.Username, "--property=Linger", "--value")
	return err == nil && out == "yes"
}
