//go:build unix && !ios && !android && !js

package sandbox

import (
	"context"
	"os/exec"
	"syscall"
	"time"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/yldm-ai/kaji/packages/daemon/internal/proctable"
)

const supported = true

// wrapper runs the command and keeps its exit code in a file, where the next daemon finds it too. The file appears with its content.
const wrapper = `out=$1; shift; "$@"; code=$?; echo "$code" >"$out.new" && mv "$out.new" "$out"; exit "$code"`

// launch is a command in a session of its own, which a signal to the daemon does not reach.
func launch(command []string, exit string) *exec.Cmd {
	cmd := exec.Command("/bin/sh", append([]string{"-c", wrapper, "kaji-sandbox", exit}, command...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}

// born is when the process started, zero when that is unknown.
func born(pid int) time.Time {
	p, err := process.NewProcess(int32(pid))
	if err != nil {
		return time.Time{}
	}
	at, err := proctable.Started(context.Background(), p)
	if err != nil {
		return time.Time{}
	}
	return at.UTC()
}

// alive reports whether the process that started at that time still runs.
func alive(pid int, at time.Time) bool {
	if pid <= 0 || syscall.Kill(pid, 0) != nil {
		return false
	}
	p, err := process.NewProcess(int32(pid))
	if err != nil || proctable.Ended(context.Background(), p) {
		return false
	}
	now := born(pid)
	// Linux counts the start from the boot in ticks, so two readings can differ a little.
	return at.IsZero() || now.IsZero() || now.Sub(at).Abs() < 2*time.Second
}

// killSession ends the process group that the command leads.
func killSession(pid int) {
	if pid > 1 {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
}
