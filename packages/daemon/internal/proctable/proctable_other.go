//go:build (!darwin || ios) && !js

package proctable

import (
	"context"
	"slices"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

// All returns every process.
func All(ctx context.Context) ([]*process.Process, error) { return process.ProcessesWithContext(ctx) }

// Parent returns the process ID of the parent of p.
func Parent(ctx context.Context, p *process.Process) (int32, error) { return p.PpidWithContext(ctx) }

// Name returns the name of the program of p.
func Name(ctx context.Context, p *process.Process) (string, error) { return p.NameWithContext(ctx) }

// Started returns when p started.
func Started(ctx context.Context, p *process.Process) (time.Time, error) {
	ms, err := p.CreateTimeWithContext(ctx)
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
