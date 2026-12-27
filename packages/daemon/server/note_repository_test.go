//go:build !js

package server

import (
	"os/exec"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A folder that became a repository after it was added as a project offers worktrees once somebody looks at it.
func TestProjectBecomesARepository(t *testing.T) {
	dir := t.TempDir()
	_, cl, ctx := startCheckoutDaemon(t)
	added, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir})
	if err != nil || added.IsGitRepo {
		t.Fatalf("added %+v, %v", added, err)
	}
	for _, args := range [][]string{{"init", "-b", "main"}, {"-c", "user.name=Demo Dev", "-c", "user.email=dev@example.com", "commit", "--allow-empty", "-m", "initial"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	if st, err := cl.CheckoutStatus(ctx, dir, ""); err != nil || !st.IsGitRepo || st.GitMissing {
		t.Fatalf("status %+v, %v", st, err)
	}
	list, err := cl.ListProjects(ctx)
	if err != nil || len(list) != 1 || !list[0].IsGitRepo {
		t.Fatalf("projects %+v, %v", list, err)
	}
}
