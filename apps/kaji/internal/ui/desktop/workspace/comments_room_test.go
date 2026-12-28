//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestOpenCommentsLeaveTheDiffItsRoom makes the pane higher step by step: comments that open by themselves leave the diff the height they promise.
func TestOpenCommentsLeaveTheDiffItsRoom(t *testing.T) {
	var height *core.Signal[core.Points]
	s, host := startLive(t, func(cx *core.Scope, app *state.AppState) core.Node {
		height = core.NewSignal(cx, core.Points(300))
		return core.View{
			Style:     core.Style{Width: core.Pt(700)},
			StyleFunc: func() core.Style { return core.Style{Height: core.Pt(height.Get())} },
			Children:  []core.Node{toolPane(cx, app, state.PaneDiff)},
		}
	})
	host.answer(protocol.MsgReviewNoteUpsertReq, protocol.ReviewNotesUpdate{WorkspaceID: "w", Notes: []protocol.ReviewNote{{ID: "n", WorkspaceID: "w", File: "main.go", Body: "Say why"}}})
	s.state.ReviewNotes.Add(protocol.ReviewNote{File: "main.go", Body: "Say why"})
	s.WaitFor("id:review-comments-fold", 3*time.Second)
	opened, folded := false, false
	for h := core.Points(300); h <= 500; h += 5 {
		height.Set(h)
		s.Settle()
		if !s.Exists("id:review-comments-list") {
			folded = true
			continue
		}
		opened = true
		bar, comments := s.Find("id:equipment-diff-actions").WindowFrame(), s.Find("id:review-comments").WindowFrame()
		if left := comments.Origin.Y - (bar.Origin.Y + bar.Size.Height); left < reviewDiffMinHeight {
			t.Errorf("in a pane %.0f high the comments leave the diff %.0f", h, left)
		}
	}
	if !opened || !folded {
		t.Errorf("the comments open: %t, fold: %t; want both on the way", opened, folded)
	}
}
