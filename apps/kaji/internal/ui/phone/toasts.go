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
		// The system's back closes a toast before it leaves the page: https://github.com/nsgo-dev/nsgo/issues/5393
		return ui.Toasts{Toaster: app.Toasts, Placement: ui.ToastBottomEnd, Inset: inset, Polite: true}
	})
}
