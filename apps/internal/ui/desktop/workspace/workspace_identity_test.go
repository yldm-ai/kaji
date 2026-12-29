//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
)

// TestAnotherWorkspaceHasAToolOfItsOwn scrolls a tool, leaves the focus on its button and goes to another workspace, where Enter would act on what nobody looked at.
func TestAnotherWorkspaceHasAToolOfItsOwn(t *testing.T) {
	var pressed []string
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
		s.SelectedWorkspaceID.Set("a")
		return perWorkspace(s, func(cx *core.Scope, s *state.AppState) core.Node {
			id := s.SelectedWorkspaceID.Get()
			return core.Scroll{TestID: "tool", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
				core.View{TestID: "commit", Focusable: func() bool { return true }, OnPress: func(core.PressEvent) { pressed = append(pressed, id) }, Style: core.Style{Height: core.Pt(30)}},
				core.View{Style: core.Style{Height: core.Pt(4000)}},
			}}
		})
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	r.WaitFor("id:commit", 3*time.Second)
	r.Focus("id:commit")
	r.Key("enter")
	r.ScrollTo("id:tool", core.Point{Y: 900})
	r.Settle()
	r.Post(func() { r.State.SelectedWorkspaceID.Set("b") })
	r.Settle()
	if y := r.Find("id:tool").Offset.Y; y != 0 {
		t.Errorf("the other workspace's tool opens %v down", y)
	}
	r.Key("enter")
	if len(pressed) != 1 || pressed[0] != "a" {
		t.Errorf("Enter pressed the buttons of %v, want only a's", pressed)
	}
}
