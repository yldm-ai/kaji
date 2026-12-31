package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
)

// browserFindLimit is how many matches a web view counts.
const browserFindLimit = 1000

// CanFindInPages reports whether pages show here and can be asked for a text (tracked): the web views of Android and the frames of a browser cannot.
func CanFindInPages(cx *core.Scope) bool {
	os := cx.Env().OS()
	return cx.Env().HasWebView() && os != core.OSAndroid && os != core.OSWeb
}

// BrowserFind looks for text in the page of the shown tab. Another tab ends it, and a page that loads in this one is searched again.
type BrowserFind struct {
	browser *state.BrowserState
	// shown is the tab whose page is on screen (tracked), and "" while none is.
	shown func() string
	// able is whether the web views can be asked.
	able  func() bool
	open  *core.Signal[bool]
	query *core.Signal[string]
	// found is what the page answered last, nil before it has.
	found *core.Signal[*core.WebFindResult]
	field *core.Ref
	// tab is the tab the search is in, and asked numbers its searches: an answer to an earlier one says nothing about the text in the field.
	tab   string
	asked int
}

func newBrowserFind(cx *core.Scope, browser *state.BrowserState, shown func() string) *BrowserFind {
	f := &BrowserFind{browser: browser, shown: shown, able: func() bool { return CanFindInPages(cx) }, open: core.NewSignal(cx, false), query: core.NewSignal(cx, ""), found: core.NewSignal[*core.WebFindResult](cx, nil), field: &core.Ref{}}
	cx.Effect(func() {
		if tab := shown(); tab != f.tab {
			cx.Untrack(f.Close)
		}
	})
	if core.Untracked(cx, f.able) {
		cx.Cleanup(browser.OnFind(func() { cx.Untrack(f.Show) }))
	}
	return f
}

// Available reports whether there is a page to look in (tracked).
func (f *BrowserFind) Available() bool { return f.able() && f.shown() != "" }

// Show opens the bar over the page, or goes back to its field. The text looked for last stands there to be typed over.
func (f *BrowserFind) Show() {
	if !f.Available() {
		return
	}
	if f.open.GetUntracked() {
		f.focus()
		return
	}
	f.tab = f.shown()
	f.open.Set(true)
	f.look(false)
}

func (f *BrowserFind) focus() {
	f.field.Focus()
	f.field.SelectAll()
}

// Close takes the bar and the marks on the page away.
func (f *BrowserFind) Close() {
	if !f.open.GetUntracked() {
		return
	}
	f.open.Set(false)
	f.found.Set(nil)
	f.asked++
	if page := f.browser.WebViewRef(f.tab); page != nil {
		page.Find(core.WebFind{}, nil)
	}
}

// leave closes the bar for the user, who goes on in the page.
func (f *BrowserFind) leave() {
	page := f.browser.WebViewRef(f.tab)
	f.Close()
	if page != nil {
		page.Focus()
	}
}

func (f *BrowserFind) look(backward bool) {
	page, text := f.browser.WebViewRef(f.tab), f.query.GetUntracked()
	if text == "" {
		f.found.Set(nil)
	}
	if page == nil {
		return
	}
	f.asked++
	asked := f.asked
	page.Find(core.WebFind{Text: text, Backward: backward}, func(found core.WebFindResult, err error) {
		switch {
		case asked != f.asked || text == "":
		case err != nil:
			// What it found before was another text or page.
			f.found.Set(nil)
		default:
			f.found.Set(&found)
		}
	})
}

// loaded looks again in a page that has just loaded.
func (f *BrowserFind) loaded(tab string) {
	if f.open.GetUntracked() && tab == f.tab && f.query.GetUntracked() != "" {
		f.look(false)
	}
}

// Bar is the field over the page, while the search is open.
func (f *BrowserFind) Bar(*core.Scope) core.Node {
	return motion.Reveal{When: f.open.Get, Then: func(cx *core.Scope) core.Node {
		controls := FindControls{
			ID:          "browser-find",
			Value:       f.query.Get,
			OnChange:    func(q string) { f.query.Set(q); f.look(false) },
			Placeholder: func() string { return locales.BrowserFindInPage(cx) },
			At: func() string {
				switch found := f.found.Get(); {
				case found == nil || found.Found && found.Matches == 0:
					return ""
				case !found.Found:
					return locales.TerminalFindNoMatches(cx)
				case found.Matches >= browserFindLimit:
					return locales.BrowserFindMany(cx, found.Matches)
				default:
					return locales.BrowserFindCount(cx, found.Matches)
				}
			},
			None: func() bool {
				found := f.found.Get()
				return found == nil || !found.Found
			},
			Prev: func() { f.look(true) },
			Next: func() { f.look(false) },
		}
		if draw := FindBar.Use(cx); draw != nil {
			controls.Close = f.Close
			return draw(controls)
		}
		controls.Close = f.leave
		return desktopFindBar(cx, controls, f.field)
	}}
}
