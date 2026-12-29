//go:build !js && !windows

package sheets

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone/navigation"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone/palette"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals/modalstest"
)

// TestCreationLeavesTheNextWorkspaceAlone fills the dialog in for the next task while the worktree of the last one is still being made.
func TestCreationLeavesTheNextWorkspaceAlone(t *testing.T) {
	for name, idiom := range map[string]core.Idiom{"desktop": core.IdiomDesktop, "phone": core.IdiomPhone} {
		t.Run(name, func(t *testing.T) {
			r := modalstest.StartSlowWorkspace(t, idiom, func(cx *core.Scope, app *state.AppState) core.Node {
				if idiom == core.IdiomPhone {
					cx.SetTheme(palette.PhoneTheme(""))
					navigation.Mount(app)
				}
				return dialogs(idiom)(cx, app)
			})
			next := t.TempDir()
			launch, want := state.LaunchTerminalPrefix, state.PaneTerminal
			if idiom == core.IdiomPhone {
				launch, want = string(state.PaneDiff), state.PaneDiff
			}
			r.Launch = launch
			r.SubmitWorktree()
			r.SetOpen(true)
			r.Clear("id:new-ws-path")
			r.Type("id:new-ws-path", next)
			r.Type("id:new-ws-prompt", "Index the notes")
			r.Finish(t)
			if !r.Exists("id:new-ws-submit") {
				t.Fatal("the dialog was closed")
			}
			if path, prompt := r.Find("id:new-ws-path").Text, r.Find("id:new-ws-prompt").Text; path != next || prompt != "Index the notes" {
				t.Fatalf("the form holds %q and %q", path, prompt)
			}
			if got := r.Selected(); got != "Open" {
				t.Fatalf("the user was taken to %q", got)
			}

			r.WaitFor("text:Created Invoices", 3*time.Second)
			r.Press(`text:"Open"`)
			r.WaitUntil(5*time.Second, func() bool { return r.Selected() == "Invoices" })
			if pane := r.State.ActivePane.GetUntracked(); pane != want {
				t.Fatalf("the new workspace opens on %q instead of %q", pane, want)
			}
			r.WaitForGone("id:new-ws-submit", 3*time.Second)
			r.SetOpen(true)
			if got := r.Find("id:new-ws-prompt").Text; got != "Index the notes" {
				t.Fatalf("after a look at the new workspace the prompt is %q", got)
			}
		})
	}
}
