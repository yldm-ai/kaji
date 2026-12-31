package phone

import (
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// systemBar is the system's navigation bar over a page of the stack. The headers of the page put their parts into it instead of drawing them (TabHeader, PushHeader), so that the bar's glass, its transitions and the content that scrolls under it are the system's.
type systemBar struct {
	headers *core.Signal[[]*barContent]
	// inset is what the page keeps free under the bar, the status bar included.
	inset func() core.Edges
}

// barContent is what one header shows in the bar.
type barContent struct {
	// shown is false while the header belongs to a tab that is hidden.
	shown               func() bool
	name                func() string
	left, middle, right core.Node
}

var (
	systemBarKey = core.NewKey[*systemBar]("kaji.phone.systemBar", nil)
	sheetKey     = core.NewKey("kaji.phone.sheet", false)
	shownKey     = core.NewKey[func() bool]("kaji.phone.shown", nil)
)

// UseSystemBar gives page p, which is built under cx, the system's navigation bar where there is one (SystemBars). Elsewhere p stays as it is, and its headers draw themselves.
func UseSystemBar(cx *core.Scope, p *base.NavPage) {
	if !SystemBars(cx) {
		return
	}
	bar := &systemBar{headers: core.NewSignalFunc(cx, []*barContent(nil), nil), inset: func() core.Edges { return core.Edges{} }}
	systemBarKey.Provide(cx, bar)
	top := core.NewMemo(cx, bar.top).Get
	part := func(of func(*barContent) core.Node) core.Node {
		return core.Dynamic(func(*core.Scope) core.Node {
			if c := top(); c != nil {
				return of(c)
			}
			return nil
		})
	}
	p.HeaderHidden, p.HeaderTransparent = false, true
	// The way back also closes what the page has open in its own place, says how many conversations wait, and is the switch of the list on a tablet, so it is the header's own button.
	p.HeaderBackHidden = true
	p.TitleFunc = func() string {
		if c := top(); c != nil && c.name != nil {
			return c.name()
		}
		return ""
	}
	p.HeaderLeft = part(func(c *barContent) core.Node { return c.left })
	p.HeaderTitle = part(func(c *barContent) core.Node { return c.middle })
	p.HeaderRight = part(func(c *barContent) core.Node { return c.right })
}

// top is the header that came last of those that show (tracked).
func (b *systemBar) top() *barContent {
	for _, c := range slices.Backward(b.headers.Get()) {
		if c.shown == nil || c.shown() {
			return c
		}
	}
	return nil
}

// put shows c in the bar for as long as cx lives.
func (b *systemBar) put(cx *core.Scope, c *barContent) {
	c.shown = shownKey.Use(cx)
	cx.Untrack(func() { b.headers.Set(append(slices.Clone(b.headers.Get()), c)) })
	cx.Cleanup(func() {
		b.headers.Set(slices.DeleteFunc(slices.Clone(b.headers.GetUntracked()), func(o *barContent) bool { return o == c }))
	})
}

// ProvideShown tells the headers under cx whether their tab shows (tracked), as the tabs share one bar.
func ProvideShown(cx *core.Scope, shown func() bool) { shownKey.Provide(cx, shown) }

// drawHeaders has the headers under cx draw themselves again: what lies over the page, such as a sheet, is not under its bar.
func drawHeaders(cx *core.Scope) {
	systemBarKey.Provide(cx, nil)
	sheetKey.Provide(cx, true)
}

// windowButtons is what the window's own buttons take at the ends of a bar that the app draws at the top of a window on an iPad (tracked). The system's bar keeps clear of them by itself, and a sheet does not reach them.
func windowButtons(cx *core.Scope) core.Edges {
	if sheetKey.Use(cx) {
		return core.Edges{}
	}
	return desktop.TitleBar(cx)
}

// TopBar is the row of keys at the top of a page that fills the window and has no header.
func TopBar(cx *core.Scope, children ...core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		buttons := windowButtons(cx)
		return core.Style{Padding: core.Edges{Top: 4, Right: 8 + buttons.Right, Bottom: 4, Left: 8 + buttons.Left}}
	}, Children: children}
}

// barInset remembers what the page under cx keeps free for the bar, before the page takes other insets.
func barInset(cx *core.Scope) {
	if b := systemBarKey.Use(cx); b != nil {
		b.inset = core.InsetsFunc(cx)
	}
}

// barTail is how far the blur under the bar runs past it.
const barTail core.Points = 24

// UnderBar has list, which follows its page's header, scroll on under the system's navigation bar. between are whether something stands between the two, such as filters or the bar of a lost connection: while it does, the list starts below that. Where the header is drawn, list stays as it is.
func UnderBar(cx *core.Scope, list core.Scroll, between ...func() bool) core.Node {
	b := systemBarKey.Use(cx)
	if b == nil {
		return list
	}
	reach := core.NewMemo(cx, func() core.Points {
		for _, f := range between {
			if f() {
				return 0
			}
		}
		return b.inset().Top
	}).Get
	if list.Ref == nil {
		list.Ref = &core.Ref{}
	}
	list.EdgeEffects.Top = core.EdgeEffectSoft
	styled := list.StyleFunc
	// NSGo insets what the list shows by the part of the bar over it.
	list.StyleFunc = func() core.Style {
		s := core.Style{Margin: core.Edges{Top: -reach()}}
		if styled != nil {
			s = styled().Merge(s)
		}
		return s
	}
	return core.View{Style: Fill, Children: []core.Node{
		list,
		core.View{EdgeBar: core.EdgeBar{Scroll: list.Ref, Side: core.SideTop}, PointerEvents: core.PointerEventsNone, Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0)}, StyleFunc: func() core.Style {
			return core.Style{Top: core.Pt(-reach()), Height: core.Pt(max(reach()-barTail, 0))}
		}},
	}}
}
