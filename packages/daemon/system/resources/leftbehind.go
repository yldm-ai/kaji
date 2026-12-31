//go:build !js && !ios && !android

package resources

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/yldm-ai/kaji/packages/daemon/internal/proctable"
)

// leftBehindGrace is how long a program has to stop after it was asked to.
const leftBehindGrace = 5 * time.Second

// EndLeftBehind ends the programs that work in dir or below it and were started for one of the values, going by the variable key in their environment, and returns their names. They outlive whoever started them when they went into the background by themselves, such as a development server. This process and those above it stay, and so does every program whose environment cannot be read.
func EndLeftBehind(ctx context.Context, dir, key string, values []string) ([]string, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	procs, err := proctable.All(ctx)
	if err != nil {
		return nil, err
	}
	above := map[int32]bool{}
	for pid := int32(os.Getpid()); pid > 1 && !above[pid]; {
		above[pid] = true
		if pid, err = proctable.Parent(ctx, &process.Process{Pid: pid}); err != nil {
			break
		}
	}
	type left struct {
		*process.Process
		started time.Time
	}
	var found []left
	var names []string
	for _, p := range procs {
		cwd, err := p.CwdWithContext(ctx)
		if err != nil || cwd == "" || above[p.Pid] {
			continue
		}
		if rel, err := filepath.Rel(root, cwd); err != nil || !filepath.IsLocal(rel) {
			continue
		}
		env, err := p.EnvironWithContext(ctx)
		if err != nil || !slices.ContainsFunc(env, func(v string) bool {
			name, value, _ := strings.Cut(v, "=")
			return name == key && value != "" && slices.Contains(values, value)
		}) {
			continue
		}
		name, _ := proctable.Name(ctx, p)
		started, err := proctable.Started(ctx, p)
		if err != nil {
			continue
		}
		if err := p.TerminateWithContext(ctx); err != nil {
			continue
		}
		found, names = append(found, left{p, started}), append(names, name)
	}
	// The start time is compared too, so a process that got the number of one that ended is left alone.
	running := func(p left) bool {
		started, err := proctable.Started(ctx, p.Process)
		return err == nil && started.Equal(p.started) && !proctable.Ended(ctx, p.Process)
	}
	for end := time.Now().Add(leftBehindGrace); time.Now().Before(end) && slices.ContainsFunc(found, running); {
		select {
		case <-ctx.Done():
			return names, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	var errs []error
	for _, p := range found {
		if running(p) {
			errs = append(errs, p.KillWithContext(ctx))
		}
	}
	return names, errors.Join(errs...)
}
