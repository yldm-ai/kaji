package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// An agent knows its folder without symbolic links, such as /private/tmp/app for /tmp/app, and its new workspace must not bring a second project.
func TestAFolderIsOneProjectUnderEveryPath(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	folder, other := t.TempDir(), t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(folder, link); err != nil {
		t.Skip(err)
	}
	first, err := d.createProject(t.Context(), protocol.CreateProjectRequest{Path: link})
	if err != nil {
		t.Fatal(err)
	}
	again, err := d.createProject(t.Context(), protocol.CreateProjectRequest{Path: folder})
	if err != nil || again.ID != first.ID || again.Path != link {
		t.Fatalf("the folder is the project %s at %s, want %s: %v", again.ID, again.Path, first.ID, err)
	}
	apart, err := d.createProject(t.Context(), protocol.CreateProjectRequest{Path: other})
	if err != nil || apart.ID == first.ID {
		t.Fatalf("another folder is the project %s: %v", apart.ID, err)
	}
	if list, err := d.store.ListProjects(); err != nil || len(list) != 2 {
		t.Fatalf("%d projects, want 2: %v", len(list), err)
	}
}
