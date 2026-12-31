package motion

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// Feedback affects paint only. The pointer target, caret and focus ring keep their actual geometry.
var Feedback = core.Transition{
	Duration: feedbackDuration, Easing: core.EaseOut,
	Properties: core.TransitionBackground | core.TransitionBorder | core.TransitionOpacity | core.TransitionShadow,
}

// Outline animates the length of the chat marker inside its fixed hit area.
var Outline = core.Transition{
	Duration: feedbackDuration, Easing: core.EaseOut,
	Properties: core.TransitionLayout | core.TransitionBackground,
}

// Button adds feedback to custom rows, tabs and cards while preserving base.Button's accessibility and gesture handling. What an Expanded one opens slides in by itself, as a Reveal or under a Fold.
type Button base.Button

func (b Button) Render(cx *core.Scope) core.Node {
	b.Style.Transition = Feedback
	b.StyleFunc = hover(cx, b.Style, b.StyleFunc)
	if b.Style.Active == nil && b.Style.Pressed == nil {
		b.Style.Active = &core.Style{Opacity: core.Alpha(0.78)}
	}
	if text, ok := b.Tooltip.(core.Text); ok {
		b.Tooltip = tip(text)
	}
	return base.Button(b)
}

// tip puts the words of a tooltip on the bubble of ui.Tooltip. The framework shows the node it gets as it is, and bare words would mix with those under them.
func tip(text core.Text) core.Node {
	text.Style = core.Style{FontSize: ui.TypeCaption.FontSize, LineHeight: ui.TypeCaption.LineHeight, Color: core.ColorBackground}.Merge(text.Style)
	return core.View{Style: core.Style{CornerRadius: ui.RadiusSmall, Padding: core.Symmetric(4, 8), MaxWidth: core.Pt(280), Background: core.ColorText}, Children: []core.Node{text}}
}

// MenuFace is a non-pressable trigger face. The menu keeps ownership of focus and activation.
type MenuFace core.View

func (v MenuFace) Render(cx *core.Scope) core.Node {
	v.Style.Transition = Feedback
	v.StyleFunc = hover(cx, v.Style, v.StyleFunc)
	return core.View(v)
}

func hover(cx *core.Scope, style core.Style, own func() core.Style) func() core.Style {
	if style.Hover != nil || style.Background != 0 {
		return own
	}
	colors := ui.ColorsOf(cx)
	return func() core.Style {
		var s core.Style
		if own != nil {
			s = own()
		}
		if s.Hover == nil && s.Background == 0 {
			s.Hover = &core.Style{Background: colors.Hover()}
		}
		return s
	}
}

// IconButton keeps NSGo's own press animation for circular controls. Ghost buttons use a plain base.Button.
type IconButton ui.IconButton

func (b IconButton) Render(cx *core.Scope) core.Node {
	b.Disabled = Disabled(cx, b.Disabled)
	if look := Look.Use(cx); look != nil && look.IconButton != nil {
		return look.IconButton(cx, b)
	}
	return withFeedback(ui.IconButton(b).Render(cx))
}

// plainRowIcon is the width a row's icon takes in the compact layout.
const plainRowIcon core.Points = 22

// Each entry is a separate slot. The framework still binds its native radio, button or accessory to the original accessibility tree.
type FormRow ui.FormRow

