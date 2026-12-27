package workspace

import (
	"maps"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// toastReach is how far a toast comes into the window from the right: its 360 points and the 16 beside it, with as much between it and a composer.
const toastReach = 392

// Toasts shows the app's toasts in the window's corner at the bottom right, or above a composer that stands there: over it they would cover Send and Stop.
func Toasts(app *state.AppState) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		inset := core.Points(0)
		for _, room := range app.Shell.ComposerRooms.Get() {
			// The toasts leave 16 points below them, of which 8 stay over the composer.
			inset = max(inset, room-8)
		}
		return ui.Toasts{Toaster: app.Toasts, Placement: ui.ToastBottomEnd, Inset: inset, Polite: true, TestID: "toasts"}
	})
}

// reserveToastRoom keeps the toasts above dock, the view at the bottom of a column that holds a composer, while it reaches under them. pane is the chat pane of the composer. It gives the dock's OnLayout; room, which may be nil, is the height of the column, whose change moves the dock without a new layout of its own.
func reserveToastRoom(cx *core.Scope, app *state.AppState, pane string, dock *core.Ref, room func() core.Points) func() {
	set := func(height core.Points) {
		app.Shell.ComposerRooms.Update(func(rooms map[string]core.Points) map[string]core.Points {
			rooms = maps.Clone(rooms)
			if height <= 0 {
				delete(rooms, pane)
				return rooms
			}
			if rooms == nil {
				rooms = map[string]core.Points{}
			}
			rooms[pane] = height
			return rooms
		})
	}
	measure := func() {
		dock.Measure(func(_, page core.Bounds, ok bool) {
			window := core.Untracked(cx, cx.Env().Window)
			if !ok || page.Size.Height <= 0 || page.Origin.X+page.Size.Width <= window.Width-toastReach {
				set(0)
				return
			}
			set(window.Height - page.Origin.Y)
		})
	}
	cx.Effect(func() {
		cx.Env().Window()
		if room != nil {
			room()
		}
		cx.Post(measure)
	})
	cx.Cleanup(func() { set(0) })
	return measure
}
