//go:build !js

package server

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestProjectRemoteIsSavedWithoutLogin also starts a daemon whose project an earlier version saved.
func TestProjectRemoteIsSavedWithoutLogin(t *testing.T) {
	const plain, withLogin = "https://example.com/acme/shop.git", "https://mona:secret@example.com/acme/shop.git"
	repo, home := seedCheckoutRepo(t), t.TempDir()
	gitCmd(t, repo, "remote", "add", "origin", withLogin)
	d, cl, ctx := startAt(t, home)
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil || proj.RemoteURL != plain {
		t.Errorf("a new project has the remote %q, %v", proj.RemoteURL, err)
	}
	if _, _, err := d.store.UpdateProject(proj.ID, func(p *protocol.Project) bool { p.RemoteURL = withLogin; return true }); err != nil {
		t.Fatal(err)
	}
	_ = cl.Close()
	d.Close()
	d, _, _ = startAt(t, home)
	if saved, ok, err := d.store.GetProject(proj.ID); err != nil || !ok || saved.RemoteURL != plain {
		t.Errorf("after a restart the project has the remote %q, %v, %v", saved.RemoteURL, ok, err)
	}
}

// TestRemoteOfAFolderThatBecameARepositoryIsSavedWithoutLogin adds the project before its folder is a repository.
func TestRemoteOfAFolderThatBecameARepositoryIsSavedWithoutLogin(t *testing.T) {
	dir := t.TempDir()
	d, cl, ctx := startAt(t, t.TempDir())
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir})
	if err != nil || proj.IsGitRepo {
		t.Fatalf("project %+v, %v", proj, err)
	}
	gitCmd(t, dir, "init", "-b", "main")
	gitCmd(t, dir, "commit", "--allow-empty", "-m", "initial")
	gitCmd(t, dir, "remote", "add", "origin", "https://mona:secret@example.com/acme/shop.git")
	st, err := d.git.ReadStatus(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	d.noteRepository(ctx, st)
	if saved, _, err := d.store.GetProject(proj.ID); err != nil || !saved.IsGitRepo || saved.RemoteURL != "https://example.com/acme/shop.git" {
		t.Errorf("project %+v, %v", saved, err)
	}
}
