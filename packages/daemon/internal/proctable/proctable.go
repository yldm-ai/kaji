//go:build !js

// Package proctable lists the processes of this computer and says what the process table has about one. On macOS it asks proc_pidinfo, because the sysctls kern.proc.all and kern.proc.pid, which ps and gopsutil read, wait for every process that is just replacing its program. Under load such a replacement takes seconds, and one that hangs keeps all of them waiting until the computer restarts.
package proctable

import (
	"context"

	"github.com/shirou/gopsutil/v4/process"
)

// Children returns the processes that p started and that still run.
func Children(ctx context.Context, p *process.Process) ([]*process.Process, error) {
	all, err := All(ctx)
	if err != nil {
		return nil, err
	}
	var out []*process.Process
	for _, c := range all {
		if parent, err := Parent(ctx, c); err == nil && parent == p.Pid {
			out = append(out, c)
		}
	}
	return out, ctx.Err()
}
