package phone

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// The phone's controls and bars float on glass over what the page shows: Liquid Glass from iOS 26, and a blur under a tint before it and elsewhere. What a page lists stays on opaque surfaces, so glass never lies on glass.

// glassBackdrop is what stands in for a sheet's Liquid Glass where the system has none, as in Colors.GlassSurface.
var glassBackdrop = []core.Filter{core.Blur(18)}

// SystemBars reports whether the system draws the page's bars in Liquid Glass, a navigation bar and a tab bar of its own, which it does from iOS 26. Older ones draw flat bars, over which the app keeps its own.
func SystemBars(cx *core.Scope) bool {
	env := cx.Env()
	return core.Untracked(cx, func() bool {
		idiom := env.Idiom()
		return env.OS() == core.OSIOS && !env.Simulated() && (idiom == core.IdiomPhone || idiom == core.IdiomTablet) && env.OSVersion().AtLeast(26, 0)
	})
}

// GlassStyle is the material of a bar or a control that floats over the page, without its shape. It follows the colors and Increase Contrast, which gets an opaque surface with an edge. Reduce Transparency is the system's to answer.
func GlassStyle(cx *core.Scope, colors Colors) core.Style {
	switch {
	case cx.Env().IncreaseContrast():
		return core.Style{Background: colors.Surface(), BorderWidth: 1, BorderColor: colors.Border()}
	case SystemBars(cx):
		// The system's glass brings its own rim. The border keeps its place, so that nothing moves between the two.
		return core.Style{GlassEffect: core.GlassRegular, BorderWidth: 1, BorderColor: core.Transparent}
	}
	return colors.GlassSurface(0, false)
}

// GlassControl is GlassStyle for something that is one control as a whole: the system's glass answers the finger on it.
func GlassControl(cx *core.Scope, colors Colors) core.Style {
	s := GlassStyle(cx, colors)
	s.GlassInteractive = s.GlassEffect != core.GlassNone && SystemBars(cx)
	return s
}

// GlassCard is the material of a card on the Hosts pages, which only tells how a computer is and approves nothing. Before iOS 26 it has no blur of its own, as only the page's ground is behind it.
func GlassCard(cx *core.Scope, colors Colors) core.Style {
	s := GlassStyle(cx, colors)
	s.BackdropFilters = nil
	return s
}

// SheetStyle is the material of a sheet: glass with enough of the surface's color in it that long text reads well on it.
func SheetStyle(cx *core.Scope, colors Colors) core.Style {
	if cx.Env().IncreaseContrast() {
		return core.Style{Background: colors.Surface()}
	}
	return core.Style{Background: colors.SheetFill(), BackdropFilters: glassBackdrop, GlassEffect: core.GlassRegular}
}

// Glass is a capsule of glass around the controls at one end of a header. It is as wide as they are, and shows nothing around none.
func Glass(cx *core.Scope, children ...core.Node) core.Node {
	colors := ColorsOf(cx)
	some := core.NewSignal(cx, false)
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}.Merge(Rounded(Target / 2)), StyleFunc: func() core.Style {
		if !some.Get() {
			return core.Style{}
		}
		s := GlassStyle(cx, colors)
		// The capsule is as high as a target, whose place its edge must not take.
		s.OutlineWidth, s.OutlineColor, s.OutlineOffset = s.BorderWidth, s.BorderColor, -s.BorderWidth
		s.BorderWidth, s.BorderColor = 0, 0
		return s
	}, OnLayout: func(b core.Bounds) { some.Set(b.Size.Width > 0) }, Children: children}
}

// ProvideOverlays puts what the phone shares with the desktop on the phone's glass: menus, dialogs and choices on a sheet's, and what floats over a picture on a control's.
func ProvideOverlays(cx *core.Scope) {
	motion.Overlays.Provide(cx, &motion.Overlay{
		Sheet:   func(cx *core.Scope) core.Style { return SheetStyle(cx, ColorsOf(cx)) },
		Corners: sheetCorners,
		// Before iOS 26 and elsewhere these keep their own blur, whose colors are the picture's.
		Floating: func(cx *core.Scope, pressed bool) (core.Style, bool) {
			if !SystemBars(cx) {
				return core.Style{}, false
			}
			if pressed {
				return GlassControl(cx, ColorsOf(cx)), true
			}
			return GlassStyle(cx, ColorsOf(cx)), true
		},
		Choice: choice,
	})
}

