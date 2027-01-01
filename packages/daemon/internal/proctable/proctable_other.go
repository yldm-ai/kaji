//go:build (!darwin || ios) && !js

package proctable

import (
	"context"
	"runtime"
	"slices"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

// All returns every process.
func All(ctx context.Context) ([]*process.Process, error) { return process.ProcessesWithContext(ctx) }

// Parent returns the process ID of the parent of p, or an error when p has ended. Linux gives 0 as the parent of a process that it is just removing, as it does for the first process of a container, which still runs.
func Parent(ctx context.Context, p *process.Process) (int32, error) {
	parent, err := p.PpidWithContext(ctx)
	if err != nil || parent != 0 || runtime.GOOS != "linux" {
		return parent, err
	}
	if state, err := p.StatusWithContext(ctx); err != nil || slices.Contains(state, process.UnknownState) {
		return 0, process.ErrorProcessNotRunning
	}
	return parent, nil
}

// fresh is p without what gopsutil remembers of it. A process that ended keeps its name and start time there, and one that got its number would pass for it.
func fresh(p *process.Process) *process.Process { return &process.Process{Pid: p.Pid} }

// Name returns the name of the program of p.
func Name(ctx context.Context, p *process.Process) (string, error) {
	return fresh(p).NameWithContext(ctx)
}

// Started returns when p started.
func Started(ctx context.Context, p *process.Process) (time.Time, error) {
	ms, err := fresh(p).CreateTimeWithContext(ctx)
	if err != nil {
		return time.Time{}, err
	}
	return time.UnixMilli(ms), nil
}

// Ended reports whether p only still has a number, because it is a zombie.
func Ended(ctx context.Context, p *process.Process) bool {
	state, err := p.StatusWithContext(ctx)
	return err == nil && (slices.Contains(state, process.Zombie) || slices.Contains(state, process.UnknownState))
}

// InFront reports whether child, which shell started, is in the foreground of their terminal.
func InFront(ctx context.Context, _, child *process.Process) (bool, error) {
	return child.ForegroundWithContext(ctx)
}
