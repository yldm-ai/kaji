//go:build linux && !android

package agentworker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	sdbus "github.com/coreos/go-systemd/v22/dbus"
	"github.com/godbus/dbus/v5"
	"github.com/shirou/gopsutil/v4/mem"

	"github.com/yldm-ai/kaji/packages/daemon/internal/memlimit"
	"github.com/yldm-ai/kaji/packages/daemon/internal/systemd"
)

// agentsMemory is how much memory all agents may use where they and the daemon together have limit: an eighth stays for the daemon.
func agentsMemory(limit uint64) uint64 {
	if limit == memlimit.None {
		return unsetProperty
	}
	return limit - limit/8
}

// capMemory keeps the agents below a limit that they share with the daemon, such as MemoryHigh of the user's slice. There the kernel slows everybody down who takes memory, and drops the programs it reads from the disk again and again, so one build too many would stop the daemon for as long as it runs. At a limit of their own the kernel ends that build, and the conversation says so.
//
// The memory of the computer is such a limit too. Without one for the agents, their builds and the daemon take the memory from each other until the kernel ends a program, and in WSL the virtual machine can stop as a whole.
func capMemory(pid int) error {
	shared, _, ok := strings.Cut(string(cgroupOf(pid)), "/"+agentsParent+"/")
	if !ok {
		return nil
	}
	limit, _ := memlimit.At(strings.TrimPrefix(shared, cgroupRoot), cgroupRoot)
	if vm, err := mem.VirtualMemory(); err == nil && vm.Total > 0 {
		limit = min(limit, vm.Total)
	}
	return limitSlice(agentsSlice, agentsMemory(limit))
}

// agentsEndScore is the oom_score_adj of agents and of what they start, which systemd gives the services of a user too. The daemon takes it back for itself (service.KeepOnline).
const agentsEndScore = 200

// endFirst has the kernel end programs of the worker pid before the daemon when the memory of the computer runs out. What they start later inherits it.
func endFirst(pid int) error {
	var errs []error
	for _, id := range withChildren(pid) {
		file := fmt.Sprintf("/proc/%d/oom_score_adj", id)
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if now, err := strconv.Atoi(strings.TrimSpace(string(data))); err != nil || now >= agentsEndScore {
			continue
		}
		if err := os.WriteFile(file, []byte(strconv.Itoa(agentsEndScore)), 0o644); err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ESRCH) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// runtimeLimit is the file in which systemd keeps a MemoryMax that was set at run time.
func runtimeLimit(slice string) string {
	file := slice + ".d/50-MemoryMax.conf"
	if systemd.OfSystem() {
		return filepath.Join("/run/systemd/system.control", file)
	}
	return systemd.RuntimeFile("systemd/user.control/" + file)
}

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

// limitSlice sets the limit of a slice until the next start of the computer. One that the administrator set stays. An earlier one of Kaji follows the limit above it.
func limitSlice(slice string, limit uint64) error {
	ctx, cancel := context.WithTimeout(context.Background(), sliceTimeout)
	defer cancel()
	conn, err := systemd.Connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	get := func(name string) (uint64, error) {
		p, err := conn.GetUnitTypePropertyContext(ctx, slice, "Slice", name)
		if err != nil {
			return 0, fmt.Errorf("read %s of %s: %w", name, slice, err)
		}
		v, _ := p.Value.Value().(uint64)
		return v, nil
	}
	if high, err := get("MemoryHigh"); err != nil || high != unsetProperty {
		return err
	}
	now, err := get("MemoryMax")
	if err != nil || now == limit {
		return err
	}
	// systemd keeps what is set at run time in a file of its own, and what an administrator sets for good in another directory.
	if now != unsetProperty && !exists(runtimeLimit(slice)) {
		return nil
	}
	if err := conn.SetUnitPropertiesContext(ctx, slice, true, sdbus.Property{Name: "MemoryMax", Value: dbus.MakeVariant(limit)}); err != nil {
		return fmt.Errorf("set MemoryMax of %s: %w", slice, err)
	}
	return nil
}
