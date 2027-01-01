//go:build !js

package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fillReview puts n tasks In Review, and one each in To Do and, rejected, back there.
func fillReview(t *testing.T, d *Daemon, n int) (rejected string) {
	t.Helper()
	now := time.Now().UTC()
	put := func(id, column string, a *protocol.TaskAcceptance) {
		if err := d.store.SaveTaskRecord(protocol.TaskRecord{
			ID: id, Title: id, ServerID: d.ServerID(), Status: protocol.TaskPlanned, CreatedAt: now, UpdatedAt: now,
			Card: &protocol.TaskCard{Column: column, MovedAt: now}, Acceptance: a,
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range n {
		put(fmt.Sprintf("tk-review-%d", i), protocol.TaskColumnReview, nil)
	}
	put("tk-planned", protocol.TaskColumnToDo, nil)
	put("tk-rejected", protocol.TaskColumnToDo, &protocol.TaskAcceptance{Status: protocol.TaskRejected, By: "QA", At: now})
	return "tk-rejected"
}

// Above the limit of the project only repairs start, and new work does again once enough was accepted.
func TestNewWorkWaitsWhileReviewIsFull(t *testing.T) {
	d, cl, _ := startControlCenter(t, "")
	repo := initRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "kaji.yaml"), []byte("acceptance:\n  reviewLimit: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rejected := fillReview(t, d, 2)
	req := protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true}
	held := func(change func(*protocol.CreateWorkspaceRequest)) bool {
		t.Helper()
		r := req
		change(&r)
		err := d.holdNewWork(t.Context(), r)
		if err != nil && !strings.Contains(err.Error(), "new work is paused") {
			t.Fatal(err)
		}
		return err != nil
	}
	if held(func(*protocol.CreateWorkspaceRequest) {}) {
		t.Error("as many as the limit hold new work")
	}
	fillReview(t, d, 3)
	for name, c := range map[string]struct {
		change func(*protocol.CreateWorkspaceRequest)
		held   bool
	}{
		"a new branch":                {func(*protocol.CreateWorkspaceRequest) {}, true},
		"a planned task":              {func(r *protocol.CreateWorkspaceRequest) { r.FixesTask = "tk-planned" }, true},
		"a task in review":            {func(r *protocol.CreateWorkspaceRequest) { r.FixesTask = "tk-review-1" }, false},
		"a rejected task":             {func(r *protocol.CreateWorkspaceRequest) { r.FixesTask = rejected }, false},
		"a pull request":              {func(r *protocol.CreateWorkspaceRequest) { r.PRNumber = 7 }, false},
		"a branch that exists":        {func(r *protocol.CreateWorkspaceRequest) { r.WorktreeAction = "checkout" }, false},
		"no worktree":                 {func(r *protocol.CreateWorkspaceRequest) { r.CreateWorktree = false }, false},
		"a project without the limit": {func(r *protocol.CreateWorkspaceRequest) { r.Cwd = initRepo(t) }, false},
	} {
		if got := held(c.change); got != c.held {
			t.Errorf("%s: held %v, want %v", name, got, c.held)
		}
	}
	if err := d.holdNewWork(t.Context(), protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true, FixesTask: "tk-nowhere"}); err == nil {
		t.Error("a task that does not exist let new work start")
	}

	// Over the socket a session is held and a person is not.
	agent := req
	agent.FromSession = "se-agent"
	if _, err := cl.CreateWorkspace(t.Context(), agent); err == nil || !strings.Contains(err.Error(), "new work is paused: 3 tasks are In Review and the project allows 2") {
		t.Errorf("a session started new work: %v", err)
	}
	if _, err := cl.CreateWorkspace(t.Context(), req); err != nil {
		t.Errorf("a person is held: %v", err)
	}
	task := taskRequest(t, "PROJ-1", "demo")
	task.Workspace.Cwd, task.Workspace.CreateWorktree = repo, true
	if _, err := cl.RegisterControlTask(t.Context(), task); err == nil || !strings.Contains(err.Error(), "new work is paused") {
		t.Errorf("the control center started new work: %v", err)
	}
	if _, known := d.control.task("PROJ-1"); known {
		t.Error("the refused task keeps its key")
	}

	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: "tk-review-0", Column: protocol.TaskColumnDone, Evidence: []protocol.TaskEvidence{{Text: "The page loads"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.RegisterControlTask(t.Context(), task); err != nil {
		t.Errorf("new work does not go on by itself: %v", err)
	}
}

// Another daemon goes by the board of the control computer, not by its own.
func TestReviewBacklogIsThatOfTheFleet(t *testing.T) {
	center, cl, _ := startControlCenter(t, "")
	a := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addControlHost(t, center, cl, "alpha", a)
	fillReview(t, center, 3)
	repo := initRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "kaji.yaml"), []byte("acceptance:\n  reviewLimit: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); a.isControl() && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if a.isControl() {
		t.Fatal("alpha did not learn of the control computer")
	}
	there := dialTestClient(t, t.Context(), client.Options{URL: a.WSURL()}, client.EventHandlers{})
	req := protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true, FromSession: "se-agent"}
	var err error
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		// The link back to the control computer comes up shortly after.
		if _, _, lerr := a.controlLink(); lerr == nil {
			break
		}
	}
	if _, err = there.CreateWorkspace(t.Context(), req); err == nil || !strings.Contains(err.Error(), "3 tasks are In Review") {
		t.Errorf("alpha does not know the board of the fleet: %v", err)
	}
	req.FixesTask = "tk-review-1"
	if _, err := there.CreateWorkspace(t.Context(), req); err != nil {
		t.Errorf("a repair is held on alpha: %v", err)
	}
}
