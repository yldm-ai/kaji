//go:build !js

package git

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func newSHA256Repo(t *testing.T) *testRepo {
	t.Helper()
	r := newTestRepo(t)
	if err := os.RemoveAll(filepath.Join(r.dir, ".git")); err != nil {
		t.Fatal(err)
	}
	r.git("init", "-q", "-b", "main", "--object-format=sha256")
	r.git("config", "user.email", "test@kaji.dev")
	r.git("config", "user.name", "Kaji Test")
	r.git("config", "commit.gpgsign", "false")
	return r
}

func TestRepositoryWithSHA256Objects(t *testing.T) {
	t.Parallel()
	r := newSHA256Repo(t)
	tree, err := SnapshotTree(r.ctx, r.dir)
	if err != nil || len(tree) != 64 {
		t.Errorf("snapshot before the first commit = %q, %v", tree, err)
	}
	r.git("add", "-A")
	st := r.svc.Status(r.ctx, r.dir, "")
	if st.Additions != 3 {
		t.Errorf("status before the first commit = %+v", st)
	}
	diff, err := r.svc.Diff(r.ctx, r.dir, protocol.DiffModeWorkingTree, "")
	if err != nil || len(diff) != 1 || diff[0].Path != "app.txt" {
		t.Errorf("diff before the first commit = %+v, %v", diff, err)
	}
	r.git("commit", "-q", "-m", "first")
	commit, err := r.svc.CommitDiff(r.ctx, r.dir, r.git("rev-parse", "HEAD"), "", "")
	if err != nil || len(commit.Files) != 1 || commit.Files[0].Additions != 3 {
		t.Fatalf("diff of the first commit = %+v, %v", commit, err)
	}
}
