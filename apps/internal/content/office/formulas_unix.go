//go:build (darwin && !ios) || (linux && !android)

package office

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/shirou/gopsutil/v4/process"
)

// boundMemory refuses this process more than processMemory from now on. The limit counts address space from what is in use, which on macOS is hundreds of gigabytes before a program does anything: a limit below that is an error there.
func boundMemory() error {
	p, err := process.NewProcess(int32(os.Getpid()))
	if err != nil {
		return err
	}
	used, err := p.MemoryInfo()
	if err != nil {
		return err
	}
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_AS, &limit); err != nil {
		return err
	}
	// A limit that the process started with may be lower, and cannot be raised.
	most := min(used.VMS+processMemory, limit.Max)
	return syscall.Setrlimit(syscall.RLIMIT_AS, &syscall.Rlimit{Cur: most, Max: most})
}

func hideWindow(*exec.Cmd) {}
