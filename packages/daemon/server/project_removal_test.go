//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Removing a project pauses the schedules that work in it, and no other: not those of a project inside its folder, and not those of a bot.
func TestRemovingAProjectPausesItsSchedules(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})

	root, elsewhere := t.TempDir(), t.TempDir()
	inner := filepath.Join(root, "inner")
	for _, dir := range []string{filepath.Join(root, "docs"), filepath.Join(inner, "docs")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: root, Title: "Outer", InitialSession: &protocol.SessionConfig{Provider: "demo"}})
	if err != nil || created.Session == nil {
		t.Fatalf("workspace: %v", err)
	}
	// A workspace of the project in a folder of its own, as a worktree is.
	worktree := t.TempDir()
	if _, err := d.store.SaveWorkspace(protocol.Workspace{ID: "ws-tree", ProjectID: created.Workspace.ProjectID, Cwd: worktree}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: inner}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.store.SaveBot(protocol.Bot{ID: "bot-1", Name: "Luna", Handle: "luna", Dir: root, Provider: "demo"}); err != nil {
		t.Fatal(err)
	}

	paused := map[string]bool{}
	add := func(name string, want bool, sc protocol.Schedule) {
		t.Helper()
		sc.Name, sc.Prompt, sc.Provider, sc.Cron = name, "p", "demo", "0 0 1 1 *"
		saved, err := cl.CreateSchedule(ctx, sc)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		paused[saved.ID] = want
	}
	add("in its folder", true, protocol.Schedule{Cwd: root})
	add("below its folder", true, protocol.Schedule{Cwd: filepath.Join(root, "docs")})
	add("in its worktree", true, protocol.Schedule{Cwd: worktree})
	add("in its workspace", true, protocol.Schedule{WorkspaceID: "ws-tree", Cwd: worktree})
	add("in its chat", true, protocol.Schedule{TargetSessionID: created.Session.ID})
	add("of the inner project", false, protocol.Schedule{Cwd: filepath.Join(inner, "docs")})
	add("elsewhere", false, protocol.Schedule{Cwd: elsewhere})
	add("of a bot", false, protocol.Schedule{BotID: "bot-1", Cwd: root})

	if err := cl.RemoveProject(ctx, created.Workspace.ProjectID); err != nil {
		t.Fatal(err)
	}
	list, err := cl.ListSchedules(ctx)
	if err != nil || len(list) != len(paused) {
		t.Fatalf("%d schedules: %v", len(list), err)
	}
	for _, sc := range list {
		if sc.Paused != paused[sc.ID] {
			t.Errorf("the schedule %s: paused %v", sc.Name, sc.Paused)
		}
	}
}

// Removing a project also pauses its workflows that run on a timer and the auto-run of its boards. Added again, it has its boards back, and nothing starts before the user turns it on.
func TestAProjectAddedAgainHasItsBoardsBack(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	root := t.TempDir()
	project, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	paused := map[string]bool{}
	workflow := func(id, trigger, cwd string, want bool) {
		t.Helper()
		if _, err := cl.SaveWorkflow(ctx, protocol.WorkflowSpec{ID: id, Name: id, Trigger: trigger, Cwd: cwd, Steps: []protocol.WorkflowStep{{ID: "a", Kind: "shell", Command: "true"}}}); err != nil {
			t.Fatal(err)
		}
		paused[id] = want
	}
	workflow("timed", "cron:0 0 1 1 *", root, true)
	workflow("by-hand", "manual", root, false)
	workflow("elsewhere", "cron:0 0 1 1 *", t.TempDir(), false)

	boards, err := d.boards.ListBoards(project.ID)
	if err != nil || len(boards) != 1 {
		t.Fatalf("%d boards: %v", len(boards), err)
	}
	if _, err := d.store.SaveBoardCard(protocol.BoardCard{ID: "card-1", BoardID: boards[0].ID, Title: "Keep me", Status: protocol.BoardInReview}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.boards.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: boards[0].ID, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	if err := cl.RemoveProject(ctx, project.ID); err != nil {
		t.Fatal(err)
	}
	list, err := cl.ListWorkflows(ctx)
	if err != nil || len(list) != len(paused) {
		t.Fatalf("%d workflows: %v", len(list), err)
	}
	for _, wf := range list {
		if wf.Paused != paused[wf.ID] {
			t.Errorf("the workflow %s: paused %v", wf.ID, wf.Paused)
		}
	}

	other, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: t.TempDir()})
	if err != nil || other.ID == project.ID {
		t.Fatalf("a project elsewhere took over the removed one: %v", err)
	}
	again, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	back, err := d.boards.ListBoards(again.ID)
	if err != nil || len(back) != 1 || back[0].ID != boards[0].ID || back[0].AutoRun.Enabled {
		t.Fatalf("the boards of the project that is back: %+v, %v", back, err)
	}
	if cards, err := d.store.ListBoardCards(back[0].ID); err != nil || len(cards) != 1 || cards[0].Title != "Keep me" {
		t.Fatalf("its cards: %+v, %v", cards, err)
	}
}
