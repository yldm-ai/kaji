//go:build !js

package main

import (
	"encoding/json"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"testing"
	"time"
)

func TestFocusedPilot(t *testing.T) {
	a := focused.Start(t, "pilot", false)
	const wait = 15 * time.Second
	a.WaitFor("id:pilot-session-"+a.First.ID, wait)
	a.WaitFor("id:home-dispatch-bar >> text:payments", wait)
	a.Type("id:home-dispatch", "Review the release notes")
	a.Screenshot("pilot")
	a.Press("id:pilot-quick")
	var panel *nsgotest.Surface
	for _, surface := range a.Surfaces() {
		if c := surface.Config(); c.Kind == nsgotest.SurfacePanel && c.Width == 720 && c.Height == 520 {
			panel = surface
			break
		}
	}
	if panel == nil {
		t.Fatal("missing task panel")
	}
	panel.WaitFor("id:quick-task >> id:home-dispatch-input", wait)
	if got := panel.Find("id:home-dispatch-input").Text; got != "Review the release notes" {
		t.Fatalf("panel draft: %q", got)
	}
	panel.WaitFor("id:home-dispatch-bar >> text:payments", wait)
	panel.Press("id:home-dispatch >> role:button >> text:Dispatch")
	a.WaitUntil(wait, func() bool {
		for _, e := range panel.Window() {
			if e.Action == nsgotest.WindowHide {
				return true
			}
		}
		return false
	})
	if !fixture.Poll(wait, func() bool {
		list, err := a.Client.ListSessions(t.Context(), "", false)
		if err != nil {
			return false
		}
		for _, s := range list {
			if s.ID != a.First.ID && s.ID != a.Second.ID && s.LastAssistantText != "" {
				return true
			}
		}
		return false
	}) {
		t.Fatal("the quick task did not complete in the background")
	}
	a.Press("id:pilot-session-" + a.First.ID)
	a.WaitFor("id:focus-back", wait)
	a.Press("id:focus-back")
	a.WaitFor("id:home-dispatch", wait)
}

func TestLiveProjectDispatch(t *testing.T) {
	a := focused.Live(t, "pilot")
	prompt, value := a.FileChallenge(t)
	const wait = 30 * time.Second
	a.WaitFor("id:home-dispatch-bar >> text:payments", wait)
	a.Type("id:home-dispatch", prompt)
	a.Press("id:home-dispatch >> role:button >> text:Dispatch")
	result := a.WaitForReply(t, value)
	workspaces, err := a.Client.ListWorkspaces(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range workspaces {
		if w.ID == result.WorkspaceID && w.ProjectID == a.Workspace.ProjectID && w.Cwd == result.Cwd && (result.ProjectID == "" || result.ProjectID == w.ProjectID) {
			return
		}
	}
	t.Fatal("the reply did not come from a checkout of the selected project")
}

func TestFocusedPilotInterruptedDispatch(t *testing.T) {
	r := state.HomeDispatch{Key: "interrupted", HostID: "local", HostName: "Local", ProjectID: "other", ProjectName: "Billing", Count: 1, Text: "Review the invoice", Error: "Offline"}
	raw, err := json.Marshal(map[string]any{"version": 0, "value": map[string]any{"Records": []state.HomeDispatch{r}}})
	if err != nil {
		t.Fatal(err)
	}
	a := focused.StartWithStorage(t, "pilot", map[string]string{"kaji.home.dispatch": string(raw)})
	a.WaitFor("id:home-retry-interrupted", 15*time.Second)
	fixture.WaitSessionIdle(t, t.Context(), a.Client, a.First.ID)
	fixture.WaitSessionIdle(t, t.Context(), a.Client, a.Second.ID)
	a.Settle()
	a.Screenshot("interrupted")
	if a.Enabled("id:home-retry-interrupted") || a.Exists("id:pilot-retry-interrupted") {
		t.Fatal("Pilot offers a second retry or would retry on the wrong project")
	}
}
