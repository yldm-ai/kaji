//go:build !js

package main

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/apps/ops/internal/shell"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFocusedPilot(t *testing.T) {
	a := focused.Start(t, shell.Client, "pilot", false)
	const wait = 15 * time.Second
	a.WaitFor("id:pilot-session-"+a.First.ID, wait)
	a.WaitFor("id:home-dispatch-bar >> text:payments", wait)
	a.Type("id:home-dispatch", "Review the release notes")
	a.Screenshot("pilot")
	a.WaitFor("id:shortcut-key-task.quick >> text:Unassigned", wait)
	a.Press("id:shortcut-record-task.quick")
	a.WaitFor("id:shortcut-key-task.quick >> text:Press keys…", wait)
	a.Key("escape")
	a.WaitFor("id:shortcut-key-task.quick >> text:Unassigned", wait)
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
	a := focused.Live(t, shell.Client, "pilot")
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
	a := focused.Restore(t, shell.Client, "pilot", map[string]string{"kaji.home.dispatch": string(raw)})
	a.WaitFor("id:home-retry-interrupted", 15*time.Second)
	a.Settle()
	a.Screenshot("interrupted")
	if a.Enabled("id:home-retry-interrupted") || a.Exists("id:pilot-retry-interrupted") {
		t.Fatal("Pilot offers a second retry or would retry on the wrong project")
	}
}

func TestPilotFindsAndReopensRequests(t *testing.T) {
	a := focused.Start(t, shell.Client, "pilot", true)
	const wait = 10 * time.Second
	a.WaitFor("id:pilot-session-"+a.Second.ID+" >> text:/Needs me/", wait)
	a.Type("id:home-dispatch", "Review the release notes")
	a.Press("id:pilot-filter")
	a.WaitFor("id:pilot-filter-needs-input", wait)
	a.Press("id:pilot-filter-needs-input")
	a.WaitForGone("id:pilot-session-"+a.First.ID, wait)
	a.Type("id:focus-search", "RELEASE")
	a.WaitForGone("id:pilot-session-"+a.First.ID, wait)
	a.Press("id:pilot-session-" + a.Second.ID)
	a.WaitFor("id:perm-allow-once", wait)
	a.Press("id:focus-back")
	a.WaitFor("id:pilot-session-"+a.Second.ID, wait)
	if a.Exists("id:pilot-session-"+a.First.ID) || a.Find("id:focus-search").Text != "RELEASE" || a.Find("id:home-dispatch-input").Text != "Review the release notes" {
		t.Fatal("returning from a request lost the query or dispatch draft")
	}
	a.Clear("id:focus-search")
	a.Settle()
	if a.Exists("id:pilot-session-" + a.First.ID) {
		t.Fatal("lost the request filter")
	}
	a.Press("id:pilot-reset")
	a.WaitFor("id:pilot-session-"+a.First.ID, wait)
}

func TestPilotSearchesBeyondFirstPage(t *testing.T) {
	a := focused.Start(t, shell.Client, "pilot", false)
	const wait = 15 * time.Second
	var first, last string
	for i := range 7 {
		s, err := a.Client.CreateSession(t.Context(), protocol.CreateSessionRequest{WorkspaceID: a.Workspace.ID, Cwd: a.Workspace.Cwd, Config: protocol.SessionConfig{Title: "Deployment " + strconv.Itoa(i), Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = s.ID
		}
		last = s.ID
	}
	a.WaitFor("id:pilot-session-"+last, wait)
	a.WaitFor("id:pilot-more", wait)
	a.WaitForGone("id:pilot-session-"+first, wait)
	a.Type("id:focus-search", "demo deployment 0")
	a.WaitFor("id:pilot-session-"+first, wait)
	a.WaitForGone("id:pilot-more", wait)
	a.Press("id:pilot-reset")
	a.WaitFor("id:pilot-more", wait)
	a.Press("id:pilot-more")
	a.WaitFor("id:pilot-session-"+first, wait)
}
