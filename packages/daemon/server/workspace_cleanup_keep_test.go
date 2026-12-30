//go:build !js

package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/system/resources"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// archivedWorktree is a workspace with a worktree that was archived a month ago, so garbage collection takes the worktree unless something in it is worth keeping.
func (b *gcBench) archivedWorktree(t *testing.T, repo, branch string, prepare func(ws protocol.Workspace)) protocol.Workspace {
	t.Helper()
	resp, err := b.cl.CreateWorkspace(b.ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: branch, CreateWorktree: true, BranchName: branch, BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	waitSetupDone(t, b.d, resp.Workspace.ID)
	if prepare != nil {
		prepare(resp.Workspace)
	}
	if _, err := b.cl.ArchiveWorkspace(b.ctx, resp.Workspace.ID, false, false); err != nil {
		t.Fatal(err)
	}
	ws := backdateWorkspace(t, b.d, resp.Workspace.ID, 30)
	at := ws.CreatedAt
	ws.ArchivedAt = &at
	if ws, err = b.d.store.SaveWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	return ws
}

// keptBecause collects and checks that the worktree of ws is still there for the reason want.
func (b *gcBench) keptBecause(t *testing.T, ws protocol.Workspace, want protocol.WorkspaceCleanupKeepCause) {
	t.Helper()
	rep, err := b.cl.CollectGarbage(b.ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if !isDir(ws.Cwd) {
		t.Fatalf("the worktree is gone: %+v", rep)
	}
	for _, k := range rep.Kept {
		if k.WorkspaceID == ws.ID {
			if k.Keep != want {
				t.Errorf("kept because of %q, want %q", k.Keep, want)
			}
			return
		}
	}
	t.Errorf("the report does not say that the worktree was kept: %+v", rep)
}

func TestCleanupKeepsChangesHiddenFromGitStatus(t *testing.T) {
	repo := seedCheckoutRepo(t)
	b := newGCBench(t)
	for _, flag := range []string{"--skip-worktree", "--assume-unchanged"} {
		t.Run(flag, func(t *testing.T) {
			ws := b.archivedWorktree(t, repo, "feat/"+strings.Trim(flag, "-"), func(ws protocol.Workspace) {
				gitCmd(t, ws.Cwd, "update-index", flag, "app.txt")
				writeFile(t, ws.Cwd, "app.txt", "my own settings\n")
			})
			b.keptBecause(t, ws, protocol.KeepUncommitted)
		})
	}
	t.Run("no change", func(t *testing.T) {
		ws := b.archivedWorktree(t, repo, "feat/same", func(ws protocol.Workspace) { gitCmd(t, ws.Cwd, "update-index", "--skip-worktree", "app.txt") })
		if _, err := b.cl.CollectGarbage(b.ctx, false); err != nil || isDir(ws.Cwd) {
			t.Fatalf("an unchanged file kept the worktree: %v", err)
		}
	})
}

func TestCleanupKeepsAWorktreeThatAProgramRunsIn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sleep")
	}
	repo := seedCheckoutRepo(t)
	b := newGCBench(t)
	ws := b.archivedWorktree(t, repo, "feat/served", func(ws protocol.Workspace) {
		if err := os.Mkdir(filepath.Join(ws.Cwd, "site"), 0o755); err != nil {
			t.Fatal(err)
		}
	})
	// The shell ends at once, so the program is no child of the daemon, like one from a terminal of the user.
	start := exec.Command("sh", "-c", "sleep 300 >/dev/null 2>&1 & echo $!")
	start.Dir = filepath.Join(ws.Cwd, "site")
	out, err := start.Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	server, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	stop := func() {
		_ = server.Kill()
		for range 100 {
			if name, _ := resources.WorkingIn(b.ctx, ws.Cwd, nil); name == "" {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	defer stop()
	b.keptBecause(t, ws, protocol.KeepProcessRunning)
	stop()
	if _, err := b.cl.CollectGarbage(b.ctx, false); err != nil || isDir(ws.Cwd) {
		t.Fatalf("the worktree stayed after the program ended: %v", err)
	}
}

func TestCleanupKeepsAWorktreeThatAnotherWorkspaceUses(t *testing.T) {
	repo := seedCheckoutRepo(t)
	if err := os.Mkdir(filepath.Join(repo, "site"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, "site"), "index.html", "hi\n")
	gitCmd(t, repo, "add", ".")
	gitCmd(t, repo, "commit", "-m", "feat: site")
	b := newGCBench(t)
	for name, at := range map[string]func(t *testing.T, cwd string) string{
		"folder": func(t *testing.T, cwd string) string { return filepath.Join(cwd, "site") },
		"link": func(t *testing.T, cwd string) string {
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(cwd, link); err != nil {
				t.Skip(err)
			}
			return link
		},
	} {
		t.Run(name, func(t *testing.T) {
			ws := b.archivedWorktree(t, repo, "feat/"+name, nil)
			if _, err := b.cl.CreateWorkspace(b.ctx, protocol.CreateWorkspaceRequest{Cwd: at(t, ws.Cwd), Title: "other"}); err != nil {
				t.Fatal(err)
			}
			b.keptBecause(t, ws, protocol.KeepSharedWorktree)
		})
	}
}

// A worktree that is a further folder of another workspace is in use as well, also when only a folder in it is.
func TestCleanupKeepsAWorktreeThatIsAFurtherFolder(t *testing.T) {
	repo := seedCheckoutRepo(t)
	b := newGCBench(t)
	other, err := b.cl.CreateWorkspace(b.ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "other"})
	if err != nil {
		t.Fatal(err)
	}
	ws := b.archivedWorktree(t, repo, "feat/further", nil)
	inside := filepath.Join(ws.Cwd, "site")
	for _, folder := range []string{ws.Cwd, inside} {
		if folder == inside {
			if err := os.Mkdir(inside, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := b.cl.SetWorkspaceFolders(b.ctx, protocol.WorkspaceFoldersRequest{WorkspaceID: other.Workspace.ID, Folders: []string{folder}}); err != nil {
			t.Fatal(err)
		}
		b.keptBecause(t, ws, protocol.KeepSharedWorktree)
	}
	if _, err := b.cl.SetWorkspaceFolders(b.ctx, protocol.WorkspaceFoldersRequest{WorkspaceID: other.Workspace.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.cl.CollectGarbage(b.ctx, false); err != nil || isDir(ws.Cwd) {
		t.Fatalf("the worktree stayed after nobody used it: %v", err)
	}
}

// A collection can take minutes. A workspace that the user takes back meanwhile is no longer archived.
func TestCleanupKeepsAWorkspaceRestoredMeanwhile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the teardown is a shell command")
	}
	marks := t.TempDir()
	repo := seedCheckoutRepo(t)
	writeFile(t, repo, "paseo.json", `{"worktree": {"teardown": "touch `+marks+`/$(basename $PWD); while [ ! -e `+marks+`/go ]; do sleep 0.05; done"}}`)
	gitCmd(t, repo, "add", ".")
	gitCmd(t, repo, "commit", "-m", "chore: teardown")
	b := newGCBench(t)
	allow := func(ws protocol.Workspace) {
		if _, err := b.cl.RunWorkspaceSetup(b.ctx, ws.ID); err != nil {
			t.Fatal(err)
		}
		waitSetupDone(t, b.d, ws.ID)
	}
	one, two := b.archivedWorktree(t, repo, "feat/one", allow), b.archivedWorktree(t, repo, "feat/two", allow)
	done := make(chan error, 1)
	go func() {
		_, err := b.cl.CollectGarbage(b.ctx, false)
		done <- err
	}()
	var back protocol.Workspace
	for deadline := time.Now().Add(20 * time.Second); back.ID == ""; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(marks, filepath.Base(one.Cwd))); err == nil {
			back = two
		} else if _, err := os.Stat(filepath.Join(marks, filepath.Base(two.Cwd))); err == nil {
			back = one
		} else if time.Now().After(deadline) {
			t.Fatal("no teardown began")
		}
	}
	if _, err := b.cl.UndoArchiveWorkspace(b.ctx, back.ID); err != nil {
		t.Fatal(err)
	}
	writeFile(t, marks, "go", "")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if cur, _, err := b.d.store.GetWorkspace(back.ID); err != nil || cur.Archived || !isDir(back.Cwd) {
		t.Fatalf("the restored workspace is archived again: %v, its worktree is there: %v, %v", cur.Archived, isDir(back.Cwd), err)
	}
}

// The forge deletes the branch of a pull request that was closed without a merge. The next fetch then takes origin's copy away, and the local branch is all that is left.
func TestCleanupKeepsTheBranchOfUnmergedWork(t *testing.T) {
	repo := seedCheckoutRepo(t)
	origin := t.TempDir()
	gitCmd(t, origin, "init", "--bare", "-b", "main")
	gitCmd(t, repo, "remote", "add", "origin", origin)
	gitCmd(t, repo, "push", "-u", "origin", "main")
	b := newGCBench(t)
	ws := b.archivedWorktree(t, repo, "feat/closed", func(ws protocol.Workspace) {
		writeFile(t, ws.Cwd, "app.txt", "an idea\n")
		gitCmd(t, ws.Cwd, "commit", "-am", "feat: an idea")
		gitCmd(t, ws.Cwd, "push", "-u", "origin", "feat/closed")
	})
	commit := strings.TrimSpace(gitCmd(t, ws.Cwd, "rev-parse", "HEAD"))
	gitCmd(t, origin, "branch", "-D", "feat/closed")
	if _, err := b.cl.CollectGarbage(b.ctx, false); err != nil || isDir(ws.Cwd) {
		t.Fatalf("the pushed worktree stayed: %v", err)
	}
	gitCmd(t, repo, "fetch", "--prune", "origin")
	if out := gitCmd(t, repo, "for-each-ref", "--contains", commit, "--format=%(refname)"); strings.TrimSpace(out) == "" {
		t.Fatal("no branch holds the commit any more")
	}
}