// choice is a Select on the phone: a field with what is chosen, which opens a sheet of all there is.
func choice(cx *core.Scope, c motion.Choice, style core.Style) core.Node {
	colors := ColorsOf(cx)
	open := core.NewSignal(cx, false)
	return core.Group{
		base.Button{TestID: c.TestID, LabelFunc: func() string { return c.Label() + ", " + c.Text() }, Disabled: c.Disabled, OnPress: func(core.PressEvent) { open.Set(true) },
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(Target), Padding: core.Symmetric(0, 12)}.Merge(Rounded(radius)).Merge(style),
			StyleFunc: func() core.Style {
				s := Pressed(cx)().Merge(core.Style{Background: colors.Surface2()})
				if c.Disabled != nil && c.Disabled() {
					s.Opacity = core.Alpha(.4)
				}
				return s
			}, Children: []core.Node{
				Label(c.Text, TypeBody.Merge(Grow), func() core.Color {
					if c.Unset() {
						return colors.Faint()
					}
					return colors.Text()
				}, 1),
				theme.Icon(lucide.ChevronDown, 14, colors.Faint),
			}},
		Sheet{TestID: c.TestID + "-sheet", Open: open.Get, OnClose: func() { open.Set(false) }, Title: c.Label, Children: []core.Node{
			core.Each(c.Options, func(o motion.ChoiceOption) string { return o.TestID }, func(cx *core.Scope, o func() motion.ChoiceOption, _ func() int) core.Node {
				first := core.Untracked(cx, o)
				row := ActionRow{TestID: first.TestID, Icon: first.Icon, Leading: first.Leading, Text: func() string { return o().Label }, Checked: func() bool { return o().Chosen }, Disabled: func() bool { return o().Disabled }, OnPress: func() {
					cx.PlayHaptic(core.HapticSelection)
					core.Untracked(cx, o).Pick()
					open.Set(false)
				}}
				return core.Group{row, Hairline(cx, row.Edge())}
			}),
		}},
	}
}

// Foot has foot stand at the end of a ListPage or a TabPage. Where the system has glass it floats over what page shows, which runs on under it to the screen's edge and reads how much is covered as its bottom inset, as Column does. scroll is the list in page, whose content blurs toward the edge, and may be nil. Elsewhere foot stands under page.
func Foot(cx *core.Scope, scroll *core.Ref, page func(*core.Scope) core.Node, foot core.Node) core.Node {
	clear := core.Style{FlexShrink: core.NoShrink, PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea}}
	if !SystemBars(cx) {
		return core.Group{inside(func(*core.Scope) core.Edges { return core.Edges{} }, page), core.View{Style: clear, Children: []core.Node{foot}}}
	}
	height := core.NewSignal(cx, core.Points(0))
	return core.View{Style: Fill, Children: []core.Node{
		inside(func(*core.Scope) core.Edges { return core.Edges{Bottom: height.Get()} }, page),
		core.View{PointerEvents: core.PointerEventsBoxNone, EdgeBar: core.EdgeBar{Scroll: scroll, Side: core.SideBottom}, OnLayout: func(b core.Bounds) { height.Set(b.Size.Height) },
			Style: clear.Merge(core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)}), Children: []core.Node{foot}},
	}}
}

// FootPanel is the look of what a foot holds beside its field, such as what is replied to: a panel of its own where the foot floats, and own, its look on the page's ground, elsewhere.
func FootPanel(cx *core.Scope, own func() core.Style) func() core.Style {
	if !SystemBars(cx) {
		return own
	}
	colors := ColorsOf(cx)
	return func() core.Style {
		// A line that own draws between it and the page keeps its place and shows nothing.
		return core.Style{Margin: core.Edges{Left: 8, Right: 8, Bottom: 6}, BorderColors: core.EdgeColors{Top: core.Transparent}, Overflow: core.Hidden}.Merge(Rounded(RadiusCard)).Merge(SheetStyle(cx, colors))
	}
}
