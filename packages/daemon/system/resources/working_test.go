//go:build darwin || linux

package resources

import (
	"context"
	"os/exec"
	"sync"
	"testing"
	"time"
)

// Kaji runs short git and gh commands in the folder of a workspace all the time. One that ends while the folder is examined must not be taken for a program of somebody else.
func TestWorkingInLeavesOutItsOwnShortCommands(t *testing.T) {
	dir := t.TempDir()
	ctx, stop := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer wg.Wait()
	defer stop()
	for range 8 {
		wg.Go(func() {
			for ctx.Err() == nil {
				cmd := exec.CommandContext(ctx, "sleep", "0.03")
				cmd.Dir = dir
				_ = cmd.Run()
			}
		})
	}
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		name, err := WorkingIn(t.Context(), dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		if name != "" {
			t.Fatalf("its own command %q counts as a program of somebody else", name)
		}
	}
}