func (r FormRow) Render(cx *core.Scope) core.Node {
	remote := RemoteForm.Use(cx)
	if remote == nil || r.Control == nil && r.Value == nil && r.Below == nil {
		return r.row(cx)
	}
	return core.Show{When: remote.Unknown, Then: func(cx *core.Scope) core.Node {
		bare := r
		// A row's Value gives way to a long detail, down to an ellipsis.
		bare.Control = core.Text{Content: "—", Style: core.Style{FontSize: 13, FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(ui.ColorsOf(cx).Muted)}
		bare.Below, bare.Value = nil, nil
		return bare.row(cx)
	}, Else: r.row}
}

// row is a row whose words name the switch it ends with and flip it when they are pressed.
func (r FormRow) row(cx *core.Scope) core.Node {
	r.Control = Named(r.Control, r.Title, r.TitleFunc)
	on, ok := r.Control.(Switch)
	if !ok || r.OnPress != nil {
		return r.face(cx)
	}
	if on.Ref == nil {
		on.Ref = &core.Ref{}
	}
	r.Control = on
	node := r.face(cx)
	if row, ok := node.(ui.FormRow); ok {
		node = row.Render(cx)
	}
	// What stands below the words is not the switch's.
	if v, ok := node.(core.View); ok && r.Below == nil {
		v.LabelFor = on.Ref
		return v
	}
	return node
}

// Named is control under the name that the words beside it have for assistive technology, when it is a single field, choice or switch without a name of its own.
func Named(control core.Node, words string, wordsFunc func() string) core.Node {
	switch c := control.(type) {
	case Switch:
		if c.Label == "" && c.LabelFunc == nil {
			c.Label, c.LabelFunc = words, wordsFunc
		}
		return c
	case Input:
		if c.Label == "" && c.LabelFunc == nil {
			c.Label, c.LabelFunc = words, wordsFunc
		}
		return c
	case interface {
		named(words string, wordsFunc func() string) core.Node
	}:
		return c.named(words, wordsFunc)
	}
	return control
}

func (r FormRow) face(cx *core.Scope) core.Node {
	if look := Look.Use(cx); look != nil && look.Row != nil {
		return look.Row(cx, r)
	}
	if plain(cx) {
		r.TitleStyle = core.Style{FontSize: 16, LineHeight: 21}.Merge(r.TitleStyle)
		r.DetailStyle = core.Style{FontSize: 13, LineHeight: 18}.Merge(r.DetailStyle)
		r.MinHeight = max(52, r.MinHeight)
		if r.Leading == nil && r.Icon != nil {
			tint := ui.ColorsOf(cx).Muted
			if r.Variant == ui.FormRowDanger {
				tint = ui.ColorsOf(cx).Danger
			}
			r.LeadingWidth, r.Leading = plainRowIcon, theme.Icon(r.Icon, 20, tint)
		}
		// A value beside a detail would share the row with it and lose its end.
		if r.Value != nil && r.Control == nil && (r.Detail != "" || r.DetailFunc != nil) {
			r.Control, r.Value = core.Text{ContentFunc: r.Value, Style: core.Style{FontSize: 13, LineHeight: 18, TextAlign: core.TextAlignRight, MaxWidth: core.Pt(plainLimit(cx))}, StyleFunc: theme.Colored(ui.ColorsOf(cx).Muted)}, nil
		}
		if field, ok := r.Control.(resizable); ok {
			_, under := field.(Under)
			switch {
			case r.Below != nil || !under && r.Detail == "" && r.DetailFunc == nil:
				r.Control = field.within(plainLimit(cx))
			case under || r.OnPress != nil:
				r.Below, r.Control = core.View{Style: core.Style{Margin: core.Edges{Top: 8, Bottom: 4}}, Children: []core.Node{field.across()}}, nil
			default:
				return plainBeside(cx, r, field)
			}
		}
		return ui.FormRow(r)
	}
	colors := ui.ColorsOf(cx)
	r.TitleStyle = core.Style{FontWeight: core.FontWeightSemibold, FontSize: 13.5}.Merge(r.TitleStyle)
	if r.Leading == nil && r.Variant != ui.FormRowDanger {
		if r.Icon != nil {
			size := r.TileSize
			if size <= 0 {
				size = 28
			}
			r.LeadingWidth = size
			r.Leading = Crest(r.Icon, size, r.Checked)
		} else if r.OnPress != nil {
			r.LeadingWidth = 24
			r.Leading = Crest(lucide.Compass, 24, r.Checked)
		}
	}
	slot := func(st core.Style) core.Style {
		st.CornerRadius = 10
		st.Transition = Feedback
		st.Padding = core.Symmetric(8, 12)
		st.Gap = 8
		return st
	}
	finish := func(own func() core.Style) func() core.Style {
		return func() core.Style {
			accent := colors.Accent()
			if r.Variant == ui.FormRowDanger {
				accent = colors.Danger()
			}
			lit := r.Checked != nil && r.Checked()
			st := core.Style{Background: ui.Alpha(colors.Inset(), .85), Gradients: []core.Gradient{core.LinearGradient(100, ui.Alpha(accent, .105), core.Transparent)}, Borders: core.Edges{Left: 3}, BorderColors: core.EdgeColors{Left: ui.Alpha(accent, .36)}}
			if lit {
				st.BorderColors.Left = accent
				st.Background = ui.Alpha(accent, .16)
			}
			if r.OnPress != nil {
				st.Hover = &core.Style{Background: ui.Alpha(accent, .18)}
			}
			if own != nil {
				return st.Merge(own())
			}
			return st
		}
	}
	node := ui.FormRow(r).Render(cx)
	switch n := node.(type) {
	case base.Button:
		n.Style = slot(n.Style)
		n.StyleFunc = finish(n.StyleFunc)
		return n
	case base.Radio:
		n.Style = slot(n.Style)
		n.StyleFunc = finish(n.StyleFunc)
		return n
	case core.View:
		n.Style = slot(n.Style)
		n.StyleFunc = finish(n.StyleFunc)
		return n
	}
	return node
}

// withFeedback gives a button Kaji's own easing, also over the one NSGo returns from StyleFunc.
func withFeedback(node core.Node) core.Node {
	if button, ok := node.(base.Button); ok {
		button.Style.Transition = Feedback
		if own := button.StyleFunc; own != nil {
			button.StyleFunc = func() core.Style {
				st := own()
				st.Transition = Feedback
				return st
			}
		}
		return button
	}
	return node
}

// Input eases the field rim on hover, focus and blur without animating the text.
type Input ui.Input

func (in Input) Render(cx *core.Scope) core.Node {
	in.Disabled = Disabled(cx, in.Disabled)
	in.OnChange = in.typed(cx)
	// Where a press takes the focus off a field, one that is saved by that would be gone before it is shown.
	if in.Masked && in.OnBlur == nil && in.Value != nil {
		return in.revealable(cx)
	}
	return in.face(cx)
}

func (in Input) face(cx *core.Scope) core.Node {
	if look := Look.Use(cx); look != nil && look.Input != nil {
		return look.Input(cx, in)
	}
	if plain(cx) {
		in.Style.Transition = Feedback
		return ui.Input(in)
	}
	in.Style = core.Style{CornerRadius: 12, Gradients: []core.Gradient{core.LinearGradient(100, core.RGBA(0x52decc, .085), core.Transparent)}}.Merge(in.Style)
	in.Style.Transition = Feedback
	return ui.Input(in)
}

// revealable is a masked field with an eye at its end that shows what was typed. An emptied field is masked again, so the next secret is not shown by the eye pressed for the last one.
func (in Input) revealable(cx *core.Scope) core.Node {
	shown := core.NewSignal(cx, false)
	empty := core.NewMemo(cx, func() bool { return in.Value() == "" })
	cx.Effect(func() {
		if empty.Get() {
			shown.Set(false)
		}
	})
	size, end := core.Points(24), core.Points(30)
	if Look.Use(cx) != nil {
		size, end = 44, 44
	}
	// The field's place is the place of both, and what is left of its style is the field's.
	place := core.Style{
		Width: in.Style.Width, MinWidth: in.Style.MinWidth, MaxWidth: in.Style.MaxWidth, Margin: in.Style.Margin,
		FlexGrow: in.Style.FlexGrow, FlexShrink: in.Style.FlexShrink, FlexBasis: in.Style.FlexBasis,
	}
	placeFunc := in.StyleFunc
	in.Style.Width, in.Style.MinWidth, in.Style.MaxWidth, in.Style.Margin = core.Pct(100), core.Length{}, core.Length{}, core.Edges{}
	in.Style.FlexGrow, in.Style.FlexShrink, in.Style.FlexBasis = 0, core.Style{}.FlexShrink, core.Length{}
	in.Style.Padding = core.Edges{Left: 10, Right: end}
	in.StyleFunc = nil
	in.Masked, in.MaskedFunc = false, func() bool { return !shown.Get() }
	return core.View{Style: place, StyleFunc: placeFunc, Children: []core.Node{
		in.face(cx),
		core.View{
			Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Bottom: core.Pt(0), Right: core.Pt((end - size) / 2), JustifyContent: core.JustifyCenter},
			Children: []core.Node{IconButton{
				TestID: in.TestID + "-eye", Size: size, IconSize: 15, Disabled: in.Disabled,
				Icon: func() *core.SVG {
					if shown.Get() {
						return lucide.EyeOff()
					}
					return lucide.Eye()
				},
				LabelFunc: func() string {
					if shown.Get() {
						return locales.FieldHideText(cx)
					}
					return locales.FieldShowText(cx)
				},
				OnPress: func() { shown.Set(!shown.GetUntracked()) },
			}},
		},
	}}
}

