package phone

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

// MessageField is the shape of a conversation's field at rest: round, on glass.
func MessageField(cx *core.Scope, colors Colors) core.Style {
	return core.Style{MinHeight: core.Pt(buttonHeight), CornerRadius: buttonHeight / 2, BorderCurve: core.BorderCurveContinuous}.Merge(GlassStyle(cx, colors))
}

// Composer writes to a bot or a group at the page's foot. It looks like a conversation's composer, without the choices only a session has: the field grows with its lines, and Send comes into it with the text.
type Composer struct {
	TestID, SendID string
	Value          func() string
	OnChange       func(string)
	Placeholder    func() string
	SendLabel      func() string
	Disabled       func() bool
	OnSend         func()
	// OnSheet says that it stands in a sheet, which is glass already.
	OnSheet bool
}

func (c Composer) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	// A phone's return key starts a line; a hardware keyboard on a desktop sends.
	enter := core.SubmitBehaviorNewline
	if cx.Env().Desktop() {
		enter = core.SubmitBehaviorSubmit
	}
	floats := SystemBars(cx)
	off := func() bool { return c.Disabled != nil && c.Disabled() }
	field, whole := &core.Ref{}, &WholeDraft{}
	send := func() { whole.Take(field, c.OnSend) }
	return core.View{Style: core.Style{Padding: core.Edges{Top: 6, Right: 8, Bottom: 8, Left: 8}, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		if c.OnSheet || floats {
			return core.Style{}
		}
		return core.Style{Background: colors.Background()}
	}, Children: []core.Node{
		core.View{TestID: c.TestID + "-box", Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Width: core.Pct(100), MaxWidth: core.Pt(MaxWidth), Padding: core.Edges{Left: 15}}, StyleFunc: func() core.Style {
			if c.OnSheet {
				return core.Style{MinHeight: core.Pt(buttonHeight), Background: colors.Surface2()}.Merge(Rounded(buttonHeight / 2))
			}
			return MessageField(cx, colors)
		}, Children: []core.Node{
			base.Input{TestID: c.TestID, Ref: field, Value: c.Value, OnChange: c.OnChange, LabelFunc: c.Placeholder, PlaceholderFunc: c.Placeholder, Disabled: c.Disabled, Multiline: true, ContinueLists: true, SubmitBehavior: enter, OnSubmit: func(string) { send() }, OnCompositionChange: whole.Composition,
				Style: TypeComposer.Merge(Grow).Merge(core.Style{Padding: core.Edges{Top: 9, Right: 10, Bottom: 10}, MinHeight: core.Pt(Target), MaxHeight: core.Pt(144)}),
				StyleFunc: func() core.Style {
					return core.Style{Color: colors.Text(), PlaceholderColor: colors.Faint(), CaretColor: colors.AccentText(), SelectionColor: cx.Palette().Selection}
				}},
			core.Show{When: func() bool { return strings.TrimSpace(c.Value()) != "" }, Then: func(cx *core.Scope) core.Node { return SendButton(cx, c.SendID, c.SendLabel, off, send) }},
		}},
	}}
}
