//go:build linux

package resources

import (
	"errors"
	"os"
	"sync/atomic"
)

var arcAbsent atomic.Bool

// reclaimableARC is the memory that the cache of ZFS gives back when programs need it. Linux counts it as used, also in MemAvailable, and on a server with ZFS, such as Proxmox, it can be half of the memory.
func reclaimableARC() uint64 {
	if arcAbsent.Load() {
		return 0
	}
	data, err := os.ReadFile("/proc/spl/kstat/zfs/arcstats")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			arcAbsent.Store(true)
		}
		return 0
	}
	return parseReclaimableARC(string(data))
}
