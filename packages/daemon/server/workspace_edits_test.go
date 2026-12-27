//go:build !js && !windows

package server

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// heldGit puts a git in front of the real one that waits at the command it is told to hold.
type heldGit struct {
	t   *testing.T
	dir string
}

func newHeldGit(t *testing.T) heldGit {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nhold=$(cat '" + dir + "/hold' 2>/dev/null)\nif [ -n \"$hold\" ]; then\n  case \" $* \" in *\" $hold \"*)\n    : > '" + dir + "/held'\n    while [ -e '" + dir + "/hold' ]; do sleep 0.02; done;;\n  esac\nfi\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return heldGit{t, dir}
}

// during runs op and calls meanwhile while op waits at the git command that contains args.
func (g heldGit) during(args string, op, meanwhile func()) {
	g.t.Helper()
	hold := filepath.Join(g.dir, "hold")
	if err := os.WriteFile(hold, []byte(args), 0o644); err != nil {
		g.t.Fatal(err)
	}
	g.t.Cleanup(func() { _ = os.Remove(hold) })
	done := make(chan struct{})
	go func() { defer close(done); op() }()
	waitFor(g.t, 15*time.Second, "git "+args, func() bool {
		_, err := os.Stat(filepath.Join(g.dir, "held"))
		return err == nil
	})
	meanwhile()
	if err := os.Remove(hold); err != nil {
		g.t.Fatal(err)
	}
	<-done
}

func editsFixture(t *testing.T) (heldGit, *Daemon, protocol.Workspace) {
	t.Helper()
	git := newHeldGit(t)
	repo := seedCheckoutRepo(t)
	d, _, ctx := startCheckoutDaemon(t)
	created, err := d.createWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true, BranchName: "feat/cart", Title: "Cart"})
	if err != nil {
		t.Fatal(err)
	}
	return git, d, created.Workspace
}

func editTitle(t *testing.T, d *Daemon, id string) {
	t.Helper()
	if _, ok, err := d.store.UpdateWorkspace(id, func(ws *protocol.Workspace) bool {
		ws.Title, ws.LabelIDs = "Checkout", []string{"urgent"}
		return true
	}); err != nil || !ok {
		t.Fatalf("edit: %v, %v", ok, err)
	}
}

func editTitleAndArchive(t *testing.T, d *Daemon, ws protocol.Workspace) {
	t.Helper()
	editTitle(t, d, ws.ID)
	if _, err := d.archiveWorkspace(ws, false, true); err != nil {
		t.Fatal(err)
	}
}

func checkEdits(t *testing.T, d *Daemon, id string, archived bool) protocol.Workspace {
	t.Helper()
	ws, _, err := d.store.GetWorkspace(id)
	if err != nil {
		t.Fatal(err)
	}
	if ws.Title != "Checkout" || !slices.Equal(ws.LabelIDs, []string{"urgent"}) || ws.Archived != archived {
		t.Fatalf("title %q, labels %v, archived %v; want Checkout, urgent, %v", ws.Title, ws.LabelIDs, ws.Archived, archived)
	}
	return ws
}

func TestSettingTheBaseBranchKeepsWhatChangedMeanwhile(t *testing.T) {
	git, d, ws := editsFixture(t)
	var resp protocol.WorkspaceSetBaseBranchResponse
	git.during("check-ref-format", func() {
		resp = d.setWorkspaceBaseBranch(context.Background(), protocol.WorkspaceSetBaseBranchRequest{WorkspaceID: ws.ID, BaseRef: "feat/cart"})
	}, func() { editTitleAndArchive(t, d, ws) })
	if got := checkEdits(t, d, ws.ID, true); !resp.Accepted || resp.Workspace.Title != "Checkout" || got.BaseBranch != "feat/cart" {
		t.Fatalf("base %q, response %+v", got.BaseBranch, resp)
	}
}

func TestSettingTheBaseBranchOfARemovedWorkspaceFails(t *testing.T) {
	git, d, ws := editsFixture(t)
	var resp protocol.WorkspaceSetBaseBranchResponse
	git.during("check-ref-format", func() {
		resp = d.setWorkspaceBaseBranch(context.Background(), protocol.WorkspaceSetBaseBranchRequest{WorkspaceID: ws.ID, BaseRef: "main"})
	}, func() {
		if err := d.store.DeleteWorkspace(ws.ID); err != nil {
			t.Fatal(err)
		}
	})
	if _, ok, _ := d.store.GetWorkspace(ws.ID); ok || resp.Accepted || resp.Error == "" {
		t.Fatalf("workspace there %v, response %+v", ok, resp)
	}
}

