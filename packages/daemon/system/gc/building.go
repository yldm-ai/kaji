//go:build !js && !ios && !android

package gc

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

// builders are the programs that read the caches of BuildCaches. The go command runs as long as the build or test it started, so the tools it calls are only here for one that was killed. It also runs as long as a program that it built and started (see onlyWaits).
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
		if name, err := p.NameWithContext(ctx); err == nil && isBuilder(name) && !ended(ctx, p) && !onlyWaits(ctx, p) {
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

// onlyWaits reports whether p is a "go run" or "go tool" whose program runs, so that its own build is over. A development server that runs all day would otherwise keep a cache from being cut for as long. What such a program builds has a go command of its own.
func onlyWaits(ctx context.Context, p *process.Process) bool {
	args, err := p.CmdlineSliceWithContext(ctx)
	if err != nil || !runsProgram(args) {
		return false
	}
	children, err := p.ChildrenWithContext(ctx)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(children, func(c *process.Process) bool {
		args, err := c.CmdlineSliceWithContext(ctx)
		return err == nil && len(args) > 0 && builtByGo(args[0])
	})
}

// runsProgram reports whether args are those of a go command that builds a program and runs it.
func runsProgram(args []string) bool {
	if len(args) < 2 {
		return false
	}
	args = args[1:]
	switch {
	case args[0] == "-C" && len(args) > 2:
		args = args[2:]
	case strings.HasPrefix(args[0], "-C=") && len(args) > 1:
		args = args[1:]
	}
	return args[0] == "run" || args[0] == "tool"
}

// builtByGo reports whether path is where a go command puts a program that it runs: the folder "exe" of its work directory, or an entry of the build cache, whose name is a hash and "-d". The tools of a build are in neither.
func builtByGo(path string) bool {
	dir := filepath.Base(filepath.Dir(path))
	hash, cached := strings.CutSuffix(dir, "-d")
	return dir == "exe" || cached && len(hash) == 64
}

func isBuilder(name string) bool {
	return slices.Contains(builders, strings.TrimSuffix(strings.ToLower(name), ".exe"))
}
