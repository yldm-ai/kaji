// Package memlimit reads how much memory the kernel lets this process and its neighbours use, where that is less than the computer has: in a container, in a systemd service with a limit, and for a user whose slice has one.
package memlimit

import (
	"math"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// None is the limit where there is none.
const None = uint64(math.MaxUint64)

// Own returns the lowest limit that applies to this process, and how much memory its limits leave. Both are None without a limit, and on a system without cgroups of version 2.
func Own() (limit, room uint64) { return Of("/proc/self/cgroup", "/sys/fs/cgroup") }

// Of is Own for the process whose cgroup is in the file self. root is where the hierarchy of version 2 is mounted.
func Of(self, root string) (limit, room uint64) {
	data, err := os.ReadFile(self)
	if err != nil {
		return None, None
	}
	for line := range strings.Lines(string(data)) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "0::"); ok {
			return At(name, root)
		}
	}
	return None, None
}

// At returns the lowest limit of the cgroup name, a path below root, and of those above it, and the least that any of them leaves.
//
// Above memory.high the kernel slows the processes down and above memory.max it kills one, so both count.
func At(name, root string) (limit, room uint64) {
	limit, room = None, None
	for name = path.Clean("/" + name); ; name = path.Dir(name) {
		dir := filepath.Join(root, name)
		if here := min(read(filepath.Join(dir, "memory.high")), read(filepath.Join(dir, "memory.max"))); here != None {
			limit = min(limit, here)
			room = min(room, here-min(here, use(dir)))
		}
		if name == "/" {
			return limit, room
		}
	}
}

// read reads a limit. The word "max" means none, and the root has no such file.
func read(file string) uint64 {
	data, err := os.ReadFile(file)
	if err != nil {
		return None
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return None
	}
	return n
}

// use returns the memory of a cgroup without what the kernel takes back when it is needed: the cache of files on a disk, which a build fills soon. Files on a tmpfs stay counted.
func use(dir string) uint64 {
	data, err := os.ReadFile(filepath.Join(dir, "memory.current"))
	if err != nil {
		return 0
	}
	use, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0
	}
	stat, err := os.ReadFile(filepath.Join(dir, "memory.stat"))
	if err != nil {
		return use
	}
	for line := range strings.Lines(string(stat)) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch name {
		case "active_file", "inactive_file", "slab_reclaimable":
			if n, err := strconv.ParseUint(value, 10, 64); err == nil {
				use -= min(use, n)
			}
		}
	}
	return use
}
