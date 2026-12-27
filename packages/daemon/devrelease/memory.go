//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"math"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/mem"
)

// Budget is memory that commands share which run at the same time. Each takes what it is expected to need before it starts and gives it back when it ended. How much there is comes from the system, so the commands of a rollout stay below the limits of its service, and leave room for others that grow meanwhile.
type Budget struct {
	// free returns how much memory the commands may take now.
	free func(context.Context) uint64
	// turn is held by the caller that is next, so that a large command is not overtaken by small ones for ever.
	turn chan struct{}
	// back wakes that caller up when memory was given back.
	back chan struct{}

	mu sync.Mutex
	// size is what was free when the first of the running commands started, and held what they took of it.
	size, held uint64
}

// NewBudget returns a budget of what free returns.
func NewBudget(free func(context.Context) uint64) *Budget {
	return &Budget{free: free, turn: make(chan struct{}, 1), back: make(chan struct{}, 1)}
}

// SharedBudget is the budget of everything this process builds and tests.
var SharedBudget = NewBudget(freeMemory)

// SingleLane returns a budget that lets one command run at a time.
func SingleLane() *Budget { return NewBudget(func(context.Context) uint64 { return 0 }) }

// Lanes returns how many of up to most commands that take about each bytes have room beside each other when nothing else runs. It is at least 1.
func (b *Budget) Lanes(ctx context.Context, most int, each uint64) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	size := b.size
	if b.held == 0 {
		size = b.free(ctx)
	}
	return lanes(size, most, each)
}

func lanes(room uint64, most int, each uint64) int {
	return max(1, int(min(uint64(max(1, most)), room/each)))
}

// Take waits until a command that needs about each bytes has room, and takes that for as many of them as fit, but no more than most. A command that is larger than the whole budget runs when nothing else does. The caller gives the memory back with the returned function.
func (b *Budget) Take(ctx context.Context, most int, each uint64) (n int, giveBack func(), err error) {
	select {
	case b.turn <- struct{}{}:
		defer func() { <-b.turn }()
	case <-ctx.Done():
		return 0, nil, context.Cause(ctx)
	}
	for {
		if n = b.try(ctx, most, each); n > 0 {
			return n, sync.OnceFunc(func() { b.put(uint64(n) * each) }), nil
		}
		// Others on this computer give memory back without a word.
		select {
		case <-b.back:
		case <-time.After(time.Second):
		case <-ctx.Done():
			return 0, nil, context.Cause(ctx)
		}
	}
}

func (b *Budget) try(ctx context.Context, most int, each uint64) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	room := b.free(ctx)
	if b.held == 0 {
		b.size = room
	} else if room = min(room, b.size-min(b.size, b.held)); room < each {
		return 0
	}
	n := lanes(room, most, each)
	b.held += uint64(n) * each
	return n
}

func (b *Budget) put(bytes uint64) {
	b.mu.Lock()
	b.held -= bytes
	b.mu.Unlock()
	select {
	case b.back <- struct{}{}:
	default:
	}
}

// freeMemory returns the smaller of half of the memory that the computer has available, because a rollout is rarely alone there, and of what the limits of this process leave.
func freeMemory(ctx context.Context) uint64 {
	free := uint64(math.MaxUint64)
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		free = vm.Available / 2
	}
	return min(free, cgroupRoom("/proc/self/cgroup", "/sys/fs/cgroup"))
}

// cgroupRoom returns how much memory the limits of the cgroup in the file self, and of those above it, leave. root is where the hierarchy of version 2 is mounted. Without a limit, and on a system without such cgroups, it is math.MaxUint64.
//
// Above memory.high the kernel slows the processes down and above memory.max it kills one, so both count.
func cgroupRoom(self, root string) uint64 {
	room := uint64(math.MaxUint64)
	data, err := os.ReadFile(self)
	if err != nil {
		return room
	}
	for line := range strings.Lines(string(data)) {
		name, ok := strings.CutPrefix(strings.TrimSpace(line), "0::")
		if !ok {
			continue
		}
		for name = path.Clean("/" + name); ; name = path.Dir(name) {
			dir := filepath.Join(root, name)
			limit := min(cgroupLimit(filepath.Join(dir, "memory.high")), cgroupLimit(filepath.Join(dir, "memory.max")))
			if limit != math.MaxUint64 {
				room = min(room, limit-min(limit, cgroupUse(dir)))
			}
			if name == "/" {
				return room
			}
		}
	}
	return room
}

// cgroupLimit reads a limit. The word "max" means none, and the root has no such file.
func cgroupLimit(file string) uint64 {
	data, err := os.ReadFile(file)
	if err != nil {
		return math.MaxUint64
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return math.MaxUint64
	}
	return n
}

// cgroupUse returns the memory of a cgroup without what the kernel takes back when it is needed: the cache of files on a disk, which a build fills soon. Files on a tmpfs stay counted.
func cgroupUse(dir string) uint64 {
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
