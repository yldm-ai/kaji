package phone

import (
	"github.com/nsgo-dev/nsgo/core"
)

// The phone's controls and bars float on glass over what the page shows: Liquid Glass from iOS 26, and a blur under a tint before it and elsewhere. What a page lists stays on opaque surfaces, so glass never lies on glass.

// glassBackdrop is what stands in for Liquid Glass where the system has none.
var glassBackdrop = []core.Filter{core.Blur(20)}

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
	return core.Style{Background: colors.BarFill(), BackdropFilters: glassBackdrop, GlassEffect: core.GlassRegular, BorderWidth: 1, BorderColor: colors.Line()}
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