func TestAdoptingAnArenaWinnerKeepsWhatChangedMeanwhile(t *testing.T) {
	git, d, ws := editsFixture(t)
	writeFile(t, ws.Cwd, "app.txt", "two\n")
	gitCmd(t, ws.Cwd, "commit", "-am", "two")
	var adoptErr error
	git.during("merge", func() {
		_, adoptErr = d.handleArenaAdopt(context.Background(), protocol.ArenaAdoptRequest{WinnerWorkspaceID: ws.ID})
	}, func() { editTitleAndArchive(t, d, ws) })
	if got := checkEdits(t, d, ws.ID, true); adoptErr != nil || got.BoardStatus != protocol.BoardDone {
		t.Fatalf("status %q, %v", got.BoardStatus, adoptErr)
	}
}

func TestAdoptingAnArenaWinnerSaysWhenItsStatusIsNotSaved(t *testing.T) {
	git, d, ws := editsFixture(t)
	writeFile(t, ws.Cwd, "app.txt", "two\n")
	gitCmd(t, ws.Cwd, "commit", "-am", "two")
	var (
		resp     protocol.ArenaAdoptResponse
		adoptErr error
	)
	git.during("merge", func() {
		resp, adoptErr = d.handleArenaAdopt(context.Background(), protocol.ArenaAdoptRequest{WinnerWorkspaceID: ws.ID})
	}, func() { _ = d.store.Close() })
	if adoptErr == nil || !strings.HasPrefix(adoptErr.Error(), "Merged feat/cart into repo") || resp.MergedBranch != "feat/cart" {
		t.Fatalf("response %+v, %v", resp, adoptErr)
	}
}

func TestUndoingAnArchiveKeepsWhatChangedMeanwhile(t *testing.T) {
	git, d, ws := editsFixture(t)
	if _, err := d.archiveWorkspace(ws, true, true); err != nil {
		t.Fatal(err)
	}
	d.waitWorktreeRemoval(ws.ID)
	var undoErr error
	git.during("worktree add", func() { _, undoErr = d.undoArchiveWorkspace(context.Background(), ws.ID) }, func() { editTitle(t, d, ws.ID) })
	if got := checkEdits(t, d, ws.ID, false); undoErr != nil || got.ArchivedAt != nil || !isDir(ws.Cwd) {
		t.Fatalf("archived at %v, worktree there %v, %v", got.ArchivedAt, isDir(ws.Cwd), undoErr)
	}
}

// Recreating the deleted directory of an active workspace must not undo an archive made while git runs.
func TestRestoringAWorktreeKeepsAnArchiveMadeMeanwhile(t *testing.T) {
	git, d, ws := editsFixture(t)
	if err := os.RemoveAll(ws.Cwd); err != nil {
		t.Fatal(err)
	}
	var restoreErr error
	git.during("worktree add", func() { _, restoreErr = d.restoreWorkspaceRecovery(context.Background(), ws.ID) }, func() { editTitleAndArchive(t, d, ws) })
	if got := checkEdits(t, d, ws.ID, true); restoreErr != nil || got.ArchivedAt == nil {
		t.Fatalf("archived at %v, %v", got.ArchivedAt, restoreErr)
	}
}

