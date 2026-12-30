//go:build !js

package server

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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

// leaveRunning starts a program in a worktree as session a would have left it there. The channel is closed when it has ended.
func leaveRunning(t *testing.T, cwd string, a protocol.SessionSnapshot) <-chan struct{} {
	t.Helper()
	// The test program itself, as macOS hides the environment of those that come with the system.
	program := exec.Command(os.Args[0], "-test.run=^TestALeftProgram$")
	program.Dir, program.Env = cwd, append(program.Environ(), "KAJI_TEST_LEFT_PROGRAM=1", "KAJI_SESSION_ID="+a.ID)
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _ = program.Wait(); close(ended) }()
	t.Cleanup(func() { _ = program.Process.Kill(); <-ended })
	return ended
}

// TestALeftProgram is the program that leaveRunning starts.
func TestALeftProgram(t *testing.T) {
	if os.Getenv("KAJI_TEST_LEFT_PROGRAM") == "" {
		t.Skip("only runs as a program of other tests")
	}
	time.Sleep(5 * time.Minute)
}

// What sessions left running ends when their worktree can go, and when only their work keeps it: nobody may ever come back for that. It goes on in a worktree that the user snoozed or that another workspace shares.
func TestLeftProgramsEndUnlessTheWorktreeIsWanted(t *testing.T) {
	b := newMergeBench(t)
	d := b.d
	left := func(branch string, dirty bool) (protocol.Workspace, protocol.SessionSnapshot, <-chan struct{}) {
		t.Helper()
		ws := b.worktree(branch)
		if dirty {
			writeFile(t, ws.Cwd, "app.txt", "not committed\n")
		}
		a := failedIn(t, d, ws.Cwd, func(r *protocol.CreateSessionRequest) { r.WorkspaceID = ws.ID })
		return ws, a, leaveRunning(t, ws.Cwd, a)
	}
	snoozed, inSnoozed, snoozedEnd := left("feat/snoozed", false)
	dirty, inDirty, dirtyEnd := left("feat/dirty", true)
	shared, _, sharedEnd := left("feat/shared", true)
	beside, _, besideEnd := left("feat/beside", true)
	if ok, err := d.sessions.ArchiveFinished(inSnoozed.ID, inSnoozed.Finish.At, 0); err != nil || !ok {
		t.Fatalf("archived = %v, %v", ok, err)
	}
	snooze := func(req protocol.WorkspaceSnoozeRequest) {
		t.Helper()
		req.WorkspaceID = snoozed.ID
		if _, err := b.cl.SetWorkspaceSnooze(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	snooze(protocol.WorkspaceSnoozeRequest{Indefinite: true})
	sub := filepath.Join(shared.Cwd, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := b.cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: sub, Title: "in a folder of it"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: beside.Cwd, WorkspaceID: beside.ID, Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "hang forever"}); err != nil {
		t.Fatal(err)
	}

	ends := func(name string, ended <-chan struct{}) {
		t.Helper()
		select {
		case <-ended:
		case <-time.After(10 * time.Second):
			t.Errorf("%s: the program still runs", name)
		}
	}
	archivePass(t, d, 25*time.Hour)
	ends("kept for uncommitted changes", dirtyEnd)
	if got, _ := d.sessions.Get(inDirty.ID); got.Archived || got.Finish.Kept == nil || got.Finish.Kept.Cause != protocol.KeepUncommitted || b.now(dirty.ID).Archived || !isDir(dirty.Cwd) {
		t.Errorf("a failed session with changes: archived = %v, %+v, folder = %v", got.Archived, got.Finish, isDir(dirty.Cwd))
	}
	time.Sleep(time.Second)
	for name, c := range map[string]struct {
		ws    protocol.Workspace
		ended <-chan struct{}
	}{"snoozed": {snoozed, snoozedEnd}, "shared with another workspace": {shared, sharedEnd}, "beside a running session": {beside, besideEnd}} {
		select {
		case <-c.ended:
			t.Errorf("%s: the program ended", name)
		default:
		}
		if b.now(c.ws.ID).Archived || !isDir(c.ws.Cwd) {
			t.Errorf("%s: the worktree is gone", name)
		}
	}

	snooze(protocol.WorkspaceSnoozeRequest{Clear: true})
	archivePass(t, d, 25*time.Hour)
	ends("woken", snoozedEnd)
	if !b.now(snoozed.ID).Archived || isDir(snoozed.Cwd) {
		t.Error("woken: the worktree is still there")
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
