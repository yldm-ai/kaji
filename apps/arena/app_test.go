//go:build !js

package main

import (
	"context"
	"github.com/yldm-ai/kaji/apps/arena/internal/shell"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/packages/protocol"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMain(m *testing.M) { fixture.Main(m) }

func TestFocusedArena(t *testing.T) {
	a := focused.Start(t, shell.Client, false)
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
