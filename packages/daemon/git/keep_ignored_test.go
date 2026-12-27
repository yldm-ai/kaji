//go:build !js

package git

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDiscardKeepsFilesOnlyADiscardedRuleIgnores throws away an edited .gitignore together with other changes.
func TestDiscardKeepsFilesOnlyADiscardedRuleIgnores(t *testing.T) {
	t.Parallel()
	for _, cwd := range []string{".", "app"} {
		t.Run(cwd, func(t *testing.T) {
			r := newTestRepo(t)
			r.write("app/.gitignore", "*.tmp\n")
			r.write("app/main.txt", "main\n")
			r.commitAll("app")
			r.write("app/.gitignore", "*.tmp\nmine.txt\nstate/\n")
			r.write("app/main.txt", "edited\n")
			kept := []string{"app/mine.txt", "app/state/a/b.txt", "app/notes/mine.txt", "app/[id] x/mine.txt", "app/old.tmp"}
			for _, rel := range kept {
				r.write(rel, "the user's own\n")
			}
			r.write("app/new.txt", "new\n")
			r.write("app/notes/new.txt", "new\n")
			if err := r.svc.Discard(r.ctx, filepath.Join(r.dir, cwd), nil); err != nil {
				t.Fatal(err)
			}
			for _, rel := range kept {
				if _, err := os.Stat(filepath.Join(r.dir, rel)); err != nil {
					t.Errorf("an ignored file is gone: %v", err)
				}
			}
			for _, rel := range []string{"app/new.txt", "app/notes/new.txt"} {
				if _, err := os.Stat(filepath.Join(r.dir, rel)); !os.IsNotExist(err) {
					t.Errorf("%s was not discarded: %v", rel, err)
				}
			}
			if got := r.git("diff", "--name-only"); got != "" {
				t.Errorf("still changed: %s", got)
			}
		})
	}
}
