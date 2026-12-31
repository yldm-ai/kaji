//go:build !js

package canvas

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

// Each window saves the whole canvas, so one that did not follow the other would take back what was placed there.
func TestTwoWindowsKeepOneCanvas(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgFetchWorkspacesReq, []protocol.Workspace{{ID: "main", ProjectID: "kaji", Cwd: "/kaji", Title: "Main"}})
	}, func(cx *core.Scope, a *state.AppState) core.Node {
		window := func(id string) core.Node {
			return core.View{TestID: id, Style: core.Style{Height: core.Pt(900)}, Children: []core.Node{Page(cx, a)}}
		}
		return core.View{Style: ui.FillRest, Children: []core.Node{window("first"), window("second")}}
	})
	r.Post(func() {
		r.State.Sessions.Set([]protocol.SessionSnapshot{{ID: "one", WorkspaceID: "main", Title: "One"}, {ID: "two", WorkspaceID: "main", Title: "Two"}})
	})
	const wait = 5 * time.Second
	r.WaitFor("id:second >> id:canvas-add-two", wait)
	r.Press("id:first >> id:canvas-add-one")
	r.WaitFor("id:second >> id:canvas-node-one", wait)
	if !r.Enabled("id:first >> id:canvas-undo") || r.Enabled("id:second >> id:canvas-undo") {
		t.Fatal("only the window that placed the card can undo it")
	}
	r.Press("id:second >> id:canvas-add-two")
	r.WaitFor("id:first >> id:canvas-node-two", wait)
	if r.Enabled("id:first >> id:canvas-undo") {
		t.Fatal("undo would overwrite another window's layout")
	}
	r.Press("id:second >> id:canvas-undo")
	r.WaitForGone("id:first >> id:canvas-node-two", wait)
	r.WaitFor("id:first >> id:canvas-node-one", wait)
	r.Press("id:second >> id:canvas-redo")
	r.WaitFor("id:first >> id:canvas-node-two", wait)
	if !r.Exists("id:first >> id:canvas-node-one") || !r.Exists("id:second >> id:canvas-node-one") {
		t.Error("the second window took back what the first one placed")
	}
}
