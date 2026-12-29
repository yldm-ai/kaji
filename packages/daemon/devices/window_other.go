//go:build !windows && !js

package devices

import (
	"os/exec"
	"syscall"
)

func hideWindow(*exec.Cmd) {}

// detach keeps an emulator from getting the signals of the daemon's terminal.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func terminateProcess(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) }

func killProcess(pid int) error { return syscall.Kill(pid, syscall.SIGKILL) }

func processAlive(pid int) bool { return pid > 0 && syscall.Kill(pid, 0) == nil }
