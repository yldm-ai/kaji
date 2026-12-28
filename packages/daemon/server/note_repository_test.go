//go:build !js

package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// A checkout whose status git cannot read is not one without changes.
func TestCheckoutStatusSaysThatGitFailed(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for name, text := range map[string]string{"unsaved.txt": "work\n", ".git/index": "no index\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, cl, ctx := startCheckoutDaemon(t)
	if st, err := cl.CheckoutStatus(ctx, dir, ""); err == nil || !strings.Contains(err.Error(), "index file") {
		t.Fatalf("status %+v, %v", st, err)
	}
}
