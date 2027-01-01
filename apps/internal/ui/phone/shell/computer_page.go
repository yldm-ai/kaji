package shell

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
)

// computerPage covers the app with the interface that the computer hands out, while the user wants it. What the app itself opened stays under it.
func computerPage(app *state.AppState) core.Node {
	from := app.ComputerUI
	// A web view takes its store only when it is made, and the pages of all computers have the same address, so each computer gets a web view of its own.
	computers := func() []string {
		if of := from.ShownOf(); of != "" {
			return []string{of}
		}
		return nil
	}
	return core.Each(computers, func(of string) string { return of }, func(cx *core.Scope, computer func() string, _ func() int) core.Node {
		page := core.WebView{
			TestID:                          "computer-page",
			SourceFunc:                      func() core.WebSource { return core.WebSrc(from.Source()) },
			InjectedJavaScriptBeforeContent: state.PageScript,
			AllowNavigation:                 []string{"127.0.0.1"},
			Media:                           core.WebMicrophone | core.WebCamera,
			NoScroll:                        true,
			NoKeyboardToolbar:               true,
			OnMessage:                       from.PageMessage,
			OnError:                         from.PageFailed,
			OnOpenWindow:                    func(w core.WebWindowRequest) { cx.OpenURL(w.URL, nil) },
			DataStore:                       "computer-interface-" + core.Untracked(cx, computer),
			Style:                           phone.Fill,
		}
		return core.View{
			TestID:                      "computer-interface-page",
			AccessibilityElementsHidden: func() bool { return !from.Visible() },
			Style:                       core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0)},
			StyleFunc: func() core.Style {
				// It loads unseen, and only a view that is in the layout loads. Touches go to what is under it.
				if !from.Visible() {
					return core.Style{Opacity: core.Alpha(0), PointerEvents: core.PointerEventsNone}
				}
				return core.Style{Background: phone.ColorsOf(cx).Background()}
			},
			Children: []core.Node{page},
		}
	})
}
