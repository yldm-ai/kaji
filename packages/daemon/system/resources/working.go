//go:build !js && !ios && !android

package resources

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/internal/proctable"
)

// shells are the programs that wait for a command in a terminal. One that only stands in a directory does no work there, and what it runs is a process of its own.
var shells = []string{"sh", "bash", "zsh", "fish", "dash", "ksh", "tcsh", "csh", "nu", "pwsh", "powershell", "cmd"}

// WorkingIn returns the name of a program of this user that works in dir or below it, "" when there is none. It leaves out waiting shells, what this process started itself, and the process trees of owners. A process that ends meanwhile or that this user may not look at does not count.
func WorkingIn(ctx context.Context, dir string, owners []Owner) (string, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	procs, err := proctable.All(ctx)
	if err != nil {
		return "", err
	}
	rootPrefix := root
	if !strings.HasSuffix(rootPrefix, string(filepath.Separator)) {
		rootPrefix += string(filepath.Separator)
	}
	type found struct {
		pid  int
		name string
	}
	var here []found
	for _, p := range procs {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		cwd, err := p.CwdWithContext(ctx)
		if err != nil || cwd == "" {
			continue
		}
		if cwd != root && !strings.HasPrefix(cwd, rootPrefix) {
			continue
		}
		if rel, err := filepath.Rel(root, cwd); err != nil || !filepath.IsLocal(rel) {
			continue
		}
		name, err := proctable.Name(ctx, p)
		if err != nil {
			continue
		}
		name = strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(name), ".exe"), "-")
		if !slices.Contains(shells, name) {
			here = append(here, found{int(p.Pid), name})
		}
	}
	if len(here) == 0 {
		return "", nil
	}
	parents := make(map[int]int, len(procs))
	for _, p := range procs {
		if ppid, err := proctable.Parent(ctx, p); err == nil {
			parents[int(p.Pid)] = int(ppid)
		}
	}
	own := map[int]bool{os.Getpid(): true}
	for _, o := range owners {
		own[o.PID] = true
	}
	for _, f := range here {
		// It ended meanwhile, as the short git and gh commands of this process do all the time, and nothing tells any more who started it.
		if _, running := parents[f.pid]; !running {
			continue
		}
		pid := f.pid
		// The bound ends a loop that PIDs reused meanwhile could make.
		for range 64 {
			if pid <= 1 || own[pid] {
				break
			}
			pid = parents[pid]
		}
		if !own[pid] {
			return f.name, nil
		}
	}
	return "", nil
}
