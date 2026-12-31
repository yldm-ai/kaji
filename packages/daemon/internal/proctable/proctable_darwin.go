//go:build darwin && !ios

package proctable

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/shirou/gopsutil/v4/process"
	"golang.org/x/sys/unix"
)

// The flavors and values of libproc.h.
const (
	allPIDs       = 1  // PROC_ALL_PIDS
	fullInfo      = 3  // PROC_PIDTBSDINFO
	shortInfo     = 13 // PROC_PIDT_SHORTBSDINFO
	fullInfoSize  = 136
	shortInfoSize = 64
	flagInExit    = 4 // PROC_FLAG_INEXIT
	alsoZombies   = 1 // the argument with which both flavors look among the zombies too when no process runs with that number
	statusZombie  = 5 // SZOMB
)

var libproc = sync.OnceValues(func() (syms struct{ list, info uintptr }, err error) {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return syms, err
	}
	if syms.list, err = purego.Dlsym(lib, "proc_listpids"); err != nil {
		return syms, err
	}
	syms.info, err = purego.Dlsym(lib, "proc_pidinfo")
	return syms, err
})

// Entry is the entry of a process. That of another user has neither Started nor Foreground, unless the caller is root.
type Entry struct {
	PID, Parent, Group int32
	// Own reports whether the caller may inspect the process.
	Own bool
	// Ended reports whether it only still has a number: a zombie, or one that does not get done with exiting.
	Ended bool
	// Foreground is the process group in front of its terminal, 0 without a terminal.
	Foreground int32
	// Started is when it started, in Unix nanoseconds.
	Started int64
	name    [32]byte
}

// Name returns the name of its program, of which the kernel keeps 31 bytes, and 15 for another user.
func (e *Entry) Name() string {
	name, _, _ := bytes.Cut(e.name[:], []byte{0})
	return string(name)
}

// Entries appends the entries of all processes to buf, which may be nil.
func Entries(buf []Entry) ([]Entry, error) {
	lib, err := libproc()
	if err != nil {
		return nil, err
	}
	pids, err := listPIDs(lib.list)
	if err != nil {
		return nil, err
	}
	raw := new([fullInfoSize]byte)
	for _, pid := range pids {
		if pid <= 0 {
			continue
		}
		// One that ended meanwhile has no entry.
		if e, err := read(lib.info, pid, raw); err == nil {
			buf = append(buf, e)
		}
	}
	return buf, nil
}

// Of returns the entry of one process.
func Of(pid int32) (Entry, error) {
	lib, err := libproc()
	if err != nil {
		return Entry{}, err
	}
	return read(lib.info, pid, new([fullInfoSize]byte))
}

func listPIDs(list uintptr) ([]int32, error) {
	n, _, errno := purego.SyscallN(list, allPIDs, 0, 0, 0)
	for range 4 {
		if int32(n) <= 0 {
			return nil, errors.Join(errors.New("proc_listpids"), unix.Errno(errno))
		}
		// It fills the buffer without a word when more processes run by now.
		pids := make([]int32, int(int32(n))/4+128)
		size := len(pids) * 4
		n, _, errno = purego.SyscallN(list, allPIDs, 0, uintptr(unsafe.Pointer(&pids[0])), uintptr(size))
		runtime.KeepAlive(pids)
		if got := int(int32(n)); got > 0 && got < size {
			return pids[:got/4], nil
		}
	}
	return nil, errors.New("proc_listpids: the number of processes grows too fast")
}

func read(info uintptr, pid int32, raw *[fullInfoSize]byte) (Entry, error) {
	u32 := func(at int) uint32 { return binary.LittleEndian.Uint32(raw[at:]) }
	n, _, _ := purego.SyscallN(info, uintptr(pid), fullInfo, alsoZombies, uintptr(unsafe.Pointer(raw)), fullInfoSize)
	if int32(n) == fullInfoSize {
		e := Entry{
			PID: pid, Parent: int32(u32(16)), Group: int32(u32(100)), Own: true,
			Ended:      u32(4) == statusZombie || u32(0)&flagInExit != 0,
			Foreground: int32(u32(112)),
			Started:    int64(binary.LittleEndian.Uint64(raw[120:]))*int64(time.Second) + int64(binary.LittleEndian.Uint64(raw[128:]))*int64(time.Microsecond),
		}
		if copy(e.name[:], raw[64:96]); e.name[0] == 0 {
			copy(e.name[:], raw[48:64])
		}
		return e, nil
	}
	n, _, errno := purego.SyscallN(info, uintptr(pid), shortInfo, alsoZombies, uintptr(unsafe.Pointer(raw)), shortInfoSize)
	if int32(n) != shortInfoSize {
		return Entry{}, errors.Join(process.ErrorProcessNotRunning, unix.Errno(errno))
	}
	e := Entry{PID: pid, Parent: int32(u32(4)), Group: int32(u32(8)), Ended: u32(12) == statusZombie || u32(32)&flagInExit != 0}
	copy(e.name[:], raw[16:32])
	return e, nil
}

// All returns every process.
func All(ctx context.Context) ([]*process.Process, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lib, err := libproc()
	if err != nil {
		return nil, err
	}
	pids, err := listPIDs(lib.list)
	if err != nil {
		return nil, err
	}
	out := make([]*process.Process, 0, len(pids))
	for _, pid := range pids {
		if pid > 0 {
			// Not process.NewProcess, which asks kern.proc.pid when it started.
			out = append(out, &process.Process{Pid: pid})
		}
	}
	return out, nil
}

// Parent returns the process ID of the parent of p.
func Parent(_ context.Context, p *process.Process) (int32, error) {
	e, err := Of(p.Pid)
	return e.Parent, err
}

// Name returns the name of the program of p, of which the kernel keeps 31 bytes, and 15 for a process of another user.
func Name(_ context.Context, p *process.Process) (string, error) {
	e, err := Of(p.Pid)
	return e.Name(), err
}

// Started returns when p started. That of another user's process is not known.
func Started(_ context.Context, p *process.Process) (time.Time, error) {
	e, err := Of(p.Pid)
	if err == nil && !e.Own {
		err = unix.EPERM
	}
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(0, e.Started), nil
}

// Ended reports whether p only still has a number: a zombie, or one that macOS does not get done with exiting, which stays until the computer restarts.
func Ended(_ context.Context, p *process.Process) bool {
	e, err := Of(p.Pid)
	return err == nil && e.Ended
}

// InFront reports whether child, which shell started, is in the foreground of their terminal. The terminal is asked of the shell, because child may run as root.
func InFront(_ context.Context, shell, child *process.Process) (bool, error) {
	s, err := Of(shell.Pid)
	if err != nil {
		return false, err
	}
	c, err := Of(child.Pid)
	return err == nil && s.Foreground != 0 && s.Foreground == c.Group, err
}
