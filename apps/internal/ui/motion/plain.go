package motion

import (
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// plainRowPad is what ui.FormRow keeps free at its sides.
const plainRowPad core.Points = 12

// plainSection is a FormSection of the compact layout: a small header over full width rows, without a card. The rows reach over the page's side padding by their own, so their text and the ends of their controls and hairlines line up with everything else on the page.
func plainSection(cx *core.Scope, s FormSection) core.Node {
	colors := ui.ColorsOf(cx)
	text := func(fixed string, of func() string, style core.Style, tint func() core.Color, role core.Role) core.Node {
		if of == nil {
			of = func() string { return fixed }
		}
		return core.Show{When: func() bool { return of() != "" }, Then: func(*core.Scope) core.Node {
			return core.Text{Role: role, ContentFunc: of, Style: core.Style{FontSize: 13, LineHeight: 18}.Merge(style), StyleFunc: theme.Colored(tint)}
		}}
	}
	card := new(core.Ref)
	rows := make([]core.Node, len(s.Children))
	for i, child := range s.Children {
		rows[i] = plainDivided(colors, card, child)
	}
	return core.View{TestID: s.TestID, Style: core.Style{MinWidth: core.Pt(0)}.Merge(s.Style), Children: []core.Node{
		text(s.Title, s.TitleFunc, core.Style{FontWeight: core.FontWeightSemibold, Padding: core.Edges{Top: 6, Bottom: 4}}, colors.Faint, core.RoleHeader),
		core.View{Ref: card, Style: core.Style{Margin: core.Symmetric(0, -plainRowPad)}.Merge(s.CardStyle), StyleFunc: s.CardStyleFunc, Children: rows},
		text(s.Footer, s.FooterFunc, core.Style{Padding: core.Edges{Top: 6}}, colors.Muted, core.RoleNone),
	}}
}

// plainDivided is a section's child with a hairline under each row it renders, which the section's last row hides. ui.FormSection's own hairlines double where a Reveal shows nothing.
func plainDivided(colors ui.Colors, card *core.Ref, node core.Node) core.Node {
	return Divided(card, node, func(row core.Node) core.Node {
		row, inset := plainRow(row)
		return core.Group{row, core.View{Class: "last:hidden", Style: core.Style{Height: core.Pt(1), Margin: core.Edges{Left: inset, Right: plainRowPad}}, StyleFunc: theme.Filled(colors.Line)}}
	})
}

// plainRow is a section's row with its sides on the text edge, whatever padding a row that is not a FormRow gives itself, and where the hairline under it starts. A settings item wraps its row in a View of its own.
func plainRow(node core.Node) (core.Node, core.Points) {
	switch n := node.(type) {
	case FormRow:
		if n.Icon != nil || n.Leading != nil {
			return n, plainRowPad + max(plainRowIcon, n.LeadingWidth) + 10
		}
	case dragdrop.Target:
		row, inset := plainRow(n.View)
		n.View = row.(core.View)
		return n, inset
	case core.View:
		if pad := &n.Style.Padding; pad.Left != 0 || pad.Right != 0 {
			pad.Left, pad.Right = plainRowPad, plainRowPad
			return n, plainRowPad
		}
		if len(n.Children) == 1 {
			child, inset := plainRow(n.Children[0])
			n.Children = []core.Node{child}
			return n, inset
		}
	}
	return node, plainRowPad
}

// plainLimit is how much of a row's width what stands at its end may take.
func plainLimit(cx *core.Scope) core.Points {
	return core.Untracked(cx, func() core.Points { return cx.Env().Window().Width }) * .44
}

// plainBeside is a row with a detail and a field: the field stands at the end of the row, where every other control does, and under the text once the row is too narrow for both.
func plainBeside(cx *core.Scope, r FormRow, field resizable) core.Node {
	r.Style = core.Style{Wrap: core.NoWrap}.Merge(r.Style)
	r.Control = core.View{Class: "@max-[480px]:w-full!", Style: core.Style{Width: field.width()}, Children: []core.Node{field.across()}}
	row := ui.FormRow(r).Render(cx).(core.View)
	row.Class = "@max-[480px]:flex-col! @max-[480px]:items-stretch! @max-[480px]:gap-2! @max-[480px]:pb-2.5!"
	return core.View{Class: "@container", Style: core.Style{MinWidth: core.Pt(0)}, Children: []core.Node{row}}
}

// resizable is a field whose width a compact row decides, as rows on a phone have no room for the 200 points a Select takes by itself.
type resizable interface {
	// width is the field's own in a row with room for it.
	width() core.Length
	// across fills its container.
	across() core.Node
	// within is at most limit wide.
	within(limit core.Points) core.Node
}

func (s Select[T]) width() core.Length {
	if s.Style.Width == (core.Length{}) {
		return core.Pt(200)
	}
	return s.Style.Width
}

func (s Select[T]) across() core.Node {
	s.Style.Width = core.Pct(100)
	return s
}

func (s Select[T]) within(limit core.Points) core.Node {
	s.Style.Width = s.width()
	s.Style.MaxWidth = core.Pt(limit)
	return s
}

// Under is a row's control that a compact row shows under its text instead, across the row: a wide field or a line of buttons. Width is the control's own width in a wide window, the node's when zero.
type Under struct {
	Width core.Points
	Node  core.Node
}

func (u Under) Render(*core.Scope) core.Node {
	if u.Width == 0 {
		return u.Node
	}
	return core.View{Style: core.Style{Width: core.Pt(u.Width)}, Children: []core.Node{u.Node}}
}

func (u Under) named(words string, wordsFunc func() string) core.Node {
	u.Node = Named(u.Node, words, wordsFunc)
	return u
}

func (u Under) width() core.Length { return core.Pt(u.Width) }

func (u Under) across() core.Node {
	return core.View{Style: core.Style{Width: core.Pct(100)}, Children: []core.Node{u.Node}}
}

func (u Under) within(core.Points) core.Node { return u.across() }
