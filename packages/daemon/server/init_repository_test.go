package server_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestInitRepository(t *testing.T) {
	cl, _ := arenaDaemon(t)
	ctx := t.Context()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir})
	if err != nil || p.IsGitRepo {
		t.Fatalf("project = %+v, %v", p, err)
	}
	st, err := cl.InitRepository(ctx, dir)
	if err != nil || !st.IsGitRepo || st.Cwd != dir {
		t.Fatalf("status = %+v, %v", st, err)
	}
	diff, err := cl.CheckoutDiff(ctx, protocol.CheckoutDiffRequest{Cwd: dir, Mode: protocol.DiffModeAll})
	if err != nil || len(diff.Files) != 1 {
		t.Fatalf("diff = %+v, %v", diff, err)
	}
	isGit := func() bool {
		t.Helper()
		list, err := cl.ListProjects(ctx)
		if err != nil || len(list) != 1 {
			t.Fatalf("projects = %+v, %v", list, err)
		}
		return list[0].IsGitRepo
	}
	if isGit() {
		t.Fatal("the project offers worktrees of a repository without a commit")
	}

	// The first commit, made here in a terminal, gives it worktrees.
	lifecycleGit(t, dir, "add", "-A")
	lifecycleGit(t, dir, "commit", "-q", "-m", "Start")
	if _, err := cl.CheckoutStatus(ctx, dir, ""); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); !isGit(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the project does not know that its folder is a repository")
		}
	}
}