func TestSavingAProjectFromAnOldCopyKeepsWhatTheDaemonRecorded(t *testing.T) {
	repo := seedCheckoutRepo(t)
	gitCmd(t, repo, "remote", "add", "origin", "https://example.test/shop.git")
	d, cl, ctx := startCheckoutDaemon(t)
	old, err := d.createProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := d.store.UpdateProject(old.ID, func(p *protocol.Project) bool {
		p.AllowedSetupHashes = append(p.AllowedSetupHashes, "approved")
		return true
	}); err != nil || !ok {
		t.Fatalf("approve: %v, %v", ok, err)
	}
	edited := old
	edited.Name, edited.WorktreeSetup = "Shop", "make setup"
	edited.Path, edited.IsGitRepo, edited.RemoteURL = "/elsewhere", false, ""
	if _, err := cl.UpdateProject(ctx, edited); err != nil {
		t.Fatal(err)
	}
	got, _, err := d.store.GetProject(old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Shop" || got.WorktreeSetup != "make setup" {
		t.Fatalf("the edit was not saved: %+v", got)
	}
	if !slices.Equal(got.AllowedSetupHashes, []string{"approved"}) || got.Path != old.Path || !got.IsGitRepo || got.RemoteURL != old.RemoteURL || !got.CreatedAt.Equal(old.CreatedAt) {
		t.Fatalf("what the daemon recorded was replaced: %+v", got)
	}

	if err := d.store.DeleteProject(old.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UpdateProject(ctx, edited); err == nil {
		t.Fatal("saving a removed project brought it back")
	}
}

func TestArchivingAWorktreeStopsWhatRunsInIt(t *testing.T) {
	_, d, ws := editsFixture(t)
	ag, err := d.sessions.Create(protocol.CreateSessionRequest{WorkspaceID: ws.ID, Cwd: ws.Cwd, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.terminals.Create(protocol.CreateTerminalRequest{WorkspaceID: ws.ID, Cwd: ws.Cwd, Rows: 24, Cols: 80}, nil); err != nil {
		t.Fatal(err)
	}
	res, err := d.archiveWorktree(context.Background(), protocol.WorktreeArchiveRequest{RepoRoot: ws.OriginalWorkDir, Name: "feat/cart"})
	if err != nil || !res.RemovedDirectory || !slices.Equal(res.ArchivedWorkspaces, []string{ws.ID}) {
		t.Fatalf("archive: %+v, %v", res, err)
	}
	if snap, ok := d.sessions.Get(ag.ID); !ok || !snap.Archived {
		t.Errorf("the session goes on in a removed folder: found %v, archived %v", ok, snap.Archived)
	}
	if got, _, err := d.store.GetWorkspace(ws.ID); err != nil || !got.Archived || !slices.Contains(got.ArchivedSessionIDs, ag.ID) {
		t.Errorf("archived %v with sessions %v, %v", got.Archived, got.ArchivedSessionIDs, err)
	}
	waitFor(t, 15*time.Second, "the terminal to end", func() bool { return len(d.terminals.List(ws.ID)) == 0 })
}

func TestArchivingAWorktreeArchivesTheWorkspacesInItsFolders(t *testing.T) {
	_, d, ws := editsFixture(t)
	sub := filepath.Join(ws.Cwd, "services", "api")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	beside := ws.Cwd + "-notes"
	if err := os.MkdirAll(beside, 0o755); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, dir := range []string{sub, beside} {
		created, err := d.createWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: dir})
		if err != nil {
			t.Fatal(err)
		}
		ids[dir] = created.Workspace.ID
	}
	res, err := d.archiveWorktree(t.Context(), protocol.WorktreeArchiveRequest{RepoRoot: ws.OriginalWorkDir, Name: "feat/cart"})
	if err != nil || !res.RemovedDirectory {
		t.Fatalf("archive: %+v, %v", res, err)
	}
	slices.Sort(res.ArchivedWorkspaces)
	want := []string{ws.ID, ids[sub]}
	slices.Sort(want)
	if !slices.Equal(res.ArchivedWorkspaces, want) {
		t.Errorf("archived %v, want %v", res.ArchivedWorkspaces, want)
	}
	for dir, archived := range map[string]bool{sub: true, beside: false} {
		if got, _, err := d.store.GetWorkspace(ids[dir]); err != nil || got.Archived != archived {
			t.Errorf("%s: archived %v, want %v, %v", filepath.Base(dir), got.Archived, archived, err)
		}
	}
}

func TestRecordingARenamedBranchKeepsWhatChangedMeanwhile(t *testing.T) {
	_, d, ws := editsFixture(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 300 {
			d.syncWorkspaceBranch(ws.Cwd, "feat/cart-"+strconv.Itoa(i))
		}
	}()
	for i := 0; ; i++ {
		select {
		case <-done:
			return
		default:
		}
		comment := strconv.Itoa(i)
		if _, err := d.changeWorkspace(ws.ID, func(cur *protocol.Workspace) { cur.Comment = comment }); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
		if got, _, err := d.store.GetWorkspace(ws.ID); err != nil || got.Comment != comment {
			t.Fatalf("comment %q, want %q, %v", got.Comment, comment, err)
		}
	}
}

func TestAWorkspaceWithoutItsSessionSaysWhy(t *testing.T) {
	d, cl, ctx := startCheckoutDaemon(t)
	dir := t.TempDir()
	_, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, InitialSession: &protocol.SessionConfig{Provider: "nobody"}, InitialPrompt: "Fix the login"})
	if err == nil || !strings.Contains(err.Error(), `unknown provider "nobody"`) {
		t.Fatalf("a session that could not be made: %v", err)
	}
	list, err := d.store.ListWorkspaces(false)
	if err != nil || !slices.ContainsFunc(list, func(ws protocol.Workspace) bool { return samePath(ws.Cwd, dir) }) {
		t.Fatalf("the workspace is gone: %+v, %v", list, err)
	}
}