// Action keeps the standard busy, focus, label and keyboard semantics. Menu triggers still use the toolkit's concrete button type for focus ownership.
type Action ui.Button

func (b Action) face(cx *core.Scope) ui.Button {
	b.Disabled = Disabled(cx, b.Disabled)
	if look := Look.Use(cx); look != nil && look.Action != nil {
		return look.Action(cx, b)
	}
	if plain(cx) {
		b.Style.Transition = Feedback
		return ui.Button(b)
	}
	if b.Style.CornerRadius == 0 {
		b.Style.CornerRadius = 18
	}
	if b.Variant == ui.ButtonPrimary {
		b.TextStyle.FontWeight = core.FontWeightSemibold
		b.Style = core.Style{Shadows: []core.BoxShadow{core.Ring(1, core.RGBA(0x493116, .68)), core.Ring(2, core.RGBA(0xe9c27f, .66))}}.Merge(b.Style)
	}
	b.Style.Transition = Feedback
	return ui.Button(b)
}

func (b Action) Render(cx *core.Scope) core.Node { return b.face(cx) }

// Menu shares the action finish while keeping the toolkit's focus, dismissal and placement logic.
type Menu ui.Menu

func (m Menu) Render(cx *core.Scope) core.Node {
	if m.Face == nil {
		m.Trigger = Action(m.Trigger).face(cx)
		return ui.Menu(m)
	}
	return overlaid(cx, func(cx *core.Scope, o *Overlay) core.Node { return menuOnSheet(cx, o, m) }, ui.Menu(m))
}

