package proctable

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The calls of gopsutil that list processes read kern.proc.all on macOS, which waits for a process that hangs while it replaces its program. A daemon that uses one of them stops with it.
func TestTheDaemonListsProcessesOnlyHere(t *testing.T) {
	root, waits := filepath.Join("..", ".."), []string{"process.Processes", "process.Pids(", "process.PidsWithContext(", ".ChildrenWithContext(", ".Children()", `"kern.proc`}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "proctable" || d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		// These files are never built for macOS.
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, "_linux.go") || strings.HasSuffix(name, "_windows.go") || path == filepath.Join(root, "system", "resources", "procs_unix.go") || path == filepath.Join(root, "release", "devrelease", "prune_other.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, call := range waits {
			if strings.Contains(string(src), call) {
				t.Errorf("%s uses %s; use proctable instead, which never waits on macOS", path, call)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
