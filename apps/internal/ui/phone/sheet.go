package phone

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// sheetCorners is a sheet's top.
var sheetCorners = core.Style{CornerRadii: core.Corners{TopLeft: RadiusSheet, TopRight: RadiusSheet}, BorderCurve: core.BorderCurveContinuous}

// A sheet in a window wider than this is a card in the middle above its lower edge, as rows across a tablet would leave their text and their keys far apart.
const sheetWidth core.Points = 560

// sheetShape is the shape of a sheet in the window there is (tracked).
func sheetShape(env *core.Env) core.Style {
	if env.Window().Width <= sheetWidth+2*Inset {
		return sheetCorners
	}
	side := (env.Window().Width - sheetWidth) / 2
	return core.Style{Margin: core.Edges{Left: side, Right: side, Bottom: 24}, CornerRadius: RadiusSheet, BorderCurve: core.BorderCurveContinuous}
}

// Sheet is a bottom sheet whose content brings its own side padding, as a page's does. Title names it for assistive technology and shows as its first row unless NoTitle.
type Sheet struct {
	TestID  string
	Open    func() bool
	OnClose func()
	Title   func() string
	NoTitle bool
	// Trailing stands at the end of the title's row.
	Trailing core.Node
	// Fill gives the sheet its full height and leaves scrolling to Children, one of which has to take the room that is left (Fill).
	Fill     bool
	Children []core.Node
	// Foot stays in sight below Children while those scroll: the buttons of a sheet that can be higher than a small phone.
	Foot core.Node
}

func (s Sheet) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	drawHeaders(cx)
	countSheet(cx, s.Open)
	kids := s.Children
	if !s.NoTitle {
		title := core.Style{MinHeight: core.Pt(Target), JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, Inset), FlexShrink: core.NoShrink}
		row := []core.Node{core.Text{Role: core.RoleHeader, ContentFunc: s.Title, MaxLines: 1, Style: TypeName, StyleFunc: theme.Colored(colors.Text)}}
		if s.Trailing != nil {
			// The targets of what ends the row reach past the margin it stands on.
			title.Direction, title.AlignItems, title.JustifyContent, title.Padding = core.Row, core.AlignCenter, core.JustifyStart, core.Edges{Left: Inset, Right: 5}
			row = []core.Node{core.View{Style: Grow, Children: row}, s.Trailing}
		}
		kids = append([]core.Node{core.View{Style: title, Children: row}}, kids...)
	}
	style := core.Style{Gap: 4, MaxHeight: core.Pct(90)}
	// The sheet's own side padding would keep rows from its edges.
	content := core.Node(core.View{Style: Fill.Merge(core.Style{Margin: core.Symmetric(0, -Inset)}), Children: kids})
	if s.Fill {
		style.Height = core.Pct(90)
	} else {
		content = sheetScroll(cx, kids, s.Foot == nil)
	}
	parts := []core.Node{content}
	if s.Foot != nil {
		parts = append(parts, core.View{Style: core.Style{FlexShrink: core.NoShrink, Margin: core.Symmetric(0, -Inset)}, Children: []core.Node{s.Foot}})
	}
	return ui.Sheet{TestID: s.TestID, Open: s.Open, OnClose: s.OnClose, CloseOnSwipe: true, LabelFunc: s.Title, Style: style, StyleFunc: func() core.Style { return SheetStyle(cx, colors).Merge(sheetShape(cx.Env())) }, Children: parts}
}

// sheetScroll scrolls what a sheet holds once that is higher than the sheet. While all of it fits, nothing in it moves. With last it runs on to the sheet's lower edge and ends clear of the home indicator, in place of being cut off above it.
func sheetScroll(cx *core.Scope, kids []core.Node, last bool) core.Node {
	env := cx.Env()
	// What ui.Sheet keeps free below its content.
	clear := func() core.Points {
		if !last {
			return 0
		}
		return max(env.SafeArea().Bottom-max(env.KeyboardHeight(), 0), 0) + 16
	}
	height, content := core.NewSignal(cx, core.Points(0)), core.NewSignal(cx, core.Points(0))
	return core.Scroll{Style: core.Style{FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)}, StyleFunc: func() core.Style {
		return core.Style{Margin: core.Edges{Left: -Inset, Right: -Inset, Bottom: -clear()}}
	},
		OnLayout: func(b core.Bounds) { height.Set(b.Size.Height) },
		BehaviorFunc: func() core.ScrollBehavior {
			b := Typing
			b.NoScroll = content.Get() <= height.Get()+1
			return b
		},
		Children: []core.Node{core.View{StyleFunc: func() core.Style { return core.Style{Padding: core.Edges{Bottom: clear()}} }, OnLayout: func(b core.Bounds) { content.Set(b.Size.Height) }, Children: kids}}}
}
