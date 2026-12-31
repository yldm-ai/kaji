package phone

import (
	"cmp"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
)

// sheetsKey counts the sheets on screen.
var sheetsKey = core.NewKey[*core.Signal[int]]("kaji.phone.sheets", nil)

// ProvideSheets has the sheets under cx tell Toasts while they are open.
func ProvideSheets(cx *core.Scope) { sheetsKey.Provide(cx, core.NewSignal(cx, 0)) }

// countSheet keeps a sheet in the count while open says that it shows.
func countSheet(cx *core.Scope, open func() bool) {
	sheets := sheetsKey.Use(cx)
	if sheets == nil {
		return
	}
	counted := false
	count := func(on bool) {
		if on != counted {
			counted = on
			sheets.Update(func(n int) int {
				if on {
					return n + 1
				}
				return n - 1
			})
		}
	}
	cx.Effect(func() {
		on := open()
		cx.Untrack(func() { count(on) })
	})
	cx.Cleanup(func() { count(false) })
}

// Toasts shows the app's toasts at the bottom of a phone, above the tab bar, or above the composer of the conversation on screen, or the foot of a new one, and its keyboard. A sheet has its rows there, so they stand at the top while one is open.
func Toasts(app *state.AppState) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		if sheets := sheetsKey.Use(cx); sheets != nil && sheets.Get() > 0 {
			return ui.Toasts{StyleFunc: toastLook(cx), Toaster: app.Toasts, Placement: ui.ToastTopEnd, Polite: true, NoCloseOnEscape: true}
		}
		inset := core.Points(64)
		sh := navigation.Of(app.Shell)
		if height := cmp.Or(sh.ComposeFoot.Get(), sh.ComposerHeight.Get()); height > 0 {
			// The toasts stand in the safe area already, and leave 16 points of their own.
			inset = max(height-cx.Env().SafeArea().Bottom-8, 0)
		}
		return ui.Toasts{StyleFunc: toastLook(cx), Toaster: app.Toasts, Placement: ui.ToastBottomEnd, Inset: inset, Polite: true, NoCloseOnEscape: true}
	})
}

// toastLook puts a toast on the system's glass where there is any, over an opaque surface: the glass of a toast does not blur what is behind it, which would run into its text. Elsewhere it keeps NSGo's look.
func toastLook(cx *core.Scope) func() core.Style {
	if !SystemBars(cx) {
		return nil
	}
	colors := ColorsOf(cx)
	return func() core.Style { return core.Style{BorderColor: core.Transparent}.Merge(SheetStyle(cx, colors)).Merge(core.Style{Background: colors.Surface()}) }
}
