//go:build linux && !android

package agentworker

import (
	"context"
	"fmt"
	"strings"

	systemd "github.com/coreos/go-systemd/v22/dbus"
	"github.com/godbus/dbus/v5"

	"github.com/yldm-ai/kaji/packages/daemon/internal/memlimit"
)

// agentsMemory is how much memory all agents may use where they and the daemon together have limit: an eighth stays for the daemon.
func agentsMemory(limit uint64) uint64 {
	if limit == memlimit.None {
		return unsetProperty
	}
	return limit - limit/8
}

// capMemory keeps the agents below a limit that they share with the daemon, such as MemoryHigh of the user's slice. There the kernel slows everybody down who takes memory, and drops the programs it reads from the disk again and again, so one build too many would stop the daemon for as long as it runs. At a limit of their own the kernel ends that build, and the conversation says so.
func capMemory(pid int) error {
	shared, _, ok := strings.Cut(string(cgroupOf(pid)), "/"+agentsParent+"/")
	if !ok {
		return nil
	}
	limit, _ := memlimit.At(strings.TrimPrefix(shared, cgroupRoot), cgroupRoot)
	return limitSlice(agentsSlice, agentsMemory(limit))
}

// limitSlice sets the limit of a slice until the next start of the computer. One that the administrator set stays. An earlier one of Kaji follows the limit above it.
func limitSlice(slice string, limit uint64) error {
	ctx, cancel := context.WithTimeout(context.Background(), sliceTimeout)
	defer cancel()
	conn, err := userConn(ctx)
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
	if now != unsetProperty && !exists(runtimeFile("systemd/user.control/"+slice+".d/50-MemoryMax.conf")) {
		return nil
	}
	if err := conn.SetUnitPropertiesContext(ctx, slice, true, systemd.Property{Name: "MemoryMax", Value: dbus.MakeVariant(limit)}); err != nil {
		return fmt.Errorf("set MemoryMax of %s: %w", slice, err)
	}
	return nil
}
