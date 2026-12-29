package git

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestBranchNameNeedsNoRepository checks names in the folder of a worktree whose repository is gone, where a daemon may have been started.
func TestBranchNameNeedsNoRepository(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+filepath.Join(dir, "gone")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	s := &Service{}
	for _, name := range []string{"mei/a", "develop", "release/1.2"} {
		if err := s.CheckBranchName(t.Context(), name); err != nil {
			t.Errorf("%q is refused: %v", name, err)
		}
	}
	for _, name := range []string{"", "my work/a", "a..b", "a.lock", "-a", "HEAD", "@{-1}", "/a", "a/"} {
		if s.CheckBranchName(t.Context(), name) == nil {
			t.Errorf("%q is taken for a branch", name)
		}
	}
}

// The defaults of new branches are about no repository either. An edit of the settings was refused in such a folder.
func TestBranchDefaultsNeedNoRepository(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+filepath.Join(dir, "gone")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, next := range []protocol.WorktreesConfig{{BranchPrefix: "mei/"}, {Base: "develop"}} {
		if err := CheckBranchDefaults(t.Context(), &next, protocol.WorktreesConfig{}); err != nil {
			t.Errorf("%+v is refused: %v", next, err)
		}
	}
	for _, next := range []protocol.WorktreesConfig{{BranchPrefix: "my work/"}, {BranchPrefix: "-"}, {Base: "a..b"}, {Base: "HEAD"}, {Base: "@{-1}"}} {
		if CheckBranchDefaults(t.Context(), &next, protocol.WorktreesConfig{}) == nil {
			t.Errorf("%+v is taken", next)
		}
	}
}