// alterStore runs a statement on the database of a running daemon, past the store.
func alterStore(t *testing.T, d *Daemon, statement string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(d.cfgMgr.HomeDir(), "kaji.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(statement); err != nil {
		t.Fatal(err)
	}
}

// breakWorkspaceList makes every read of the list of workspaces fail, while single workspaces can still be read and saved.
func breakWorkspaceList(t *testing.T, d *Daemon, ws protocol.Workspace) {
	t.Helper()
	// The store names a record that does not parse by its ID, so one without an ID fails the whole list.
	alterStore(t, d, `INSERT INTO workspaces(id, cwd, data, updated_at) VALUES (NULL, '', '{', 0)`)
	// A saved change drops the list the store keeps in memory.
	editTitle(t, d, ws.ID)
	if _, _, err := d.store.ScanWorkspaces(false); err == nil {
		t.Fatal("the workspaces can still be read")
	}
}

func TestAdoptingAnArenaWinnerNamesTheLanesLeftOpen(t *testing.T) {
	_, d, winner := editsFixture(t)
	proj, _, err := d.store.GetProject(winner.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	lanes := []protocol.Workspace{winner}
	for _, name := range []string{"stuck", "free"} {
		created, err := d.createWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: proj.Path, CreateWorktree: true, BranchName: "feat/" + name, Title: name})
		if err != nil {
			t.Fatal(err)
		}
		lanes = append(lanes, created.Workspace)
	}
	for _, lane := range lanes {
		if _, ok, err := d.store.UpdateWorkspace(lane.ID, func(ws *protocol.Workspace) bool {
			ws.ArenaGroupID, ws.ArenaStart = "arena", d.git.BranchCommit(t.Context(), ws.Cwd, ws.Branch)
			return true
		}); err != nil || !ok {
			t.Fatalf("join the arena: %v, %v", ok, err)
		}
	}
	writeFile(t, winner.Cwd, "app.txt", "two\n")
	gitCmd(t, winner.Cwd, "commit", "-am", "two")
	stuck, free := lanes[1], lanes[2]
	alterStore(t, d, `CREATE TRIGGER keep_open BEFORE UPDATE ON workspaces WHEN NEW.id = '`+stuck.ID+`' AND NEW.archived = 1 BEGIN SELECT RAISE(ABORT, 'write failed'); END`)

	req := protocol.ArenaAdoptRequest{WinnerWorkspaceID: winner.ID, ArchiveLosers: true}
	resp, err := d.handleArenaAdopt(t.Context(), req)
	if !slices.Equal(resp.ArchivedIDs, []string{free.ID}) {
		t.Fatalf("archived %v, want only %s", resp.ArchivedIDs, free.ID)
	}
	if err == nil || !strings.HasPrefix(err.Error(), "Merged feat/cart into repo, but ") || !strings.Contains(err.Error(), `"stuck" could not be archived`) || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("adopt with a lane that stays open: %v", err)
	}

	breakWorkspaceList(t, d, winner)
	if _, err := d.handleArenaAdopt(t.Context(), req); err == nil || !strings.Contains(err.Error(), "the other workspaces could not be archived") {
		t.Fatalf("adopt without the list of workspaces: %v", err)
	}
}
