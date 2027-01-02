//go:build linux && !android

package agentworker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	sdbus "github.com/coreos/go-systemd/v22/dbus"
	"github.com/godbus/dbus/v5"
	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/process"

	"github.com/yldm-ai/kaji/packages/daemon/internal/systemd"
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
	if cgroupOf(pid) != "" || !systemd.Available() {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), sliceTimeout)
	defer cancel()
	conn, err := systemd.Connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	props := []sdbus.Property{
		sdbus.PropDescription("Kaji agent of session " + sessionID),
		sdbus.PropSlice(agentsSlice),
		{Name: "CollectMode", Value: dbus.MakeVariant("inactive-or-failed")},
	}
	// The agent goes on without a build that the kernel killed. By default systemd would end all of the scope with it.
	goOn := sdbus.Property{Name: "OOMPolicy", Value: dbus.MakeVariant("continue")}
	var errs []error
	// The second try is for a program that ended meanwhile, and for a systemd before 253, which knows no OOMPolicy of a scope.
	for _, more := range [][]sdbus.Property{{goOn}, {goOn}, nil} {
		all := append(append([]sdbus.Property(nil), props...), more...)
		done := make(chan string, 1)
		if _, err := conn.StartTransientUnitContext(ctx, "kaji-agent-"+uuid.NewString()[:8]+".scope", "fail", append(all, sdbus.PropPids(withChildren(pid)...)), done); err != nil {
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
