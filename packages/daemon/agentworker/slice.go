//go:build !js

package agentworker

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// agentsSlice is the systemd slice that holds the workers, with the agents and the builds they start. A limit on it, set with `systemctl --user set-property kaji-agents.slice MemoryHigh=…`, leaves the daemon alone.
const agentsSlice = "kaji-agents.slice"

// errOutOfMemory is why a worker or a turn ended when the kernel killed one of the worker's processes for its memory.
var errOutOfMemory = errors.New("the system ended a program of this agent, because the memory of the computer or of " + agentsSlice + " ran out")

// cgroup is where a worker's processes are counted: a directory below /sys/fs/cgroup, or empty when it has none of its own.
type cgroup string

// cgroupIn returns the cgroup that the file, such as /proc/self/cgroup, names, when it is one of the workers'. In any other, the kernel's kills can be somebody else's.
func cgroupIn(file, root string) cgroup {
	data, _ := os.ReadFile(file)
	for line := range strings.Lines(string(data)) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "0::"); ok && strings.Contains(name, "/"+agentsSlice+"/") {
			return cgroup(filepath.Join(root, filepath.Clean("/"+name)))
		}
	}
	return ""
}

// kills returns how many of the processes the kernel has killed for want of memory.
func (g cgroup) kills() uint64 {
	if g == "" {
		return 0
	}
	data, _ := os.ReadFile(filepath.Join(string(g), "memory.events"))
	for line := range strings.Lines(string(data)) {
		if value, ok := strings.CutPrefix(line, "oom_kill "); ok {
			n, _ := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
			return n
		}
	}
	return 0
}
