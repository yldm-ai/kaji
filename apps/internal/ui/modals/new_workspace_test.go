//go:build !js && !windows

package modals

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals/modalstest"
)

// TestCreatedWorkspaceIsNotOfferedAgain closes the dialog on its way, and opens it again or not, without a word of the next task.
func TestCreatedWorkspaceIsNotOfferedAgain(t *testing.T) {
	for name, reopen := range map[string]bool{"closed": false, "reopened": true} {
		t.Run(name, func(t *testing.T) {
			r, want := modalstest.StartSlowWorkspace(t, core.IdiomDesktop, newWorkspaceDialog), "Invoices"
			r.SubmitWorktree()
			if reopen {
				r.SetOpen(true)
				want = "Open"
			}
			r.Finish(t)
			if got := r.Selected(); got != want {
				t.Fatalf("the user is in %q, want %q", got, want)
			}
			if !reopen {
				r.SetOpen(true)
			}
			if path, title := r.Find("id:new-ws-path").Text, r.Find("id:new-ws-title").Text; path != "" || title != "" {
				t.Fatalf("the form still holds %q and %q", path, title)
			}
		})
	}
}

// TestCreationLeavesWhereTheUserWent has the user open another workspace while git is at work: the new one, with its terminal, waits in a notice.
func TestCreationLeavesWhereTheUserWent(t *testing.T) {
	r := modalstest.StartSlowWorkspace(t, core.IdiomDesktop, newWorkspaceDialog)
	r.Launch = state.LaunchTerminalPrefix
	r.SubmitWorktree()
	r.Post(func() { r.State.SelectWorkspace(r.Other) })
	r.Settle()
	pane := r.State.ActivePane.GetUntracked()
	r.Finish(t)
	if got := r.Selected(); got != "Notes" {
		t.Fatalf("the user was taken to %q", got)
	}
	if now := r.State.ActivePane.GetUntracked(); now != pane {
		t.Fatalf("pane %q came up over %q", now, pane)
	}
	r.WaitFor("text:Created Invoices", 3*time.Second)
	r.Press(`text:"Open"`)
	r.WaitUntil(5*time.Second, func() bool { return r.Selected() == "Invoices" })
	if now := r.State.ActivePane.GetUntracked(); now != state.PaneTerminal {
		t.Fatalf("the new workspace opens on %q", now)
	}
}
