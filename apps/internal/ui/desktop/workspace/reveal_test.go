package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestRevealedPartsKeepTheirSize measures parts whose size comes from what is around them, which motion.Reveal must not cut off from it.
func TestRevealedPartsKeepTheirSize(t *testing.T) {
	t.Run("the files of a commit share the pane with the graph", func(t *testing.T) {
		var selection *ui.Selection
		s, host := startLive(t, func(cx *core.Scope, app *state.AppState) core.Node {
			selection = ui.NewSelection(cx, false)
			half := core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinHeight: core.Pt(0)}
			pane := new(core.Ref)
			return core.View{Ref: pane, Style: core.Style{FlexGrow: 1}, Children: []core.Node{
				core.View{Style: half},
				workspace.NewGitOps(cx, app, func() {}, selection).CommitDiffPanel(cx, pane, selection),
			}}
		})
		host.answer(protocol.MsgCheckoutCommitDiffReq, protocol.CommitDiffResponse{Cwd: "/work", Sha: "one", Subject: "Commit one"})
		s.Post(func() { selection.Set("one") })
		s.WaitFor("text:Commit one", 3*time.Second)
		s.Settle()
		if h := s.Find("id:git-commit-diff").Bounds().Size.Height; h < 400 {
			t.Errorf("the files have %v of 844 points", h)
		}
	})
	t.Run("the tray is as wide as the composer", func(t *testing.T) {
		s, _ := startLive(t, func(cx *core.Scope, app *state.AppState) core.Node {
			dock := new(core.Ref)
			return core.View{Ref: dock, Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter}, Children: []core.Node{composerTray(cx, app, dock, func() []protocol.TimelineRow { return nil })}}
		})
		s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Dirty: true, Additions: 3})
		s.WaitFor("id:composer-tray", 3*time.Second)
		s.Settle()
		if w := s.Find("id:composer-tray").Bounds().Size.Width; w != 760 {
			t.Errorf("the tray is %v points wide", w)
		}
	})
}
