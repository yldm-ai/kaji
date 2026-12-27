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
