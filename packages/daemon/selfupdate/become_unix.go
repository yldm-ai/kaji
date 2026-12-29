//go:build unix && !ios && !android

package selfupdate

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"syscall"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/shirou/gopsutil/v4/process"
	"github.com/yldm-ai/kaji/packages/daemon/scripts"
	"golang.org/x/sys/unix"
)

// Supported is set where a process can replace its program.
const Supported = true

// handoverEnv names the descriptor of the file that describes a handover.
const handoverEnv = "KAJI_DAEMON_HANDOVER"

// passed is a Handover with descriptors in place of files.
type passed struct {
	Listener int            `json:"listener"`
	Addr     string         `json:"addr"`
	Scripts  []passedScript `json:"scripts,omitempty"`
}

type passedScript struct {
	scripts.Handed
	Pipe int `json:"pipe"`
}

// Become replaces the program of this process by binary, with the same arguments, and passes h on to it. It returns only an error.
func Become(binary string, h Handover) error {
	if binary == "" {
		return errors.New("no build to run")
	}
	// Script output may hold secrets, so the file has no name for longer than a moment.
	f, err := os.CreateTemp("", "kaji-handover-")
	if err != nil {
		return err
	}
	defer f.Close()
	_ = os.Remove(f.Name())
	p := passed{Addr: h.Addr}
	var keep []int
	fd := func(file *os.File) (n int) {
		// Not File.Fd, which makes the descriptor blocking.
		if conn, cerr := file.SyscallConn(); cerr != nil {
			err = errors.Join(err, cerr)
		} else {
			err = errors.Join(err, conn.Control(func(v uintptr) { n = int(v) }))
		}
		keep = append(keep, n)
		return n
	}
	p.Listener = fd(h.Listener)
	for _, s := range h.Scripts {
		p.Scripts = append(p.Scripts, passedScript{Handed: s, Pipe: fd(s.Pipe)})
	}
	state := fd(f)
	if err == nil {
		err = jsonv2.MarshalWrite(f, &p, selfupdateJSONMarshalOpts)
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		return err
	}
	// Nothing else may start a process while the descriptors are inheritable.
	syscall.ForkLock.Lock()
	defer syscall.ForkLock.Unlock()
	inherit := func(on bool) error {
		var errs error
		for _, n := range keep {
			flag := unix.FD_CLOEXEC
			if on {
				flag = 0
			}
			_, err := unix.FcntlInt(uintptr(n), unix.F_SETFD, flag)
			errs = errors.Join(errs, err)
		}
		return errs
	}
	if err = inherit(true); err == nil {
		err = syscall.Exec(binary, append([]string{binary}, os.Args[1:]...), append(os.Environ(), handoverEnv+"="+strconv.Itoa(state)))
	}
	return errors.Join(fmt.Errorf("run %s: %w", binary, err), inherit(false))
}

// Inherit returns what the daemon this process was before handed over, or false when the process started anew.
func Inherit() (h Handover, ok bool, err error) {
	value := os.Getenv(handoverEnv)
	if value == "" {
		// A daemon that restarted on request keeps its workers too.
		return h, false, reapOthers(nil)
	}
	// It must not reach the processes this one starts.
	_ = os.Unsetenv(handoverEnv)
	n, err := strconv.Atoi(value)
	if err != nil {
		return h, false, err
	}
	open := func(n int, name string) *os.File {
		unix.CloseOnExec(n)
		return os.NewFile(uintptr(n), name)
	}
	f := open(n, "handover")
	defer f.Close()
	var p passed
	if err := jsonv2.UnmarshalRead(f, &p, selfupdateJSONUnmarshalOpts); err != nil {
		return h, false, fmt.Errorf("read what the previous daemon handed over: %w", err)
	}
	h = Handover{Listener: open(p.Listener, "listener"), Addr: p.Addr}
	known := map[int]bool{}
	for _, s := range p.Scripts {
		s.Handed.Pipe = open(s.Pipe, "script")
		h.Scripts = append(h.Scripts, s.Handed)
		known[s.Status.PID] = true
	}
	return h, true, reapOthers(known)
}

// reapOthers waits for the children of the previous daemon, such as the workers of sessions and terminals. Whoever asks whether one still runs would find a zombie otherwise. The scripts are known, whose managers wait for them.
func reapOthers(known map[int]bool) error {
	self, err := process.NewProcess(int32(os.Getpid()))
	if err != nil {
		return err
	}
	children, err := self.Children()
	if err != nil && !errors.Is(err, process.ErrorNoChildren) {
		return err
	}
	for _, c := range children {
		if p, err := os.FindProcess(int(c.Pid)); err == nil && !known[p.Pid] {
			go func() { _, _ = p.Wait() }()
		}
	}
	return nil
}
