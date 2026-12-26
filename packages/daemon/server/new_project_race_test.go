//go:build !js && !windows

package server

import (
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Workspaces started at the same moment in a directory nobody opened before all find it unregistered; only one may add it.
func TestWorkspacesCreatedAtOnceShareTheirNewProject(t *testing.T) {
	repo := seedCheckoutRepo(t)
	d, cl, ctx := startCheckoutDaemon(t)
	const callers = 6
	projects := make([]string, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true})
			if err != nil {
				t.Errorf("create workspace %d: %v", i, err)
				return
			}
			projects[i] = resp.Workspace.ProjectID
		})
	}
	wg.Wait()
	for i, id := range projects {
		if id == "" || id != projects[0] {
			t.Errorf("workspace %d belongs to project %q, the first one to %q", i, id, projects[0])
		}
	}
	if saved, ok, err := d.store.FindProjectByPath(repo); err != nil || !ok || saved.ID != projects[0] {
		t.Errorf("registered project %q (%v, %v), want %q", saved.ID, ok, err, projects[0])
	}
}
