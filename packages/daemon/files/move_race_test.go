//go:build !js

package files

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Two windows, or a window and an agent, can put a file in the same place at the same moment. Only one gets it, and the other file stays where it was.
func TestRenameTogetherReplacesNothing(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	for i := range 400 {
		names := []string{"a", "b", "c", "d"}
		for _, name := range names {
			writeFile(t, filepath.Join(root, name), name)
		}
		to := fmt.Sprintf("to-%d", i)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for _, name := range names {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_ = svc.Rename(root, name, to)
			}()
		}
		close(start)
		wg.Wait()
		left := 0
		for _, name := range append(names, to) {
			if _, err := os.Lstat(filepath.Join(root, name)); err == nil {
				left++
			}
		}
		if left != len(names) {
			t.Fatalf("round %d: %d of %d files are left", i, left, len(names))
		}
	}
}
