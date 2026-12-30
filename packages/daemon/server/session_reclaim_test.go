//go:build !js

package server

import (
	"errors"
	"os/exec"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// failedIn is finishedIn for a session whose turn fails.
func failedIn(t *testing.T, d *Daemon, cwd string, change ...func(*protocol.CreateSessionRequest)) protocol.SessionSnapshot {
	t.Helper()
	a := finishedIn(t, d, cwd, append(change, func(r *protocol.CreateSessionRequest) { r.Prompt = "answer without the fast model" })...)
	if state := protocol.SessionHookState(a); state != protocol.HookStateFailed {
		t.Fatalf("the session is %s, want failed", state)
	}
	return a
}

// worktree makes a worktree without a commit of its own.
func (b *mergeBench) worktree(branch string) protocol.Workspace {
	b.t.Helper()
	resp, err := b.cl.CreateWorkspace(b.t.Context(), protocol.CreateWorkspaceRequest{Cwd: b.repo, Title: branch, CreateWorktree: true, BranchName: branch, BaseBranch: "main"})
	if err != nil {
		b.t.Fatal(err)
	}
	waitSetupDone(b.t, b.d, resp.Workspace.ID)
	return resp.Workspace
}

// Sessions that are done or failed go after a day without any setting, with what they left running and with their worktree. Work that is nowhere else keeps both.
func TestOverSessionsAreReclaimed(t *testing.T) {
	b := newMergeBench(t)
	d := b.d
	in := func(ws protocol.Workspace) func(*protocol.CreateSessionRequest) {
		return func(r *protocol.CreateSessionRequest) { r.WorkspaceID = ws.ID }
	}
	failed, done, dirty, shared := b.worktree("feat/failed"), b.worktree("feat/done"), b.worktree("feat/dirty"), b.worktree("feat/shared")
	inFailed, inDone := failedIn(t, d, failed.Cwd, in(failed)), finishedIn(t, d, done.Cwd, in(done), func(r *protocol.CreateSessionRequest) { r.Prompt = "leave something in the background" })
	if got, _ := d.sessions.Get(inDone.ID); len(got.BackgroundWork) == 0 {
		t.Fatal("the session left nothing running")
	}
	writeFile(t, dirty.Cwd, "app.txt", "not committed\n")
	inDirty := failedIn(t, d, dirty.Cwd, in(dirty))
	inShared := failedIn(t, d, shared.Cwd, in(shared))
	running, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: shared.Cwd, WorkspaceID: shared.ID, Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "hang forever"})
	if err != nil {
		t.Fatal(err)
	}
	var server *exec.Cmd
	ended := make(chan struct{})
	if runtime.GOOS == "linux" {
		server = exec.Command("sleep", "120")
		server.Dir, server.Env = failed.Cwd, append(server.Environ(), "KAJI_SESSION_ID="+inFailed.ID)
		if err := server.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = server.Process.Kill() })
		go func() { _ = server.Wait(); close(ended) }()
	}

	archivePass(t, d, 23*time.Hour)
	if n := len(d.sessions.List("", false)); n != 5 {
		t.Fatalf("%d sessions left within the first day, want 5", n)
	}
	archivePass(t, d, 25*time.Hour)
	for name, c := range map[string]struct {
		id string
		ws protocol.Workspace
	}{"failed": {inFailed.ID, failed}, "done": {inDone.ID, done}} {
		got, _ := d.sessions.Get(c.id)
		if !got.Archived || !got.Finish.AutoArchived || len(got.BackgroundWork) > 0 {
			t.Errorf("%s: archived = %v, %+v, background work %v", name, got.Archived, got.Finish, got.BackgroundWork)
		}
		if ws := b.now(c.ws.ID); !ws.Archived || isDir(ws.Cwd) {
			t.Errorf("%s: its worktree is still there, archived = %v", name, ws.Archived)
		}
	}
	if server != nil {
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Error("what the failed session left running still runs")
		}
	}
	if got, _ := d.sessions.Get(inDirty.ID); got.Archived || got.Finish.Kept == nil || got.Finish.Kept.Cause != protocol.KeepUncommitted || !isDir(dirty.Cwd) {
		t.Errorf("a failed session with changes: archived = %v, %+v", got.Archived, got.Finish)
	}
	if got, _ := d.sessions.Get(inShared.ID); !got.Archived || b.now(shared.ID).Archived || !isDir(shared.Cwd) {
		t.Errorf("beside a running session: archived = %v, workspace archived = %v", got.Archived, b.now(shared.ID).Archived)
	}
	if got, _ := d.sessions.Get(running.ID); got.Archived {
		t.Error("a running session was archived")
	}

	// Taking the workspace back brings its conversation along and starts the time anew.
	if _, err := d.restoreWorkspaceRecovery(t.Context(), failed.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.sessions.Get(inFailed.ID); got.Archived || !isDir(failed.Cwd) {
		t.Fatalf("after taking it back: archived = %v, folder = %v", got.Archived, isDir(failed.Cwd))
	}
	archivePass(t, d, 23*time.Hour)
	if got, _ := d.sessions.Get(inFailed.ID); got.Archived || !isDir(failed.Cwd) {
		t.Error("what was taken back went again at once")
	}
}

// Off keeps everything, and so does cleanup that is switched off for the project.
func TestReclaimCanBeSwitchedOff(t *testing.T) {
	b := newMergeBench(t)
	ws := b.worktree("feat/off")
	a := failedIn(t, b.d, ws.Cwd, func(r *protocol.CreateSessionRequest) { r.WorkspaceID = ws.ID })
	set := func(after string) {
		t.Helper()
		if _, err := b.d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.ArchiveFinishedAfter = after }); err != nil {
			t.Fatal(err)
		}
	}
	set("off")
	archivePass(t, b.d, 1000*time.Hour)
	if got, _ := b.d.sessions.Get(a.ID); got.Archived || !isDir(ws.Cwd) {
		t.Fatal("reclaimed although it is off")
	}
	set("")
	proj, ok, err := b.d.store.GetProject(ws.ProjectID)
	if err != nil || !ok {
		t.Fatal(errors.Join(err, errors.New("no project")))
	}
	proj.Cleanup = &protocol.ProjectWorkspaceCleanup{Mode: protocol.ProjectCleanupOff}
	if _, err := b.d.store.SaveProject(proj); err != nil {
		t.Fatal(err)
	}
	archivePass(t, b.d, 25*time.Hour)
	if got, _ := b.d.sessions.Get(a.ID); !got.Archived || !isDir(ws.Cwd) {
		t.Fatalf("with cleanup off for the project: archived = %v, folder = %v", got.Archived, isDir(ws.Cwd))
	}
	if ids := b.now(ws.ID).ArchivedSessionIDs; slices.Contains(ids, a.ID) {
		t.Error("the workspace was archived")
	}
}
