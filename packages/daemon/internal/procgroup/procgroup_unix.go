//go:build unix && !js

package procgroup

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func isolate(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func kill(cmd *exec.Cmd) {
	// A command started by Isolate leads its own group, which outlives the leader: kill the group even when the leader already exited and only its children are left.
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Process.Kill()
		return
	}
	if pgid, err := syscall.Getpgid(cmd.Process.Pid); err == nil && pgid == cmd.Process.Pid {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		return
	}
	_ = cmd.Process.Kill()
}

// StopSession makes the end of cmd's context ask cmd and what it started, such as a hook, an LFS download or a fetch's ssh, to stop. git then removes its locks and a worktree it was adding. They get a session of their own, without the terminal the daemon may run in: from there a prompt for a password or a host key fails, while in the background of that terminal it would hang.
func StopSession(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}

// AdoptSession has nothing to do here: what cmd starts is in its session.
func AdoptSession(*exec.Cmd) (release func()) { return func() {} }

// KillSession ends what is left of a cmd that StopSession set up, so it writes nothing more.
func KillSession(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
