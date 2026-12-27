package main

import (
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Caps holds the package-level (-p) and in-package (-parallel) concurrency limits.
type Caps struct {
	Packages int // go test -p
	Parallel int // go test -parallel
}

// ComputeCaps chooses safe concurrency limits for go test given available CPU cores,
// available memory in bytes (0 if unknown), and optional explicit overrides.
//
// Each concurrent test package can link a large binary (~1-2 GB peak RSS for daemon/cli)
// and spawn child processes, so package concurrency is bounded by both CPU count and
// roughly 2 GB of memory headroom per lane. In-package test parallelism is capped at 4
// by default so parallel tests inside concurrent packages do not oversubscribe CPU or I/O.
func ComputeCaps(cpus int, availMemBytes uint64, overrideP, overrideParallel int) Caps {
	if cpus < 1 {
		cpus = 1
	}
	const bytesPerPkgLane = 2 << 30 // 2 GiB per concurrent package lane
	const maxDefaultP = 8
	const maxDefaultParallel = 4

	p := min(cpus, maxDefaultP)
	if availMemBytes > 0 {
		memLanes := max(1, int(availMemBytes/bytesPerPkgLane))
		p = min(p, memLanes)
	}
	par := min(cpus, maxDefaultParallel)

	if overrideP > 0 {
		p = overrideP
	}
	if overrideParallel > 0 {
		par = overrideParallel
	}
	return Caps{
		Packages: max(1, p),
		Parallel: max(1, par),
	}
}

// DefaultCaps computes Caps for the current host, honoring GO_TEST_P and GO_TEST_PARALLEL
// environment variables and explicit CLI flags (flag > env > auto).
func DefaultCaps(flagP, flagParallel int) Caps {
	p := flagP
	if p <= 0 {
		p = envPositiveInt("GO_TEST_P")
	}
	par := flagParallel
	if par <= 0 {
		par = envPositiveInt("GO_TEST_PARALLEL")
	}
	return ComputeCaps(runtime.GOMAXPROCS(0), availableMemoryBytes(), p, par)
}

func envPositiveInt(name string) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// availableMemoryBytes returns an estimate of usable memory on the host,
// respecting Linux cgroup v2 limits when present. Returns 0 if unavailable.
func availableMemoryBytes() uint64 {
	var host uint64
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		host = parseProcMemAvailable(string(data))
	}
	cg := cgroupV2Room("/proc/self/cgroup", "/sys/fs/cgroup")
	switch {
	case host > 0 && cg > 0:
		return min(host, cg)
	case cg > 0:
		return cg
	default:
		return host
	}
}

func parseProcMemAvailable(text string) uint64 {
	for line := range strings.Lines(text) {
		rest, ok := strings.CutPrefix(line, "MemAvailable:")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			return 0
		}
		kb, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return 0
		}
		return kb * 1024
	}
	return 0
}

// cgroupV2Room returns the remaining headroom under cgroup v2 memory.high / memory.max
// (excluding reclaimable file cache), or 0 if no cgroup limit applies.
func cgroupV2Room(selfPath, root string) uint64 {
	data, err := os.ReadFile(selfPath)
	if err != nil {
		return 0
	}
	var room uint64
	hasLimit := false
	for line := range strings.Lines(string(data)) {
		cg, ok := strings.CutPrefix(strings.TrimSpace(line), "0::")
		if !ok {
			continue
		}
		for cur := path.Clean("/" + cg); ; cur = path.Dir(cur) {
			dir := filepath.Join(root, cur)
			lim := readCgroupMinLimit(dir)
			if lim > 0 {
				used := readCgroupNonReclaimable(dir)
				rem := lim - min(lim, used)
				if !hasLimit || rem < room {
					room = rem
					hasLimit = true
				}
			}
			if cur == "/" {
				break
			}
		}
	}
	if !hasLimit {
		return 0
	}
	return max(uint64(1), room)
}

func readCgroupMinLimit(dir string) uint64 {
	var best uint64
	for _, name := range []string{"memory.high", "memory.max"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		v, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
		if err != nil || v == 0 {
			continue
		}
		if best == 0 || v < best {
			best = v
		}
	}
	return best
}

func readCgroupNonReclaimable(dir string) uint64 {
	data, err := os.ReadFile(filepath.Join(dir, "memory.current"))
	if err != nil {
		return 0
	}
	used, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0
	}
	stat, err := os.ReadFile(filepath.Join(dir, "memory.stat"))
	if err != nil {
		return used
	}
	for line := range strings.Lines(string(stat)) {
		k, v, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		switch k {
		case "active_file", "inactive_file", "slab_reclaimable":
			if n, err := strconv.ParseUint(v, 10, 64); err == nil {
				used -= min(used, n)
			}
		}
	}
	return used
}
