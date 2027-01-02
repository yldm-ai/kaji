//go:build linux && !android

package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	sdbus "github.com/coreos/go-systemd/v22/dbus"
	"github.com/godbus/dbus/v5"
	"github.com/shirou/gopsutil/v4/mem"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/internal/memlimit"
	"github.com/yldm-ai/kaji/packages/daemon/internal/systemd"
)

// keepTimeout bounds how long a busy systemd holds up the daemon.
const keepTimeout = 10 * time.Second

// KeepOnline has the computer keep the daemon of home running when its memory runs out: the kernel leaves the daemon the memory that it works with, ends other programs first, and systemd does not stop the service for a program that the kernel ended. What an administrator set stays. It does nothing for a daemon that is not a service of systemd.
func KeepOnline(home string) error {
	errs := []error{sparedFirst("/proc/self/oom_score_adj"), outliveBuilds(home)}
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	units := unitsAbove(string(data))
	if len(units) == 0 || !systemd.Available() {
		return errors.Join(errs...)
	}
	return errors.Join(append(errs, keepMemory(units, os.Getpid()))...)
}

// sparedFirst takes back what makes the kernel end this process before others. The systemd of a user gives each of its services a score of 200, as if they used a fifth of the computer's memory more than they do, so the small daemon would go before a large build of somebody else. The kernel lets a user's process go back only as far as the systemd of that user itself is.
func sparedFirst(file string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	own, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return err
	}
	for score := 0; score < own; score += 100 {
		if os.WriteFile(file, []byte(strconv.Itoa(score)), 0o644) == nil {
			return nil
		}
	}
	// The kernel allows nothing lower, which is as good as it gets without root.
	return nil
}

// outliveBuilds adds the OOMPolicy that RenderUnit writes to a unit of an earlier Kaji for the daemon of home. Without it systemd stops the whole service when the kernel ends one program in it, such as a build in a terminal. systemd follows a changed unit as soon as it has read it.
func outliveBuilds(home string) error {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := FilePath("linux", userHome)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	unit := withOOMPolicy(string(b))
	if unit == string(b) || definedHome("linux", b) != filepath.Clean(home) {
		return nil
	}
	if err := config.WriteFileAtomic(path, []byte(unit), 0o644); err != nil {
		return err
	}
	_, err = run("systemctl", "--user", "daemon-reload")
	return err
}

// withOOMPolicy returns the unit with the OOMPolicy that RenderUnit writes. One that names a policy, or that RenderUnit did not write, stays as it is.
func withOOMPolicy(unit string) string {
	if strings.Contains(unit, "\nOOMPolicy=") {
		return unit
	}
	return strings.Replace(unit, "\nKillMode=process\n", "\nKillMode=process\nOOMPolicy=continue\n", 1)
}

// unitsAbove returns the service that self, the content of /proc/self/cgroup, is in, and the slices above it that belong to the same systemd, outermost first. It is empty for a process that is in no service, such as one in a terminal.
func unitsAbove(self string) []string {
	for line := range strings.Lines(self) {
		name, ok := strings.CutPrefix(strings.TrimSpace(line), "0::/")
		if !ok {
			continue
		}
		units := strings.Split(name, "/")
		if i := slices.IndexFunc(units, isUserManager); i >= 0 {
			units = units[i+1:]
		}
		if len(units) > 0 && strings.HasSuffix(units[len(units)-1], ".service") {
			return units
		}
	}
	return nil
}

// isUserManager reports whether unit is the systemd of a user, which counts as a service of the system's.
func isUserManager(unit string) bool {
	return strings.HasPrefix(unit, "user@") && strings.HasSuffix(unit, ".service")
}

// reserve is how much memory the daemon keeps on a computer with that much: an eighth, and no more than it ever works with.
func reserve(total uint64) uint64 { return min(total/8, 1<<30) }

// keepMemory reserves memory for the daemon pid in the last of units, until the next start of the computer. The kernel counts a reserve only as far as every cgroup above has one.
func keepMemory(units []string, pid int) error {
	vm, err := mem.VirtualMemory()
	if err != nil {
		return err
	}
	limit, _ := memlimit.Own()
	want := reserve(min(limit, vm.Total))
	ctx, cancel := context.WithTimeout(context.Background(), keepTimeout)
	defer cancel()
	conn, err := systemd.Connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	get := func(unit, kind, name string) (uint64, error) {
		p, err := conn.GetUnitTypePropertyContext(ctx, unit, kind, name)
		if err != nil {
			return 0, fmt.Errorf("read %s of %s: %w", name, unit, err)
		}
		switch v := p.Value.Value().(type) {
		case uint64:
			return v, nil
		case uint32:
			return uint64(v), nil
		}
		return 0, fmt.Errorf("%s of %s is %s", name, unit, p.Value)
	}
	// A daemon that a terminal or another service started is not what that service is for.
	if main, err := get(units[len(units)-1], "Service", "MainPID"); err != nil || main != uint64(pid) {
		return err
	}
	for _, unit := range units {
		kind := "Slice"
		if strings.HasSuffix(unit, ".service") {
			kind = "Service"
		}
		now, err := get(unit, kind, "MemoryMin")
		if err != nil {
			return err
		}
		if now != 0 {
			continue
		}
		if err := conn.SetUnitPropertiesContext(ctx, unit, true, sdbus.Property{Name: "MemoryMin", Value: dbus.MakeVariant(want)}); err != nil {
			return fmt.Errorf("set MemoryMin of %s: %w", unit, err)
		}
	}
	if cmd := missingReserve("/sys/fs/cgroup", os.Getuid(), want); cmd != "" && !systemd.OfSystem() {
		slog.Warn("other programs can take the memory of this daemon, and the computer is offline for as long as they do; root can keep it", "run", cmd)
	}
	return nil
}

// missingReserve returns the command that has root keep memory for the services of the user uid, or nothing when enough is kept already. Only root may do that, for everything above the user's own systemd.
func missingReserve(root string, uid int, want uint64) string {
	dir := root
	for _, unit := range userUnits(uid) {
		dir = filepath.Join(dir, unit)
		data, _ := os.ReadFile(filepath.Join(dir, "memory.min"))
		kept := strings.TrimSpace(string(data))
		if n, err := strconv.ParseUint(kept, 10, 64); kept != "max" && (err != nil || n < want) {
			return reserveCommand(uid, want)
		}
	}
	return ""
}

// userUnits are the units of the system that the services of the user uid are in, outermost first.
func userUnits(uid int) []string {
	return []string{"user.slice", fmt.Sprintf("user-%d.slice", uid), fmt.Sprintf("user@%d.service", uid)}
}

func reserveCommand(uid int, want uint64) string {
	return fmt.Sprintf("for u in %s; do sudo systemctl set-property $u MemoryMin=%dM; done", strings.Join(userUnits(uid), " "), want>>20)
}

// ReserveHint is the command that has root keep memory for the daemon of this user, or nothing when that is done or the daemon runs as root.
func ReserveHint() string {
	vm, err := mem.VirtualMemory()
	if err != nil || os.Geteuid() == 0 {
		return ""
	}
	limit, _ := memlimit.Own()
	return missingReserve("/sys/fs/cgroup", os.Getuid(), reserve(min(limit, vm.Total)))
}
