//go:build !js

package server

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAWorkspaceBranchIsNoOption asks for the worktree of `kaji run --worktree --on auto` as a command from before the flags refused it does.
func TestAWorkspaceBranchIsNoOption(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=Kaji", "-c", "user.email=kaji@example.com", "commit", "-q", "--allow-empty", "-m", "first"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	_, err = d.createWorkspace(context.Background(), protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true, BranchName: "--on"})
	if err == nil || !strings.Contains(err.Error(), `invalid branch name "--on"`) || strings.Contains(err.Error(), "usage") {
		t.Fatalf("the branch --on: %v", err)
	}
}
