//go:build linux

package resources

import "os"

var arcStats = "/proc/spl/kstat/zfs/arcstats"

// reclaimableARC is the memory that the cache of ZFS gives back when programs need it. Linux counts it as used, also in MemAvailable, and on a server with ZFS, such as Proxmox, it can be half of the memory. The module of ZFS may be loaded at any time, so a missing file says nothing about the next look.
func reclaimableARC() uint64 {
	data, err := os.ReadFile(arcStats)
	if err != nil {
		return 0
	}
	return parseReclaimableARC(string(data))
}
