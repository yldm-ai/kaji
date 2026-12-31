package shell

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
)

// computerPage covers the app with the interface that the computer hands out, while the user wants it. What the app itself opened stays under it.
func computerPage(app *state.AppState) core.Node {
	from := app.ComputerUI
	return core.Show{When: func() bool { return from.Source() != "" }, Then: func(cx *core.Scope) core.Node {
		page := core.WebView{
			TestID:                          "computer-page",
			SourceFunc:                      func() core.WebSource { return core.WebSrc(from.Source()) },
			InjectedJavaScriptBeforeContent: state.PageScript,
			AllowNavigation:                 []string{"127.0.0.1"},
			Media:                           core.WebMicrophone | core.WebCamera,
			NoScroll:                        true,
			OnMessage:                       from.PageMessage,
			OnError:                         from.PageFailed,
			OnOpenWindow:                    func(w core.WebWindowRequest) { cx.OpenURL(w.URL, nil) },
			Style:                           phone.Fill,
		}
		if cx.Env().HasIsolatedWebDataStore() {
			page.DataStore = "computer-interface"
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
	}}
}
