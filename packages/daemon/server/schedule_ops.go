//go:build !js

package server

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// scheduleWorkspaceOps creates and archives the per-run workspaces of isolated schedules (Paseo's schedule run workspaces), and finds the workspace of a folder for the others.
type scheduleWorkspaceOps struct {
	d *Daemon
	// folders is held while a folder gets its workspace, so that two runs which start together do not make two.
	folders sync.Mutex
}

func (o *scheduleWorkspaceOps) CreateRunWorkspace(ctx context.Context, sc protocol.Schedule) (protocol.Workspace, error) {
	if sc.Cwd == "" {
		return protocol.Workspace{}, errors.New("isolated schedules require a working directory")
	}
	worktree := sc.Isolation == protocol.ScheduleIsolationWorktree
	if worktree && !o.d.git.IsGitRepo(ctx, sc.Cwd) {
		return protocol.Workspace{}, fmt.Errorf("worktree isolation requires a git repository: %s", sc.Cwd)
	}
	title := sc.Name
	if title == "" {
		title = sc.ID
	}
	resp, err := o.d.createWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            sc.Cwd,
		Title:          fmt.Sprintf("%s %s", title, time.Now().Format("2006-01-02 15:04")),
		CreateWorktree: worktree,
	})
	if err != nil {
		return protocol.Workspace{}, err
	}
	return resp.Workspace, nil
}

// FolderWorkspace returns the active workspace rooted at dir, and registers one when the folder never had any. One that was archived is not brought back: a run then goes on without a workspace.
func (o *scheduleWorkspaceOps) FolderWorkspace(ctx context.Context, dir string) (string, error) {
	o.folders.Lock()
	defer o.folders.Unlock()
	list, err := o.d.store.ListWorkspaces(true)
	if err != nil {
		return "", err
	}
	root, archived := realPath(dir), false
	for i := range list {
		if realPath(list[i].Cwd) != root {
			continue
		}
		if !list[i].Archived {
			return list[i].ID, nil
		}
		archived = true
	}
	if archived {
		return "", nil
	}
	resp, err := o.d.createWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir})
	return resp.Workspace.ID, err
}

// ArchiveWorkspace archives a finished run workspace and stops what still runs in it, which nobody would see any more; worktrees stay on disk so the run's commits are not lost.
func (o *scheduleWorkspaceOps) ArchiveWorkspace(_ context.Context, workspaceID string) error {
	ws, ok, err := o.d.store.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("workspace %q not found", workspaceID)
	}
	_, err = o.d.archiveWorkspace(ws, false, false)
	return err
}

// ProcessEnv is the workspace environment a schedule's pre-run gate runs with, the same one terminals and scripts get.
func (o *scheduleWorkspaceOps) ProcessEnv(workspaceID, cwd string) map[string]string {
	return o.d.workspaceProcessEnv(workspaceID, cwd)
}

// RedactOutput masks the workspace's secrets in a pre-run gate's output.
func (o *scheduleWorkspaceOps) RedactOutput(workspaceID, text string, cut bool) string {
	return maskOutput(o.d.secretRedactor(workspaceID))(text, cut)
}
