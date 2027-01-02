package resources

import (
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// wholeDisk: gopsutil lists whole disks only.
func wholeDisk(string) bool { return true }

// networkCounts asks the kernel for its interfaces one by one. gopsutil starts netstat and reads its table.
func networkCounts(context.Context) (map[string]trafficCount, error) {
	rows, err := unix.SysctlUint32("net.link.generic.system.ifcount")
	if err != nil {
		return nil, fmt.Errorf("resources: count network interfaces: %w", err)
	}
	const general = 1 // IFDATA_GENERAL
	counts := make(map[string]trafficCount, rows)
	for row := range int(rows) {
		// The row of an interface that is gone fails.
		if data, err := unix.SysctlRaw("net.link.generic.ifdata", row+1, general); err == nil {
			if name, c, ok := parseInterface(data); ok {
				counts[name] = c
			}
		}
	}
	return preferred(counts, func(name string) bool { return strings.HasPrefix(name, "lo") }, func(name string) bool {
		return strings.HasPrefix(name, "en") || strings.HasPrefix(name, "pdp_ip")
	}), nil
}

// parseInterface reads a struct ifmibdata: the name, some figures of the queue and a struct if_data64, all packed to 4 bytes.
func parseInterface(data []byte) (name string, c trafficCount, ok bool) {
	const (
		counters = 52 // offsetof(struct ifmibdata, ifmd_data)
		received = counters + unsafe.Offsetof(unix.IfData64{}.Ibytes)
		sent     = counters + unsafe.Offsetof(unix.IfData64{}.Obytes)
	)
	if len(data) < counters+unix.SizeofIfData64 {
		return "", trafficCount{}, false
	}
	name = unix.ByteSliceToString(data[:unix.IFNAMSIZ])
	return name, trafficCount{binary.NativeEndian.Uint64(data[received:]), binary.NativeEndian.Uint64(data[sent:])}, name != ""
}