// Switch uses the platform animation and reduced-motion preference with an enamel slider. Retain the larger hit target on both mouse and touch.
type Switch ui.Switch

func (s Switch) Render(cx *core.Scope) core.Node {
	s.Disabled = Disabled(cx, s.Disabled)
	if look := Look.Use(cx); look != nil && look.Switch != nil {
		return look.Switch(cx, s)
	}
	if plain(cx) {
		return ui.Switch(s)
	}
	look := ui.NewSwitchLook(cx, s.Checked, s.Size)
	colors := ui.ColorsOf(cx)
	return base.Switch{Ref: s.Ref, LabelledBy: s.LabelledBy, Invalid: s.Invalid, Disabled: s.Disabled, Checked: s.Checked, OnChange: s.OnChange, Label: s.Label, LabelFunc: s.LabelFunc, TestID: s.TestID,
		Style: core.Style{Padding: core.All(8), Margin: core.All(-8)},
		TrackStyleFunc: func() core.Style {
			track := look.Track()
			track.CornerRadius = 16
			return track
		},
		ThumbStyleFunc: func() core.Style {
			knob := look.Thumb()
			knob.CornerRadius = 16
			knob.BorderWidth = 1
			knob.BorderColor = colors.Border()
			if s.Checked() {
				knob.Background = colors.OnAccent()
			} else {
				knob.Background = colors.Muted()
			}
			return knob
		},
	}
}

// Tabs keeps roving focus, keyboard selection and the native indicator animation in the host tool pages.
type Tabs[T comparable] ui.Tabs[T]

func (t Tabs[T]) Render(cx *core.Scope) core.Node {
	if t.Variant == ui.TabsSegmented && !plain(cx) {
		t.Style = core.Style{CornerRadius: 18, Background: Deep()}.Merge(t.Style)
		t.IndicatorStyle = core.Style{CornerRadius: 16, Background: core.RGB(0x225562), BorderWidth: 1, BorderColor: Gilt()}.Merge(t.IndicatorStyle)
		t.TabStyle = core.Style{CornerRadius: 16, Color: core.RGB(0xd4e3f2), Selected: &core.Style{Color: Gilt()}}.Merge(t.TabStyle)
	}
	return ui.Tabs[T](t)
}

// The platform still owns option virtualization, searchable lists, sheet presentation and keyboard traversal.
type Select[T comparable] ui.Select[T]

func (s Select[T]) named(words string, wordsFunc func() string) core.Node {
	if s.Label == "" && s.LabelFunc == nil {
		s.Label, s.LabelFunc = words, wordsFunc
	}
	return s
}

