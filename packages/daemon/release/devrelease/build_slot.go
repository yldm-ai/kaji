//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

// DefaultMaxConcurrentBuilds caps how many heavy rollout or client builds run at once on one host.
// A cap of 1 prevents server rollout builds/checks and iOS store builds from competing on Mac Studio. Simulator runs and the clients for computers take no slot.
const DefaultMaxConcurrentBuilds = 1

// MaxConcurrentBuildsEnv overrides DefaultMaxConcurrentBuilds when no explicit flag or config value is set.
const MaxConcurrentBuildsEnv = "KAJI_MAX_CONCURRENT_BUILDS"

// BuildSlotDir returns the directory holding cross-process heavy-build slot locks under home.
func BuildSlotDir(home string) string { return filepath.Join(home, "build-slots") }

// ResolveMaxConcurrentBuilds returns the effective heavy-build concurrency cap.
// Precedence: explicit (> 0), then KAJI_MAX_CONCURRENT_BUILDS (> 0), then DefaultMaxConcurrentBuilds.
func ResolveMaxConcurrentBuilds(explicit int) int {
	if explicit > 0 {
		return explicit
	}
	if raw := strings.TrimSpace(os.Getenv(MaxConcurrentBuildsEnv)); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	return DefaultMaxConcurrentBuilds
}

// HeavyBuildJobs returns a bounded compiler/build job count for heavy simulator or store builds.
// When explicit > 0 it is returned directly; otherwise it uses half the host CPUs capped at 4.
func HeavyBuildJobs(explicit int) int {
	if explicit > 0 {
		return explicit
	}
	return max(1, min(4, runtime.NumCPU()/2))
}

// BuildSlotPool coordinates heavy builds across separate processes using OS file locks.
// Locks are released automatically by the OS if a process exits or crashes.
type BuildSlotPool struct {
	Dir   string
	Limit int
	// Poll is how often Acquire retries when all slots are busy; defaults to 2 seconds.
	Poll time.Duration
}

// BuildSlot is an acquired cross-process heavy-build slot.
type BuildSlot struct {
	Index int
	Owner string
	lock  *config.InstanceLock
	once  sync.Once
}

// NewBuildSlotPool returns a slot pool in dir with cap limit (defaulting via ResolveMaxConcurrentBuilds when <= 0).
func NewBuildSlotPool(dir string, limit int) *BuildSlotPool {
	return &BuildSlotPool{Dir: dir, Limit: ResolveMaxConcurrentBuilds(limit), Poll: 2 * time.Second}
}

func (p *BuildSlotPool) limit() int {
	if p == nil || p.Limit <= 0 {
		return DefaultMaxConcurrentBuilds
	}
	return p.Limit
}

func (p *BuildSlotPool) poll() time.Duration {
	if p == nil || p.Poll <= 0 {
		return 2 * time.Second
	}
	return p.Poll
}

func (p *BuildSlotPool) slotPath(index int) string {
	return filepath.Join(p.Dir, fmt.Sprintf("slot-%d.lock", index))
}

// TryAcquire attempts to acquire a free build slot without waiting.
// It returns (slot, true, nil) on success or (nil, false, nil) when all slots are held.
func (p *BuildSlotPool) TryAcquire(owner string) (*BuildSlot, bool, error) {
	if p == nil || p.Dir == "" {
		return &BuildSlot{Owner: owner}, true, nil
	}
	limit := p.limit()
	for i := range limit {
		lock, ok, err := config.TryLockFile(p.slotPath(i))
		if err != nil {
			return nil, false, err
		}
		if !ok {
			continue
		}
		writeSlotHolder(lock.File(), owner)
		return &BuildSlot{Index: i, Owner: owner, lock: lock}, true, nil
	}
	return nil, false, nil
}

// Acquire waits until a heavy-build slot is free or ctx is cancelled.
// If all slots are busy, onWait (when non-nil) is invoked once with a plain description of current holders.
func (p *BuildSlotPool) Acquire(ctx context.Context, owner string, onWait func(holders string)) (*BuildSlot, error) {
	if p == nil || p.Dir == "" {
		return &BuildSlot{Owner: owner}, nil
	}
	waited := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		slot, ok, err := p.TryAcquire(owner)
		if err != nil {
			return nil, err
		}
		if ok {
			return slot, nil
		}
		if !waited {
			waited = true
			if onWait != nil {
				onWait(p.Holders())
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(p.poll()):
		}
	}
}

// Holders returns a short, human-readable summary of who currently holds the slots.
func (p *BuildSlotPool) Holders() string {
	if p == nil || p.Dir == "" {
		return ""
	}
	var out []string
	for i := range p.limit() {
		data, err := os.ReadFile(p.slotPath(i))
		if err != nil {
			continue
		}
		if line := strings.TrimSpace(string(data)); line != "" {
			out = append(out, line)
		}
	}
	if len(out) == 0 {
		return "another build"
	}
	return strings.Join(out, ", ")
}

// Release gives the build slot back to the pool. Safe to call multiple times or on a nil slot.
func (s *BuildSlot) Release() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		if s.lock == nil {
			return
		}
		if f := s.lock.File(); f != nil {
			_ = f.Truncate(0)
		}
		s.lock.Release()
		s.lock = nil
	})
}

func writeSlotHolder(f *os.File, owner string) {
	if f == nil {
		return
	}
	label := strings.TrimSpace(owner)
	if label == "" {
		label = "build"
	}
	_ = f.Truncate(0)
	_, _ = f.Seek(0, 0)
	_, _ = fmt.Fprintf(f, "%s (pid %d)\n", label, os.Getpid())
	_ = f.Sync()
}
