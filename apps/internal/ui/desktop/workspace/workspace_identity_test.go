//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAnotherWorkspaceHasToolsOfItsOwn goes to another workspace with the Scripts pane scrolled and with the focus on a button of the Git pane, where Enter would act on what nobody looked at.
func TestAnotherWorkspaceHasToolsOfItsOwn(t *testing.T) {
	t.Run("scripts", func(t *testing.T) {
		s, _ := startTwoWorkspaces(t, func(cx *core.Scope, app *state.AppState) core.Node {
			return core.View{Style: core.Style{Height: core.Pt(260)}, Children: []core.Node{toolPane(cx, app, state.PaneScripts)}}
		})
		s.WaitFor("id:pane-scripts", 3*time.Second)
		s.ScrollTo("id:pane-scripts", core.Point{Y: 80})
		s.Settle()
		if y := s.Find("id:pane-scripts").Offset.Y; y < 40 {
			t.Fatalf("the pane scrolled only %v", y)
		}
		s.App.Post(func() { s.state.SelectWorkspace("x") })
		s.WaitFor("id:pane-scripts", 3*time.Second)
		s.Settle()
		if y := s.Find("id:pane-scripts").Offset.Y; y > 1 {
			t.Errorf("the scripts of the other workspace open %v down", y)
		}
	})
	t.Run("git", func(t *testing.T) {
		r := fakehost.Start(t, func(h *fakehost.Host) {
			h.Always(protocol.MsgCheckoutStatusReq, protocol.CheckoutStatus{IsGitRepo: true, Branch: "main"})
		}, func(cx *core.Scope, s *state.AppState) core.Node { return toolPane(cx, s, state.PaneGit) },
			nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
		r.WaitUntil(5*time.Second, func() bool { return r.State.ConnStatus.GetUntracked() == "connected" })
		const button = "id:git-new-branch-btn"
		show := func(id string) {
			r.Post(func() {
				r.State.Workspaces.Set([]protocol.Workspace{{ID: "a", Cwd: "/a", ProjectID: "kaji"}, {ID: "b", Cwd: "/b", ProjectID: "kaji"}})
				r.State.SelectWorkspace(id)
			})
			r.WaitUntil(5*time.Second, func() bool { return r.State.CheckoutStatus.GetUntracked() != nil })
			r.WaitFor(button, 3*time.Second)
			r.Settle()
		}
		show("a")
		r.Focus(button)
		show("b")
		if r.Find(button).Focused {
			t.Error("the other workspace's button has the focus of the first one's")
		}
		r.Key("enter")
		r.Settle()
		if r.Exists("id:git-new-branch-input") {
			t.Error("Enter pressed the other workspace's button")
		}
	})
}
