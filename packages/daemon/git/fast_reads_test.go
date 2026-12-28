//go:build !js

package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A file that became a link has two patches, one that takes the old text away and one that adds the link. Reading the patches of all files at once must keep both, as reading one does.
func TestAFileThatBecameALinkShowsBothHalves(t *testing.T) {
	r := newTestRepo(t)
	r.write("guard.sh", "check the caller\n")
	r.commitAll("guard")
	r.write("app.txt", "one\n")
	if err := os.Remove(filepath.Join(r.dir, "guard.sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("elsewhere", filepath.Join(r.dir, "guard.sh")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, paths := range [][]string{nil, {"guard.sh"}} {
		diff, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeWorkingTree, Paths: paths})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, f := range diff.Files {
			if f.Path != "guard.sh" {
				continue
			}
			found = true
			if !strings.Contains(f.Patch, "-check the caller") || !strings.Contains(f.Patch, "+elsewhere") {
				t.Errorf("paths %v: the patch lacks a half:\n%s", paths, f.Patch)
			}
		}
		if !found {
			t.Fatalf("paths %v: guard.sh is not in the diff: %+v", paths, diff.Files)
		}
	}
}

func TestAFolderThroughALinkIsInItsRepository(t *testing.T) {
	r := newTestRepo(t)
	r.write("apps/web/main.go", "package main\n")
	r.commitAll("web")
	link := filepath.Join(t.TempDir(), "web")
	if err := os.Symlink(filepath.Join(r.dir, "apps", "web"), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if !r.svc.IsGitRepo(r.ctx, link) {
		t.Error("a folder of a repository counts as outside of it when a link leads there")
	}
	if outside := t.TempDir(); r.svc.IsGitRepo(r.ctx, outside) {
		t.Error("an ordinary folder counts as a repository")
	}
}

// Git keeps some refs beside the HEAD of a worktree, and takes no name that leads out of refs. For those the direct read leaves the answer to git.
func TestDirectReadsLeaveUnsharedRefsToGit(t *testing.T) {
	r := newTestRepo(t)
	gitDir := filepath.Join(r.dir, ".git")
	layout := repoLayout{topLevel: r.dir, commonDir: gitDir, gitDir: gitDir, headPath: filepath.Join(gitDir, "HEAD")}
	head := r.git("rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(gitDir, "ORIG_HEAD"), []byte(head+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"refs/heads/../../ORIG_HEAD", "refs/worktree/mine", "refs/bisect/bad", "refs/rewritten/onto", "refs/heads//main", "refs/heads/./main"} {
		if _, ok := readDirectRefExists(layout, ref); ok {
			t.Errorf("readDirectRefExists answers for %s", ref)
		}
		if oid, ok := readDirectRefOID(layout, ref); ok {
			t.Errorf("readDirectRefOID answers %s for %s", oid, ref)
		}
	}
	if exists, ok := readDirectRefExists(layout, "refs/heads/main"); !exists || !ok {
		t.Error("refs/heads/main is no longer read directly")
	}
	if oid, ok := readDirectRefOID(layout, "refs/heads/main"); !ok || oid != head {
		t.Errorf("refs/heads/main = %s, %v", oid, ok)
	}
}
