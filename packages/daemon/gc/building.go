//go:build !js && !ios && !android

package gc

import (
	"context"
	"slices"
	"strings"

	"github.com/shirou/gopsutil/v4/process"
)

// builders are the programs that read the caches of BuildCaches. The go command runs as long as the build or test it started, so the tools it calls are only here for one that was killed.
var builders = []string{"go", "compile", "link", "vet", "golangci-lint", "staticcheck"}

// Building reports whether a program that uses a build cache runs on this computer, and also when that cannot be found out.
func Building(ctx context.Context) bool {
	procs, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return true
	}
	for _, p := range procs {
		// One that ended meanwhile has no name.
		if name, err := p.NameWithContext(ctx); err == nil && isBuilder(name) {
			return true
		}
	}
	return ctx.Err() != nil
}

func isBuilder(name string) bool {
	return slices.Contains(builders, strings.TrimSuffix(strings.ToLower(name), ".exe"))
}
