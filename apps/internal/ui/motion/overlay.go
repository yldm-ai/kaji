package motion

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// Overlay is what an app draws over its pages with, for the parts that the desktop's app and the phone's share. The phone's provides one with Overlays. Without it everything looks as NSGo draws it.
type Overlay struct {
	// Sheet is the material of a menu, a dialog or a choice (tracked), and Corners the shape of one that comes up from the bottom.
	Sheet   func(cx *core.Scope) core.Style
	Corners core.Style
	// Floating is the material of a control or a card that lies over a picture, and false where the app has none of its own (tracked). pressed is whether the whole of it is one control.
	Floating func(cx *core.Scope, pressed bool) (core.Style, bool)
	// Choice draws a Select in a small window.
	Choice func(cx *core.Scope, c Choice, style core.Style) core.Node
}

// Overlays is the Overlay of the app.
var Overlays = core.NewKey[*Overlay]("kaji.overlays", nil)

// Floating is own, the look of something that lies over a picture, in the app's material for it where there is one: that brings its own fill, rim and shadow, and own keeps its measures.
func Floating(cx *core.Scope, pressed bool, own core.Style) core.Style {
	o := Overlays.Use(cx)
	if o == nil || o.Floating == nil {
		return own
	}
	material, ok := o.Floating(cx, pressed)
	if !ok {
		return own
	}
	own.Background, own.BackdropFilters, own.Shadows, own.Hover = 0, nil, nil, nil
	return own.Merge(material)
}

// overlaid builds a control as a sheet on the app's surface where it has one and the window is small, and as NSGo does otherwise.
func overlaid(cx *core.Scope, sheet func(cx *core.Scope, o *Overlay) core.Node, own core.Node) core.Node {
	o := Overlays.Use(cx)
	if o == nil || o.Sheet == nil {
		return own
	}
	return core.Show{When: small(cx), Then: func(cx *core.Scope) core.Node { return sheet(cx, o) }, Else: func(*core.Scope) core.Node { return own }}
}

// small reports whether NSGo gives its controls the forms of a small window (tracked).
func small(cx *core.Scope) func() bool {
	env, compact := cx.Env(), ui.AdaptOf(cx).Compact
	return func() bool {
		return compact == ui.CompactOn || compact == ui.CompactAuto && env.Window().Width < ui.CompactWidth
	}
}

// onSurface gives a dialog the app's material, whichever form it has. A dialog with a fill of its own keeps it.
func onSurface(cx *core.Scope, d ui.Dialog) ui.Dialog {
	o := Overlays.Use(cx)
	if o == nil || o.Sheet == nil || d.Style.Background != 0 {
		return d
	}
	sheet, own := small(cx), d.StyleFunc
	d.StyleFunc = func() core.Style {
		s := o.Sheet(cx)
		if sheet() {
			s = s.Merge(o.Corners)
		}
		if own != nil {
			s = s.Merge(own())
		}
		return s
	}
	return d
}

// paletteOnSurface is onSurface for a palette, whose look NSGo takes only once: it is built again when the material changes.
func paletteOnSurface(cx *core.Scope, d CommandDialog) core.Node {
	o := Overlays.Use(cx)
	if o == nil || o.Sheet == nil {
		return ui.CommandDialog(d)
	}
	sheet := small(cx)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		s := o.Sheet(cx)
		if sheet() {
			s = s.Merge(o.Corners)
		}
		palette := ui.CommandDialog(d)
		palette.Style = s.Merge(d.Style)
		return palette
	})
}

// menuSheet is a menu's surface and what lies under it. The items keep clear of the screen's edges.
func menuSheet(cx *core.Scope, o *Overlay) (popup func() core.Style, backdrop core.Style) {
	env := cx.Env()
	return func() core.Style {
		safe := env.SafeArea()
		if env.RTL() {
			safe.Left, safe.Right = safe.Right, safe.Left
		}
		return core.Style{Color: core.ColorText, MaxHeight: core.Pct(90), Padding: core.Edges{Top: 8, Right: safe.Right, Bottom: 8 + safe.Bottom, Left: safe.Left}}.Merge(o.Corners).Merge(o.Sheet(cx))
	}, core.Style{Background: ui.Black(.4)}
}

// ContextMenu is ui.ContextMenu on the app's surface.
type ContextMenu ui.ContextMenu

func (m ContextMenu) Render(cx *core.Scope) core.Node {
	return overlaid(cx, func(cx *core.Scope, o *Overlay) core.Node {
		popup, backdrop := menuSheet(cx, o)
		return base.ContextMenu{Open: m.Open, OnOpenChange: m.OnOpenChange, OnCancel: m.OnCancel, Disabled: m.Disabled, NoLongPress: m.NoLongPress, AnchorAt: m.AnchorAt, NoCloseOnPressOutside: m.NoCloseOnPressOutside, ConsumeOutsidePress: m.ConsumeOutsidePress,
			Presentation: base.PresentSheet, Style: m.Style, PopupStyleFunc: popup, BackdropStyle: backdrop, Trigger: m.Trigger, Children: m.Children, TestID: m.TestID}
	}, ui.ContextMenu(m))
}

// menuOnSheet is m, which brings its own face, on the app's surface.
func menuOnSheet(cx *core.Scope, o *Overlay, m Menu) core.Node {
	popup, backdrop := menuSheet(cx, o)
	children := m.Children
	if m.MaxHeight > 0 {
		children = []core.Node{core.Scroll{Style: core.Style{MaxHeight: core.Pt(m.MaxHeight)}, Children: []core.Node{core.View{Children: children}}}}
	}
	label, labelFunc := m.Label, m.LabelFunc
	if label == "" && labelFunc == nil {
		label, labelFunc = m.Trigger.Label, m.Trigger.LabelFunc
	}
	return base.Menu{Open: m.Open, OnOpenChange: m.OnOpenChange, OnCancel: m.OnCancel, OnFocusIn: m.OnFocusIn, OnFocusOut: m.OnFocusOut, NoCloseOnPressOutside: m.NoCloseOnPressOutside, ConsumeOutsidePress: m.ConsumeOutsidePress,
		Presentation: base.PresentSheet, Style: m.Trigger.Style, StyleFunc: func() core.Style { return core.Style{FocusVisible: ui.FocusRing(2)} },
		Trigger: m.Face, PopupStyleFunc: popup, BackdropStyle: backdrop, Children: children, Label: label, LabelFunc: labelFunc, TestID: m.TestID}
}
