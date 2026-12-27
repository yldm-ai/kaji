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
