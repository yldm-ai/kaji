//go:build linux

package resources

import "os"

// reclaimableARC is the memory that the cache of ZFS gives back when programs need it. Linux counts it as used, also in MemAvailable, and on a server with ZFS, such as Proxmox, it can be half of the memory.
func reclaimableARC() uint64 {
	data, err := os.ReadFile("/proc/spl/kstat/zfs/arcstats")
	if err != nil {
		return 0
	}
	return parseReclaimableARC(string(data))
}
