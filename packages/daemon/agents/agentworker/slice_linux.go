//go:build linux && !android

package agentworker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	systemd "github.com/coreos/go-systemd/v22/dbus"
	"github.com/godbus/dbus/v5"
	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/process"
)

const (
	cgroupRoot = "/sys/fs/cgroup"
	// sliceTimeout bounds how long a busy systemd holds up the start of a worker.
	sliceTimeout = 5 * time.Second
	// tmpfsMagic is TMPFS_MAGIC of statfs(2).
	tmpfsMagic = 0x01021994
)

func cgroupOf(pid int) cgroup { return cgroupIn(fmt.Sprintf("/proc/%d/cgroup", pid), cgroupRoot) }

// ownCgroup is the calling worker's.
func ownCgroup() cgroup { return cgroupIn("/proc/self/cgroup", cgroupRoot) }

// ownSlice moves the worker pid and what it has started into a scope of its own in agentsSlice. Without a systemd that Kaji may ask there is nothing to do, and the worker stays beside the daemon.
func ownSlice(pid int, sessionID string) error {
	if cgroupOf(pid) != "" || !hasSystemd() {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), sliceTimeout)
	defer cancel()
	conn, err := systemdConn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	props := []systemd.Property{
		systemd.PropDescription("Kaji agent of session " + sessionID),
		systemd.PropSlice(agentsSlice),
		{Name: "CollectMode", Value: dbus.MakeVariant("inactive-or-failed")},
	}
	// The agent goes on without a build that the kernel killed. By default systemd would end all of the scope with it.
	goOn := systemd.Property{Name: "OOMPolicy", Value: dbus.MakeVariant("continue")}
	var errs []error
	// The second try is for a program that ended meanwhile, and for a systemd before 253, which knows no OOMPolicy of a scope.
	for _, more := range [][]systemd.Property{{goOn}, {goOn}, nil} {
		all := append(append([]systemd.Property(nil), props...), more...)
		done := make(chan string, 1)
		if _, err := conn.StartTransientUnitContext(ctx, "kaji-agent-"+uuid.NewString()[:8]+".scope", "fail", append(all, systemd.PropPids(withChildren(pid)...)), done); err != nil {
			errs = append(errs, err)
			continue
		}
		select {
		case result := <-done:
			if result == "done" {
				return nil
			}
			errs = append(errs, errors.New("systemd answered "+result))
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return errors.Join(errs...)
}

// hasSystemd reports whether there is a systemd that Kaji may ask for a slice: the one of the user, or that of the system for a daemon that is a service of root.
func hasSystemd() bool { return userSystemd() || systemSystemd() }

// systemSystemd reports whether the systemd of the system is the one to ask. A service of root has no runtime directory and no message bus of a user, and root may use the socket of the system's.
func systemSystemd() bool {
	return !userSystemd() && os.Geteuid() == 0 && exists("/run/systemd/system") && exists("/run/systemd/private")
}

// systemdConn connects to the systemd that hasSystemd found.
func systemdConn(ctx context.Context) (*systemd.Conn, error) {
	if systemSystemd() {
		return systemd.NewSystemdConnectionContext(ctx)
	}
	return userConn(ctx)
}

// userSystemd reports whether the user's programs have a systemd that can be asked. The library would start a message bus where there is none.
func userSystemd() bool {
	return exists("/run/systemd/system") && (userBus() || exists(systemdSocket()))
}

// userBus reports whether the user has a message bus. Debian and Ubuntu have one only with the package dbus-user-session, which a minimal server lacks.
func userBus() bool {
	return os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" || exists(runtimeFile("bus"))
}

// systemdSocket is where the user's systemd listens itself, as systemctl uses it.
func systemdSocket() string { return runtimeFile("systemd/private") }

// runtimeFile returns the path of a file in the runtime directory of the user, or nothing when there is none.
func runtimeFile(name string) string {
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
func userConn(ctx context.Context) (*systemd.Conn, error) {
	if userBus() {
		return systemd.NewUserConnectionContext(ctx)
	}
	return systemd.NewConnection(func() (*dbus.Conn, error) {
		conn, err := dbus.Dial("unix:path="+dbus.EscapeBusAddressValue(systemdSocket()), dbus.WithContext(ctx))
		if err != nil {
			return nil, err
		}
		// There is no bus that wants a Hello.
		if err := conn.Auth([]dbus.Auth{dbus.AuthExternal(strconv.Itoa(os.Getuid()))}); err != nil {
			_ = conn.Close()
			return nil, err
		}
		return conn, nil
	})
}

// withChildren returns pid and every process below it: a worker that a previous daemon started has its agent already.
func withChildren(pid int) []uint32 {
	children := map[int32][]int32{}
	all, _ := process.Pids()
	for _, id := range all {
		if p, err := process.NewProcess(id); err == nil {
			if parent, err := p.Ppid(); err == nil {
				children[parent] = append(children[parent], id)
			}
		}
	}
	out := []uint32{uint32(pid)}
	for i := 0; i < len(out); i++ {
		for _, id := range children[int32(out[i])] {
			out = append(out, uint32(id))
		}
	}
	return out
}

// workerEnv is what a worker's environment has in addition. The files of builds go to the disk where /tmp is in memory: there they count as the agents' memory, which the kernel cannot take back.
func workerEnv() []string {
	if os.Getenv("TMPDIR") == "" && inMemory("/tmp") && !inMemory("/var/tmp") && syscall.Access("/var/tmp", 2) == nil {
		return []string{"TMPDIR=/var/tmp"}
	}
	return nil
}

func inMemory(dir string) bool {
	var fs syscall.Statfs_t
	return syscall.Statfs(dir, &fs) == nil && int64(fs.Type) == tmpfsMagic
}
