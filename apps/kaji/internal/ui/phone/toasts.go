package phone

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
)

// Toasts shows the app's toasts at the bottom of a phone, above the tab bar, or above the composer of the conversation on screen and its keyboard.
func Toasts(app *state.AppState) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		inset := core.Points(64)
		if height := navigation.Of(app.Shell).ComposerHeight.Get(); height > 0 {
			// The toasts stand in the safe area already, and leave 16 points of their own.
			inset = max(height-cx.Env().SafeArea().Bottom-8, 0)
		}
		return ui.Toasts{StyleFunc: toastLook(cx), Toaster: app.Toasts, Placement: ui.ToastBottomEnd, Inset: inset, Polite: true, NoCloseOnEscape: true}
	})
}

// toastLook puts a toast on the system's glass where there is any, with a sheet's color in it for the text. Elsewhere it keeps NSGo's look.
func toastLook(cx *core.Scope) func() core.Style {
	if !SystemBars(cx) {
		return nil
	}
	colors := ColorsOf(cx)
	return func() core.Style { return core.Style{BorderColor: core.Transparent}.Merge(SheetStyle(cx, colors)) }
}
