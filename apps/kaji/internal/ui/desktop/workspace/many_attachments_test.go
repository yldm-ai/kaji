//go:build !js && !android

package workspace

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Many attachments with long names leave the message box and the conversation their room, also in a narrow column: they stay inside the box, scroll, and the newest is in sight with its button that removes it.
func TestManyAttachmentsKeepTheirPlace(t *testing.T) {
	for _, width := range []core.Points{280, 900} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			var s *state.AppState
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				return dragdrop.Area{Children: []core.Node{ComposerDock(cx, s, nil, func() bool { return true }, func() bool { return true }, nil)}}
			}, nsgotest.Size(width, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
			app.Post(func() { s.SelectedSessionID.Set("se-1") })
			attach := func(n int) {
				files := make([]protocol.SessionAttachment, n)
				for i := range files {
					name := fmt.Sprintf("%02d-orders-of-last-night-compared-with-the-list-of-the-warehouse.csv", i)
					files[i] = protocol.SessionAttachment{Type: "uploaded_file", Name: name, Path: ".kaji/uploads/" + name}
				}
				app.Post(func() { s.PendingAttachments.Set(files) })
				app.Settle()
			}
			attach(1)
			if h := app.Find("id:session-attachments").Frame.Size.Height; h > 40 {
				t.Fatalf("one file takes %v", h)
			}
			attach(30)
			box := app.Find("id:session-attachments").WindowFrame()
			if box.Size.Height > 96 {
				t.Fatalf("thirty files take %v", box.Size.Height)
			}
			removes := app.Query("id:session-attachments >> label:Remove attachment")
			if len(removes) != 30 {
				t.Fatalf("%d of 30 files can be removed", len(removes))
			}
			newest := removes[29].WindowFrame()
			if newest.Origin.X+newest.Size.Width > box.Origin.X+box.Size.Width || box.Origin.X+box.Size.Width > width {
				t.Fatalf("the button that removes a file ends at %v, the box at %v", newest.Origin.X+newest.Size.Width, box.Origin.X+box.Size.Width)
			}
			if newest.Origin.Y < box.Origin.Y || newest.Origin.Y+newest.Size.Height > box.Origin.Y+box.Size.Height+1 {
				t.Fatalf("the newest file is at %v, out of the box at %v", newest, box)
			}
		})
	}
}
