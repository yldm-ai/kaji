//go:build !js && !ios && !android

package gc

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

// builders are the programs that read the caches of BuildCaches. The go command runs as long as the build or test it started, so the tools it calls are only here for one that was killed.
var builders = []string{"go", "compile", "link", "vet", "golangci-lint", "staticcheck"}

// Building reports whether a program that uses a build cache runs on this computer, and since when the oldest one does. When that cannot be found out, one runs, since the zero time.
func Building(ctx context.Context) (since time.Time, running bool) {
	procs, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return time.Time{}, true
	}
	unknown := false
	for _, p := range procs {
		// One that ended meanwhile has no name.
		if name, err := p.NameWithContext(ctx); err == nil && isBuilder(name) && !ended(ctx, p) {
			running = true
			ms, err := p.CreateTimeWithContext(ctx)
			if at := time.UnixMilli(ms); err != nil || ms <= 0 {
				unknown = true
			} else if since.IsZero() || at.Before(since) {
				since = at
			}
		}
	}
	if ctx.Err() != nil || unknown {
		return time.Time{}, true
	}
	return since, running
}

// ended reports whether p only still has a number: a zombie, or one that macOS does not get done with exiting, which stays until the computer restarts. One of those kept a Mac from ever having a pause between builds for days. Neither has a command line, and one whose command line is only not shown to this user has a state.
func ended(ctx context.Context, p *process.Process) bool {
	if args, err := p.CmdlineSliceWithContext(ctx); err == nil && len(args) > 0 {
		return false
	}
	state, err := p.StatusWithContext(ctx)
	return err == nil && (slices.Contains(state, process.Zombie) || slices.Contains(state, process.UnknownState))
}

func isBuilder(name string) bool {
	return slices.Contains(builders, strings.TrimSuffix(strings.ToLower(name), ".exe"))
}
