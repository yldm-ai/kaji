//go:build !js

package git

import (
	"os"
	"path/filepath"
	"testing"
)

// TestApplyTaskInAFolderOfTheRepository integrates a task whose workspace is a folder of its repository, while the task changed files of other folders too.
func TestApplyTaskInAFolderOfTheRepository(t *testing.T) {
	t.Parallel()
	r := newTestRepo(t)
	r.write("apps/web/page.txt", "old\n")
	r.write("packages/lib/lib.txt", "old\n")
	r.commitAll("folders")
	base := r.git("rev-parse", "HEAD^{tree}")
	r.write("apps/web/page.txt", "new\n")
	r.write("packages/lib/lib.txt", "new\n")
	result, err := SnapshotTree(r.ctx, r.dir)
	if err != nil {
		t.Fatal(err)
	}
	r.git("reset", "-q", "--hard")
	if err := ApplyTask(r.ctx, filepath.Join(r.dir, "apps", "web"), base, result); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"apps/web/page.txt", "packages/lib/lib.txt"} {
		if b, err := os.ReadFile(filepath.Join(r.dir, rel)); err != nil || string(b) != "new\n" {
			t.Errorf("%s = %q, %v", rel, b, err)
		}
	}
}