func (s Select[T]) Render(cx *core.Scope) core.Node {
	s.Disabled = Disabled(cx, s.Disabled)
	if look := Look.Use(cx); look != nil && look.Choice != nil {
		return look.Choice(cx, s.choice())
	}
	if plain(cx) {
		// A wide window's fixed width must not push the field out of a narrow row.
		s.Style = core.Style{MaxWidth: core.Pct(100)}.Merge(s.Style)
		// NSGo's sheet searches a long list, which the app's does not.
		if o := Overlays.Use(cx); o != nil && o.Choice != nil && !s.Searchable {
			return overlaid(cx, func(cx *core.Scope, o *Overlay) core.Node { return o.Choice(cx, s.choice(), s.Style) }, ui.Select[T](s))
		}
		return ui.Select[T](s)
	}
	colors := ui.ColorsOf(cx)
	s.Style = core.Style{CornerRadius: 16, Transition: Feedback, Gradients: []core.Gradient{core.LinearGradient(100, ui.Alpha(colors.Accent(), .14), core.Transparent)}}.Merge(s.Style)
	s.PopupStyle = frame(s.PopupStyle)
	return ui.Select[T](s)
}

// Keep the framework's indeterminate state, modifier clicks and accessibility relationships on the original checkbox.
type Checkbox ui.Checkbox

func (c Checkbox) Render(cx *core.Scope) core.Node {
	if plain(cx) {
		return ui.Checkbox(c)
	}
	node := ui.Checkbox(c).Render(cx)
	if box, ok := node.(base.Checkbox); ok {
		box.IndicatorStyle.Shadows = []core.BoxShadow{core.Ring(1, core.RGBA(0xccac6c, .66))}
		box.Style.Transition = Feedback
		return box
	}
	return node
}

type Badge ui.Badge

func (b Badge) Render(cx *core.Scope) core.Node {
	if plain(cx) {
		return ui.Badge(b)
	}
	b.Style = core.Style{CornerRadius: 6, Gradients: []core.Gradient{core.LinearGradient(125, core.RGBA(0xe9c27f, .19), core.Transparent)}}.Merge(b.Style)
	return ui.Badge(b)
}

// State is what a row says about its thing, such as "Connected". In the compact layout it is plain words, as a capsule beside buttons and switches reads as one more of them.
type State ui.Badge

func (s State) Render(cx *core.Scope) core.Node {
	if !plain(cx) {
		return Badge(s)
	}
	colors := ui.ColorsOf(cx)
	tint := func() core.Color {
		v := s.Variant
		if s.VariantFunc != nil {
			v = s.VariantFunc()
		}
		switch v {
		case ui.BadgeWarn:
			return colors.Warn()
		case ui.BadgeDanger:
			return colors.Danger()
		}
		return colors.Muted()
	}
	return core.View{TestID: s.TestID, Style: s.Style, Children: []core.Node{
		core.Text{Content: s.Text, ContentFunc: s.TextFunc, Style: core.Style{AlignSelf: core.AlignStretch, FontSize: 13, LineHeight: 18, TextAlign: s.Style.TextAlign}, StyleFunc: theme.Colored(tint)},
	}}
}

type MenuItem ui.MenuItem

func (m MenuItem) Render(cx *core.Scope) core.Node {
	if plain(cx) {
		return ui.MenuItem(m)
	}
	if m.Icon != nil && m.Leading == nil && m.Variant != ui.MenuItemDanger {
		m.Leading = Crest(m.Icon, 24, m.Checked)
		m.Icon = nil
	}
	return ui.MenuItem(m)
}

// Only the leading sign changes. The submenu key, back row and focus handoff remain owned by NSGo.
type Submenu ui.Submenu

func (m Submenu) Render(cx *core.Scope) core.Node {
	if plain(cx) {
		return ui.Submenu(m)
	}
	icon := m.Icon
	if icon == nil {
		return ui.Submenu(m)
	}
	m.Icon = nil
	node := ui.Submenu(m).Render(cx)
	if branch, ok := node.(base.Submenu); ok {
		branch.Trigger = core.Group{Crest(icon, 24, nil), branch.Trigger}
		return branch
	}
	m.Icon = icon
	return ui.Submenu(m)
}

type ToggleButton ui.ToggleButton

func (t ToggleButton) Render(cx *core.Scope) core.Node {
	if plain(cx) {
		return ui.ToggleButton(t)
	}
	node := ui.ToggleButton(t).Render(cx)
	if toggle, ok := node.(base.Toggle); ok {
		toggle.Style.CornerRadius = 14
		toggle.Style.Overflow = core.Hidden
		toggle.Style.Transition = Feedback
		return toggle
	}
	return node
}
