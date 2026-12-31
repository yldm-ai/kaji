//go:build !js

package main

import (
	"context"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/packages/protocol"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFocusedArena(t *testing.T) {
	a := focused.Start(t, desktop.ADE, "arena", false)
	const wait = 15 * time.Second
	a.WaitFor("id:arena-launch", wait)
	a.Press("id:arena-launch")
	a.WaitFor("id:arena-base-"+a.Workspace.ID, wait)
	a.Press("id:arena-base-" + a.Workspace.ID)
	a.Type("id:arena-prompt-input", "Compare approaches to checking the build")
	a.Screenshot("arena")
	a.Press("id:arena-launch-cancel")
	r, err := a.Client.LaunchArena(t.Context(), protocol.ArenaLaunchRequest{BaseWorkspaceID: a.Workspace.ID, Prompt: "Compare approaches to checking the build", Slots: []protocol.ArenaSlot{{Provider: "demo", Model: "kaji-careful", Label: "Atlas"}, {Provider: "demo", Model: "kaji-fast", Label: "Nova"}}})
	if err != nil || len(r.Lanes) != 2 {
		t.Fatalf("launch: %+v %v", r, err)
	}
	a.WaitFor("id:arena-lane-"+r.Lanes[0].Workspace.ID, wait)
	winner := r.Lanes[0].Workspace
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for _, lane := range r.Lanes {
		if lane.Session != nil {
			fixture.WaitSessionIdle(t, ctx, a.Client, lane.Session.ID)
		}
	}
	const file = "build-check.txt"
	if err := os.WriteFile(filepath.Join(winner.Cwd, file), []byte("checked\n"), 0644); err != nil {
		t.Fatal(err)
	}
	a.Settle()
	a.Screenshot("lanes")
	a.Press("id:arena-review-" + winner.ID)
	a.WaitFor("id:diff-file-"+file+" >> id:diff-viewer", wait)
	a.Press("id:focus-back")
	a.WaitFor("id:arena-lane-"+winner.ID, wait)
	fixture.RunGitT(t, winner.Cwd, "add", file)
	fixture.RunGitT(t, winner.Cwd, "commit", "-m", "Add build check")
	a.Press("id:arena-adopt-" + winner.ID)
	a.WaitFor("id:arena-cancel-"+winner.ID, wait)
	a.Press("id:arena-cancel-" + winner.ID)
	target := filepath.Join(a.Workspace.Cwd, file)
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("cancel merged a lane")
	}
	a.Press("id:arena-adopt-" + winner.ID)
	a.WaitFor("id:arena-confirm-"+winner.ID, wait)
	a.Press("id:arena-confirm-" + winner.ID)
	a.WaitUntil(wait, func() bool { _, err := os.Stat(target); return err == nil })
	a.WaitFor("id:arena-lane-"+r.Lanes[1].Workspace.ID, wait)
	a.Press("id:arena-launch")
	a.WaitFor("id:arena-launcher-dialog", wait)
}

func TestLiveParallelWorktrees(t *testing.T) {
	a := focused.Live(t, desktop.ADE, "arena")
	prompt, expected := a.FileChallenge(t)
	const wait = 30 * time.Second
	a.WaitFor("id:arena-launch", wait)
	a.Press("id:arena-launch")
	a.WaitFor("id:arena-base-"+a.Workspace.ID, wait)
	a.Press("id:arena-base-" + a.Workspace.ID)
	a.Type("id:arena-prompt-input", prompt)
	for _, id := range []string{"slot-1", "slot-2"} {
		a.WaitFor("id:arena-slot-"+id+" >> text:/codex/", wait)
	}
	a.Screenshot("arena-live")
	a.Press("id:arena-launch-submit")
	a.WaitForGone("id:arena-launcher-dialog", wait)
	a.WaitUntil(180*time.Second, func() bool {
		list, err := a.Client.ListSessions(t.Context(), "", false)
		if err != nil {
			t.Fatal(err)
		}
		dirs := map[string]bool{}
		for _, s := range list {
			if s.Provider != "codex" || s.LastError != "" {
				t.Fatalf("lane %s: %s", s.Provider, s.LastError)
			}
			if s.Cwd == a.Workspace.Cwd {
				t.Fatal("a lane ran in the source checkout")
			}
			if strings.Contains(s.LastAssistantText, expected) && a.Exists("id:arena-lane-"+s.WorkspaceID) {
				dirs[s.Cwd] = true
			}
		}
		return len(dirs) == 2
	})
}

func TestArenaNeedsWorkspace(t *testing.T) {
	a := focused.Start(t, desktop.ADE, "arena", false)
	const wait = 30 * time.Second
	a.WaitFor("id:arena-launch", wait)
	if _, err := a.Client.ArchiveWorkspace(t.Context(), a.Workspace.ID, false, false); err != nil {
		t.Fatal(err)
	}
	a.WaitFor("id:arena-new-workspace", wait)
	a.Screenshot("arena-empty")
	a.Press("id:arena-new-workspace")
	a.WaitFor("id:new-workspace-dialog", wait)
}
