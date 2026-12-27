//go:build !js

package git

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestMirrorKeepsFilesOnlyTheMirroredRulesIgnore has a file in the target that only an uncommitted .gitignore of the mirrored workspace ignores.
func TestMirrorKeepsFilesOnlyTheMirroredRulesIgnore(t *testing.T) {
	_, src, dst := moveRepos(t)
	ctx := context.Background()
	svc := NewService()
	branch, head := mustGit(t, dst, "branch", "--show-current"), mustGit(t, dst, "rev-parse", "HEAD")
	mirrored := func() {
		// What applying a workspace with an uncommitted rule leaves, and a file the user then made next to it.
		writeFile(t, filepath.Join(dst, ".gitignore"), ".env\nlocal.db\n")
		writeFile(t, filepath.Join(dst, "mirrored.txt"), "from the source\n")
		writeFile(t, filepath.Join(dst, "local.db"), "the user's own\n")
	}
	kept := func(step string) {
		t.Helper()
		if b, err := os.ReadFile(filepath.Join(dst, "local.db")); err != nil || string(b) != "the user's own\n" {
			t.Fatalf("%s: ignored file = %q, %v", step, b, err)
		}
		if _, err := os.Stat(filepath.Join(dst, "mirrored.txt")); !os.IsNotExist(err) {
			t.Fatalf("%s: what the previous apply left is still there: %v", step, err)
		}
	}

	mirrored()
	g := protocol.SessionMoveGit{HeadSHA: mustGit(t, src, "rev-parse", "HEAD"), Branch: "main", RemoteURL: mustGit(t, src, "remote", "get-url", "origin")}
	if _, _, err := svc.ApplyMirror(ctx, dst, g, "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	kept("apply")

	mirrored()
	if err := svc.RestoreMirrorTarget(ctx, dst, branch, head); err != nil {
		t.Fatal(err)
	}
	kept("restore")
}
