//go:build !windows && !js

package devices

import (
	"errors"
	"os/exec"
	"syscall"
)

func hideWindow(*exec.Cmd) {}

// detach keeps an emulator from getting the signals of the daemon's terminal.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func terminateProcess(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) }

// killProcess kills pid, and with the leader of a process group, as detach makes one, the programs it started too.
func killProcess(pid int) error {
	if group, err := syscall.Getpgid(pid); err == nil && group == pid {
		return syscall.Kill(-pid, syscall.SIGKILL)
	}
	return syscall.Kill(pid, syscall.SIGKILL)
}

// processAlive also knows the processes of other users, which this one may not signal.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
