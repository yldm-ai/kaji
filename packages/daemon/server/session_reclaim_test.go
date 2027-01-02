//go:build !js

package server

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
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

// Failed sessions are reclaimed after two hours (snapshotting any uncommitted work before removing the worktree), while done sessions stay for a day and are kept when they have uncommitted changes.
func TestOverSessionsAreReclaimed(t *testing.T) {
	b := newMergeBench(t)
	d := b.d
	in := func(ws protocol.Workspace) func(*protocol.CreateSessionRequest) {
		return func(r *protocol.CreateSessionRequest) { r.WorkspaceID = ws.ID }
	}
	failed, done, dirtyFailed, dirtyDone, shared := b.worktree("feat/failed"), b.worktree("feat/done"), b.worktree("feat/dirty-failed"), b.worktree("feat/dirty-done"), b.worktree("feat/shared")
	inFailed, inDone := failedIn(t, d, failed.Cwd, in(failed)), finishedIn(t, d, done.Cwd, in(done), func(r *protocol.CreateSessionRequest) { r.Prompt = "leave something in the background" })
	if got, _ := d.sessions.Get(inDone.ID); len(got.BackgroundWork) == 0 {
		t.Fatal("the session left nothing running")
	}
	writeFile(t, dirtyFailed.Cwd, "app.txt", "failed uncommitted\n")
	inDirtyFailed := failedIn(t, d, dirtyFailed.Cwd, in(dirtyFailed))
	writeFile(t, dirtyDone.Cwd, "app.txt", "done uncommitted\n")
	inDirtyDone := finishedIn(t, d, dirtyDone.Cwd, in(dirtyDone))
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

	archivePass(t, d, time.Hour)
	if n := len(d.sessions.List("", false)); n != 6 {
		t.Fatalf("%d sessions left within the first hour, want 6", n)
	}
	// After 3 hours: failed sessions (clean and dirty) are reclaimed, while done sessions still wait for 24h.
	archivePass(t, d, 3*time.Hour)
	for name, c := range map[string]struct {
		id string
		ws protocol.Workspace
	}{"failed": {inFailed.ID, failed}, "dirty failed": {inDirtyFailed.ID, dirtyFailed}} {
		got, _ := d.sessions.Get(c.id)
		if !got.Archived || !got.Finish.AutoArchived || len(got.BackgroundWork) > 0 {
			t.Errorf("%s: archived = %v, %+v, background work %v", name, got.Archived, got.Finish, got.BackgroundWork)
		}
		if ws := b.now(c.ws.ID); !ws.Archived || isDir(ws.Cwd) {
			t.Errorf("%s: its worktree is still there, archived = %v", name, ws.Archived)
		}
	}
	if got := gitCmd(t, b.repo, "show", reclaimedSnapshotRef(dirtyFailed.ID)+":app.txt"); got != "failed uncommitted\n" {
		t.Errorf("reclaimed failed snapshot app.txt = %q, want %q", got, "failed uncommitted\n")
	}
	if server != nil {
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Error("what the failed session left running still runs")
		}
	}
	if got, _ := d.sessions.Get(inShared.ID); !got.Archived || b.now(shared.ID).Archived || !isDir(shared.Cwd) {
		t.Errorf("beside a running session: archived = %v, workspace archived = %v", got.Archived, b.now(shared.ID).Archived)
	}
	if got, _ := d.sessions.Get(inDone.ID); got.Archived {
		t.Error("done session was archived before 24h")
	}
	if got, _ := d.sessions.Get(running.ID); got.Archived {
		t.Error("a running session was archived")
	}

	// After 25 hours: clean done session is reclaimed, dirty done session stays kept for uncommitted changes.
	archivePass(t, d, 25*time.Hour)
	if got, _ := d.sessions.Get(inDone.ID); !got.Archived || !got.Finish.AutoArchived || len(got.BackgroundWork) > 0 {
		t.Errorf("done: archived = %v, %+v, background work %v", got.Archived, got.Finish, got.BackgroundWork)
	}
	if ws := b.now(done.ID); !ws.Archived || isDir(ws.Cwd) {
		t.Errorf("done: its worktree is still there, archived = %v", ws.Archived)
	}
	if got, _ := d.sessions.Get(inDirtyDone.ID); got.Archived || got.Finish.Kept == nil || got.Finish.Kept.Cause != protocol.KeepUncommitted || !isDir(dirtyDone.Cwd) {
		t.Errorf("a done session with changes: archived = %v, %+v", got.Archived, got.Finish)
	}

	// Taking the workspace back brings its conversation along and starts the time anew.
	if _, err := d.restoreWorkspaceRecovery(t.Context(), failed.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.sessions.Get(inFailed.ID); got.Archived || !isDir(failed.Cwd) {
		t.Fatalf("after taking it back: archived = %v, folder = %v", got.Archived, isDir(failed.Cwd))
	}
	archivePass(t, d, time.Hour)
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
	left := func(branch string, dirty, done bool) (protocol.Workspace, protocol.SessionSnapshot, <-chan struct{}) {
		t.Helper()
		ws := b.worktree(branch)
		if dirty {
			writeFile(t, ws.Cwd, "app.txt", "not committed\n")
		}
		var a protocol.SessionSnapshot
		if done {
			a = finishedIn(t, d, ws.Cwd, func(r *protocol.CreateSessionRequest) { r.WorkspaceID = ws.ID })
		} else {
			a = failedIn(t, d, ws.Cwd, func(r *protocol.CreateSessionRequest) { r.WorkspaceID = ws.ID })
		}
		return ws, a, leaveRunning(t, ws.Cwd, a)
	}
	snoozed, inSnoozed, snoozedEnd := left("feat/snoozed", false, false)
	dirty, inDirty, dirtyEnd := left("feat/dirty", true, true)
	shared, _, sharedEnd := left("feat/shared", true, false)
	beside, _, besideEnd := left("feat/beside", true, false)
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

func TestFailedSessionReclaimSnapshotsWorktreeAndPreservesBranch(t *testing.T) {
	b := newMergeBench(t)
	d := b.d
	writeFile(t, b.repo, ".gitignore", ".env\nignored_gen.txt\n")
	gitCmd(t, b.repo, "add", ".gitignore")
	gitCmd(t, b.repo, "commit", "-m", "ignore generated and env files")

	// 1. Dispatched failed session with unpushed commit, uncommitted edit, untracked file, and gitignored file.
	dispatched := b.worktree("feat/failed-dispatched")
	writeFile(t, dispatched.Cwd, "committed.txt", "unpushed commit\n")
	gitCmd(t, dispatched.Cwd, "add", "committed.txt")
	gitCmd(t, dispatched.Cwd, "commit", "-m", "wip commit")
	writeFile(t, dispatched.Cwd, "app.txt", "dirty tracked edit\n")
	writeFile(t, dispatched.Cwd, "untracked.txt", "new untracked file\n")
	writeFile(t, dispatched.Cwd, "ignored_gen.txt", "generated artifact\n")
	inDispatched := failedIn(t, d, dispatched.Cwd, func(r *protocol.CreateSessionRequest) {
		r.WorkspaceID = dispatched.ID
		r.Config.Labels = map[string]string{protocol.LabelDispatchedBy: "cli||macstudio.local"}
	})

	// 2. Interactive failed session with risky gitignored .env file: session archives, worktree stays.
	interactive := b.worktree("feat/failed-interactive")
	writeFile(t, interactive.Cwd, ".env", "SECRET=1\n")
	inInteractive := failedIn(t, d, interactive.Cwd, func(r *protocol.CreateSessionRequest) {
		r.WorkspaceID = interactive.ID
	})

	// 3. Failed session with an open PR stays unarchived and keeps its worktree.
	openPR := b.worktree("feat/failed-open-pr")
	inOpenPR := failedIn(t, d, openPR.Cwd, func(r *protocol.CreateSessionRequest) {
		r.WorkspaceID = openPR.ID
	})
	linkPR(t, d, inOpenPR.ID, "https://github.com/o/r/pull/42", "open", "")
	if _, _, err := d.store.UpdateWorkspace(openPR.ID, func(w *protocol.Workspace) bool {
		w.CheckoutStatus = &protocol.CheckoutStatus{
			Cwd:       w.Cwd,
			IsGitRepo: true,
			PullRequest: &protocol.PullRequestInfo{
				Number: 42,
				State:  "open",
				URL:    "https://github.com/o/r/pull/42",
			},
		}
		return true
	}); err != nil {
		t.Fatal(err)
	}

	// 4. Failed session with a dirty nested repository: session archives, worktree stays (KeepNestedRepository).
	nested := b.worktree("feat/failed-nested")
	nestedDir := filepath.Join(nested.Cwd, "nested-repo")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, nestedDir, "init", "-b", "main")
	writeFile(t, nestedDir, "local.txt", "nested unsaved\n")
	inNested := failedIn(t, d, nested.Cwd, func(r *protocol.CreateSessionRequest) {
		r.WorkspaceID = nested.ID
	})

	// 5. Failed session with stale Progress.Needs is still over and reclaimed.
	withNeeds := b.worktree("feat/failed-needs")
	inNeeds := failedIn(t, d, withNeeds.Cwd, func(r *protocol.CreateSessionRequest) {
		r.WorkspaceID = withNeeds.ID
	})
	if _, err := d.sessions.ReportProgress(protocol.SessionProgressReport{
		SessionID: inNeeds.ID,
		Needs:     []protocol.SessionNeed{{Kind: protocol.NeedDecision, Text: "Stale ask"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Count live failed sessions before reclaim.
	countFailed := func() int {
		n := 0
		for _, a := range d.sessions.List("", false) {
			if protocol.SessionHookState(a) == protocol.HookStateFailed {
				n++
			}
		}
		return n
	}
	if got := countFailed(); got != 5 {
		t.Fatalf("failed count before reclaim = %d, want 5", got)
	}

	archivePass(t, d, 3*time.Hour)

	// Dispatched failed session and its worktree are gone; snapshot ref and unmerged branch stay in main repo.
	if got, _ := d.sessions.Get(inDispatched.ID); !got.Archived || !got.Finish.AutoArchived {
		t.Errorf("dispatched failed session: archived=%v finish=%+v", got.Archived, got.Finish)
	}
	if ws := b.now(dispatched.ID); !ws.Archived || isDir(ws.Cwd) {
		t.Errorf("dispatched failed worktree still exists: archived=%v dir=%v", ws.Archived, isDir(ws.Cwd))
	}
	ref := reclaimedSnapshotRef(dispatched.ID)
	if got := gitCmd(t, b.repo, "show", ref+":app.txt"); got != "dirty tracked edit\n" {
		t.Errorf("snapshot app.txt = %q, want %q", got, "dirty tracked edit\n")
	}
	if got := gitCmd(t, b.repo, "show", ref+":untracked.txt"); got != "new untracked file\n" {
		t.Errorf("snapshot untracked.txt = %q, want %q", got, "new untracked file\n")
	}
	if got := gitCmd(t, b.repo, "rev-parse", "--verify", "refs/heads/feat/failed-dispatched"); strings.TrimSpace(got) == "" {
		t.Error("unmerged branch feat/failed-dispatched was deleted")
	}

	// Interactive failed session is archived (leaves Failed), worktree stays because of .env.
	if got, _ := d.sessions.Get(inInteractive.ID); !got.Archived {
		t.Errorf("interactive failed session should archive: %+v", got.Finish)
	}
	if ws := b.now(interactive.ID); ws.Archived || !isDir(ws.Cwd) {
		t.Errorf("interactive worktree with .env should stay: archived=%v dir=%v", ws.Archived, isDir(ws.Cwd))
	}

	// Open PR keeps both failed session and worktree.
	if got, _ := d.sessions.Get(inOpenPR.ID); got.Archived || got.Finish == nil || got.Finish.Kept == nil || got.Finish.Kept.Cause != protocol.KeepOpenPR || got.Finish.Kept.PullRequest != 42 {
		t.Errorf("failed session with open PR: archived=%v finish=%+v", got.Archived, got.Finish)
	}
	if ws := b.now(openPR.ID); ws.Archived || !isDir(ws.Cwd) {
		t.Errorf("worktree with open PR should stay: archived=%v dir=%v", ws.Archived, isDir(ws.Cwd))
	}

	// Nested repo: session archives, worktree stays.
	if got, _ := d.sessions.Get(inNested.ID); !got.Archived {
		t.Errorf("failed session with nested repo should archive: %+v", got.Finish)
	}
	if ws := b.now(nested.ID); ws.Archived || !isDir(ws.Cwd) {
		t.Errorf("worktree with dirty nested repo should stay: archived=%v dir=%v", ws.Archived, isDir(ws.Cwd))
	}

	// Failed session with stale Progress.Needs is reclaimed along with its worktree.
	if got, _ := d.sessions.Get(inNeeds.ID); !got.Archived || isDir(withNeeds.Cwd) {
		t.Errorf("failed session with stale needs: archived=%v dir=%v", got.Archived, isDir(withNeeds.Cwd))
	}

	// Live failed count dropped from 5 to 1 (only the open PR one remains).
	if got := countFailed(); got != 1 {
		t.Fatalf("failed count after reclaim = %d, want 1", got)
	}
}

// A failed session that is taken back has its uncommitted work again, and a snapshot that does not fit any more is not lost to the next one.
func TestReclaimedWorkComesBack(t *testing.T) {
	b := newMergeBench(t)
	d := b.d
	ws := b.worktree("feat/comes-back")
	writeFile(t, ws.Cwd, "gone.txt", "committed\n")
	gitCmd(t, ws.Cwd, "add", "gone.txt")
	gitCmd(t, ws.Cwd, "commit", "-m", "work")
	reclaim := func(edit string) {
		t.Helper()
		writeFile(t, ws.Cwd, "app.txt", edit)
		failedIn(t, d, ws.Cwd, func(r *protocol.CreateSessionRequest) { r.WorkspaceID = ws.ID })
		archivePass(t, d, 3*time.Hour)
		if isDir(ws.Cwd) {
			t.Fatal("the worktree is still there")
		}
	}
	restore := func() {
		t.Helper()
		if _, err := d.restoreWorkspaceRecovery(t.Context(), ws.ID); err != nil {
			t.Fatal(err)
		}
	}
	pinned := func() string {
		return strings.TrimSpace(gitCmd(t, b.repo, "for-each-ref", "--format=%(refname)", "refs/kaji/reclaimed"))
	}

	writeFile(t, ws.Cwd, "new.txt", "untracked\n")
	if err := os.Remove(filepath.Join(ws.Cwd, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	reclaim("first\n")
	restore()
	if got := gitCmd(t, ws.Cwd, "status", "--porcelain"); got != " M app.txt\n D gone.txt\n?? new.txt\n" {
		t.Fatalf("after taking it back git says:\n%s", got)
	}
	if got := gitCmd(t, ws.Cwd, "diff", "app.txt"); !strings.Contains(got, "+first") {
		t.Fatalf("the edit is not back:\n%s", got)
	}
	if got := pinned(); got != "" {
		t.Fatalf("work that is back is still pinned: %s", got)
	}

	// The branch moves while the worktree is away: the old files would undo the new commit.
	reclaim("second\n")
	first := strings.TrimSpace(gitCmd(t, b.repo, "rev-parse", reclaimedSnapshotRef(ws.ID)))
	gitCmd(t, b.repo, "update-ref", "refs/heads/feat/comes-back", "refs/heads/main")
	restore()
	if got := gitCmd(t, ws.Cwd, "status", "--porcelain"); got != "" {
		t.Fatalf("files of another commit were put back:\n%s", got)
	}
	reclaim("third\n")
	kept := reclaimedSnapshotRef(ws.ID) + "-" + first[:12]
	if got := gitCmd(t, b.repo, "show", kept+":app.txt"); got != "second\n" {
		t.Errorf("the earlier snapshot has %q", got)
	}
	if got := gitCmd(t, b.repo, "show", reclaimedSnapshotRef(ws.ID)+":app.txt"); got != "third\n" {
		t.Errorf("the newest snapshot has %q", got)
	}
}

// Undoing the archiving of a reclaimed session, or writing to it, brings its worktree back first, so that the agent does not work in a folder that is gone.
func TestAReclaimedSessionComesBackWithItsWorktree(t *testing.T) {
	b := newMergeBench(t)
	d := b.d
	for name, back := range map[string]func(id string) error{
		"undo": func(id string) error { _, err := b.cl.ArchiveSession(t.Context(), id, false); return err },
		"message": func(id string) error {
			_, err := b.cl.SendMessage(t.Context(), protocol.SendSessionMessageRequest{SessionID: id, Text: "go on"})
			return err
		},
	} {
		ws := b.worktree("feat/" + name)
		writeFile(t, ws.Cwd, "app.txt", name+"\n")
		a := failedIn(t, d, ws.Cwd, func(r *protocol.CreateSessionRequest) { r.WorkspaceID = ws.ID })
		archivePass(t, d, 3*time.Hour)
		if isDir(ws.Cwd) {
			t.Fatalf("%s: the worktree is still there", name)
		}
		if err := back(a.ID); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, _ := d.sessions.Get(a.ID); got.Archived || b.now(ws.ID).Archived {
			t.Errorf("%s: session archived = %v, workspace archived = %v", name, got.Archived, b.now(ws.ID).Archived)
		}
		if got, err := os.ReadFile(filepath.Join(ws.Cwd, "app.txt")); err != nil || string(got) != name+"\n" {
			t.Errorf("%s: the edit reads %q, %v", name, got, err)
		}
	}
}

func TestArchiveFailedAfterOffAndSignInRecheck(t *testing.T) {
	b := newMergeBench(t)
	d := b.d
	wsOff := b.worktree("feat/failed-off")
	a := failedIn(t, d, wsOff.Cwd, func(r *protocol.CreateSessionRequest) { r.WorkspaceID = wsOff.ID })
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.ArchiveFailedAfter = "off" }); err != nil {
		t.Fatal(err)
	}
	archivePass(t, d, 48*time.Hour)
	if got, _ := d.sessions.Get(a.ID); got.Archived || !isDir(wsOff.Cwd) {
		t.Fatalf("archive_failed_after=off still archived failed session: archived=%v dir=%v", got.Archived, isDir(wsOff.Cwd))
	}

	// Sign-in error waits while automatic rechecks remain, then archives once rechecks are exhausted.
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-6 * time.Hour)
	seedSignIn := func(id string, rechecks int) {
		t.Helper()
		snap := protocol.SessionSnapshot{
			ID:           id,
			Title:        id,
			Cwd:          t.TempDir(),
			Status:       protocol.SessionStatusError,
			LastSequence: 2,
			LastError:    "authentication failed: please sign in again (401 unauthorized)",
			CreatedAt:    old,
			UpdatedAt:    old,
			Finish:       &protocol.SessionFinish{At: old},
		}
		if rechecks > 0 {
			snap.Progress = &protocol.SessionProgress{Recheck: &protocol.SessionRecheck{Times: rechecks, At: old}}
		}
		if _, err := st.SaveFinishedSession(snap); err != nil {
			t.Fatal(err)
		}
	}
	seedSignIn("se-signin-pending", 1)
	seedSignIn("se-signin-exhausted", protocol.MaxSessionRechecks)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	d2 := startMockDaemon(t, home, "127.0.0.1:0")
	waitFor(t, 15*time.Second, "exhausted sign-in failure to auto-archive on startup", func() bool {
		got, ok := d2.sessions.Get("se-signin-exhausted")
		return ok && got.Archived && got.Finish != nil && got.Finish.AutoArchived
	})
	if got, _ := d2.sessions.Get("se-signin-pending"); got.Archived {
		t.Errorf("sign-in failure with rechecks remaining should wait, got archived: %+v", got.Finish)
	}
}

func TestStartupBackfillsAndReclaimsZeroSequenceFailedSession(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-6 * time.Hour)
	if _, err := st.SaveFinishedSession(protocol.SessionSnapshot{
		ID:        "se-zero-failed",
		Title:     "failed before first message",
		Cwd:       t.TempDir(),
		Status:    protocol.SessionStatusError,
		LastError: "provider failed to start",
		CreatedAt: old,
		UpdatedAt: old,
		Finish:    &protocol.SessionFinish{At: old},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	d := startMockDaemon(t, home, "127.0.0.1:0")
	// Startup archive pass should reclaim the overdue zero-sequence failed session automatically.
	waitFor(t, 15*time.Second, "startup to reclaim zero-sequence failed session", func() bool {
		got, ok := d.sessions.Get("se-zero-failed")
		return ok && got.Archived && got.Finish != nil && got.Finish.AutoArchived
	})
}

func TestSessionlessFailedTasksAutoArchive(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	now := time.Now().UTC()
	old := now.Add(-6 * time.Hour)
	recent := now.Add(-30 * time.Minute)
	for _, r := range []protocol.TaskRecord{
		{ID: "tk-dispatch-old", Title: "old failed dispatch", Status: protocol.TaskFailed, Outcome: protocol.TaskFailed, Failure: "no host had capacity", CreatedAt: old, UpdatedAt: old, FinishedAt: &old},
		{ID: "tk-dispatch-recent", Title: "recent failed dispatch", Status: protocol.TaskFailed, Outcome: protocol.TaskFailed, Failure: "host offline", CreatedAt: recent, UpdatedAt: recent, FinishedAt: &recent},
	} {
		if err := d.tasks.save(r); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.ArchiveFailedAfter = "off" }); err != nil {
		t.Fatal(err)
	}
	archivePass(t, d, 0)
	if r := ledgerTask(t, d, "tk-dispatch-old"); r.Status != protocol.TaskFailed {
		t.Fatalf("with archive_failed_after=off, old task became %+v", r)
	}

	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.ArchiveFailedAfter = "2h" }); err != nil {
		t.Fatal(err)
	}
	archivePass(t, d, 0)
	if r := ledgerTask(t, d, "tk-dispatch-old"); r.Status != protocol.TaskArchived || r.Outcome != protocol.TaskFailed || r.Failure != "no host had capacity" {
		t.Errorf("old sessionless failed task = %+v", r)
	}
	if r := ledgerTask(t, d, "tk-dispatch-recent"); r.Status != protocol.TaskFailed {
		t.Errorf("recent sessionless failed task archived early: %+v", r)
	}

	archivePass(t, d, 3*time.Hour)
	if r := ledgerTask(t, d, "tk-dispatch-recent"); r.Status != protocol.TaskArchived || r.Outcome != protocol.TaskFailed || r.Failure != "host offline" {
		t.Errorf("recent sessionless failed task after 3h = %+v", r)
	}
}

func TestDeadlockedSignInAndEphemeralBotFailedSessionsReclaim(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-6 * time.Hour)
	archivedWS, err := st.SaveWorkspace(protocol.Workspace{
		ID:       "ws-archived-signin",
		Cwd:      t.TempDir(),
		Archived: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	seed := func(snap protocol.SessionSnapshot) {
		t.Helper()
		snap.Status = protocol.SessionStatusError
		snap.LastSequence = 2
		snap.CreatedAt = old
		snap.UpdatedAt = old
		snap.Finish = &protocol.SessionFinish{At: old}
		if _, err := st.SaveFinishedSession(snap); err != nil {
			t.Fatal(err)
		}
	}
	// Sign-in failure in an archived workspace cannot be rechecked by recheckWaits and must not deadlock.
	seed(protocol.SessionSnapshot{
		ID:          "se-signin-archived-ws",
		Title:       "signin in archived workspace",
		WorkspaceID: archivedWS.ID,
		Cwd:         archivedWS.Cwd,
		LastError:   "authentication failed: please sign in again (401 unauthorized)",
	})
	// Sign-in failure held by a session limit fails ReadyForChecks and must not deadlock.
	seed(protocol.SessionSnapshot{
		ID:        "se-signin-limit-held",
		Title:     "signin held by limit",
		Cwd:       t.TempDir(),
		LastError: "authentication failed: please sign in again (401 unauthorized)",
		Limits: &protocol.SessionLimits{
			Stop: &protocol.TurnLimit{Kind: protocol.LimitCostCap, Limit: 1, Used: 2},
		},
	})
	// One-shot bot worker and look-around sessions archive once failed and past archive_failed_after.
	seed(protocol.SessionSnapshot{
		ID:        "se-bot-worker-failed",
		Title:     "failed bot worker",
		Cwd:       t.TempDir(),
		LastError: "worker crashed",
		Labels:    map[string]string{"kaji.bot_id": "bot-1", "kaji.bot_role": "worker"},
	})
	seed(protocol.SessionSnapshot{
		ID:        "se-bot-lookaround-failed",
		Title:     "failed bot look_around",
		Cwd:       t.TempDir(),
		LastError: "scan timed out",
		Labels:    map[string]string{"kaji.bot_id": "bot-1", "kaji.bot_role": "look_around"},
	})
	// Standing bot home session stays protected even if its last turn failed.
	seed(protocol.SessionSnapshot{
		ID:        "se-bot-home-failed",
		Title:     "failed bot home",
		Cwd:       t.TempDir(),
		LastError: "transient outage",
		Labels:    map[string]string{"kaji.bot_id": "bot-1", "kaji.bot_role": "home"},
	})
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	d := startMockDaemon(t, home, "127.0.0.1:0")
	for _, id := range []string{"se-signin-archived-ws", "se-signin-limit-held", "se-bot-worker-failed", "se-bot-lookaround-failed"} {
		waitFor(t, 15*time.Second, id+" to auto-archive on startup", func() bool {
			got, ok := d.sessions.Get(id)
			return ok && got.Archived && got.Finish != nil && got.Finish.AutoArchived
		})
	}
	if got, _ := d.sessions.Get("se-bot-home-failed"); got.Archived {
		t.Errorf("standing bot home session was archived: %+v", got.Finish)
	}
}

func TestFailedSessionWithClosedOrMergedWatchedPRReclaims(t *testing.T) {
	b := newMergeBench(t)
	d := b.d
	bin := t.TempDir()
	gh := `#!/bin/sh
state=CLOSED
case " $* " in *" number=101 "*) state=OPEN ;; esac
case "$1 $2" in
"api graphql") printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"repository":{"pullRequest":{"state":"'$state'","headRefOid":"abc","reviewDecision":null,"statusCheckRollup":null,"comments":{"nodes":[]},"reviews":{"nodes":[]},"reviewThreads":{"nodes":[]}}}}}\n' ;;
*) echo "unsupported: $*" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	setup := func(branch, prURL, refState string) (protocol.Workspace, protocol.SessionSnapshot) {
		ws := b.worktree(branch)
		a := failedIn(t, d, ws.Cwd, func(r *protocol.CreateSessionRequest) { r.WorkspaceID = ws.ID })
		if _, err := d.sessions.ReportProgress(protocol.SessionProgressReport{
			SessionID: a.ID,
			Phase:     protocol.PhaseBlocked,
			Activity:  "failed mid-run",
		}); err != nil {
			t.Fatal(err)
		}
		linkPR(t, d, a.ID, prURL, refState, "")
		if _, _, err := d.store.UpdateWorkspace(ws.ID, func(w *protocol.Workspace) bool {
			w.CheckoutStatus = &protocol.CheckoutStatus{
				Cwd:       w.Cwd,
				IsGitRepo: true,
				PullRequest: &protocol.PullRequestInfo{
					Number: 99,
					State:  "open", // stale checkout status
					URL:    prURL,
				},
			}
			return true
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := d.cr.watches.Subscribe(t.Context(), a.ID, prURL); err != nil {
			t.Fatal(err)
		}
		return ws, a
	}

	_, closedSession := setup("feat/failed-closed-pr", "https://github.com/o/r/pull/99", "closed")
	_, mergedSession := setup("feat/failed-merged-pr", "https://github.com/o/r/pull/100", "merged")
	_, openSession := setup("feat/failed-still-open", "https://github.com/o/r/pull/101", "open")

	archivePass(t, d, 3*time.Hour)
	for name, id := range map[string]string{"closed PR": closedSession.ID, "merged PR": mergedSession.ID} {
		if got, _ := d.sessions.Get(id); !got.Archived || !got.Finish.AutoArchived {
			t.Errorf("failed session with %s was not archived: archived=%v finish=%+v", name, got.Archived, got.Finish)
		}
	}
	if got, _ := d.sessions.Get(openSession.ID); got.Archived || got.Finish == nil || got.Finish.Kept == nil || got.Finish.Kept.Cause != protocol.KeepOpenPR {
		t.Errorf("failed session with actually open PR should stay: archived=%v finish=%+v", got.Archived, got.Finish)
	}
}
