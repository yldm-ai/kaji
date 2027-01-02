//go:build linux && !android

package agentworker

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	sdbus "github.com/coreos/go-systemd/v22/dbus"
	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"github.com/yldm-ai/kaji/packages/daemon/internal/systemd"
)

const (
	// agentsParent is the slice that systemd puts agentsSlice into. It competes with the slice of the daemon's service, so the weight counts here.
	agentsParent = "kaji.slice"
	// agentsWeight is the share of a full CPU that all agents get together, against 100 for the other services of the same systemd, which include the daemon. Without anyone else at work they get all that their quota allows.
	agentsWeight = 20
	// unsetProperty is how systemd says that nobody set a weight or a quota.
	unsetProperty = math.MaxUint64
	// spareCoreFrom is how many cores a computer needs for one of them to be kept free of agents where there is no quota.
	spareCoreFrom = 4
)

// agentsQuota is how many microseconds of CPU all agents may use per second on a computer with that many cores: all but one core, or three quarters of a computer with fewer than four.
func agentsQuota(cores int) uint64 {
	return uint64((float64(cores) - min(1, float64(cores)/4)) * 1e6)
}

// capCPU keeps a part of the CPU free of the worker pid and what it started, so that the daemon answers while builds take all they can get. A worker in agentsSlice shares the quota of the slice. That needs a systemd that may control the CPU, which many distributions do not allow for that of the user; elsewhere the worker stays off one core.
func capCPU(pid int) error {
	if group := cgroupOf(pid); group != "" && controlsCPU(group) {
		err := capSlice()
		if err == nil {
			return nil
		}
		return errors.Join(err, spareCore(pid))
	}
	return spareCore(pid)
}

// controlsCPU reports whether the systemd that made group can limit the CPU of the slice that group is in.
func controlsCPU(group cgroup) bool {
	manager, _, ok := strings.Cut(string(group), "/"+agentsParent+"/")
	if !ok {
		return false
	}
	data, _ := os.ReadFile(filepath.Join(manager, "cgroup.controllers"))
	return slices.Contains(strings.Fields(string(data)), "cpu")
}

// capSlice sets the quota and the weight until the next start of the computer. What the administrator set stays.
func capSlice() error {
	ctx, cancel := context.WithTimeout(context.Background(), sliceTimeout)
	defer cancel()
	conn, err := systemd.Connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	for _, p := range []struct {
		unit, name string
		value      uint64
	}{
		{agentsSlice, "CPUQuotaPerSecUSec", agentsQuota(runtime.NumCPU())},
		{agentsParent, "CPUWeight", agentsWeight},
	} {
		now, err := conn.GetUnitTypePropertyContext(ctx, p.unit, "Slice", p.name)
		if err != nil {
			return fmt.Errorf("read %s of %s: %w", p.name, p.unit, err)
		}
		if v, ok := now.Value.Value().(uint64); !ok || v != unsetProperty {
			continue
		}
		if err := conn.SetUnitPropertiesContext(ctx, p.unit, true, sdbus.Property{Name: p.name, Value: dbus.MakeVariant(p.value)}); err != nil {
			return fmt.Errorf("set %s of %s: %w", p.name, p.unit, err)
		}
	}
	return nil
}

// spareCore keeps pid and what it started off the first core that the daemon may use. What they start later stays off it too.
func spareCore(pid int) error {
	var own unix.CPUSet
	if err := unix.SchedGetaffinity(0, &own); err != nil {
		return err
	}
	if own.Count() < spareCoreFrom {
		return nil
	}
	spare := 0
	for !own.IsSet(spare) {
		spare++
	}
	var errs []error
	// The second round is for what started during the first.
	for range 2 {
		errs = errs[:0]
		for _, id := range withChildren(pid) {
			// A thread has cores of its own, and passes them on to what it starts.
			threads, _ := os.ReadDir(fmt.Sprintf("/proc/%d/task", id))
			for _, t := range threads {
				tid, err := strconv.Atoi(t.Name())
				if err != nil {
					continue
				}
				var set unix.CPUSet
				if err := unix.SchedGetaffinity(tid, &set); err != nil || !set.IsSet(spare) || set.Count() < 2 {
					continue
				}
				set.Clear(spare)
				if err := unix.SchedSetaffinity(tid, &set); err != nil && !errors.Is(err, unix.ESRCH) {
					errs = append(errs, err)
				}
			}
		}
	}
	return errors.Join(errs...)
}
