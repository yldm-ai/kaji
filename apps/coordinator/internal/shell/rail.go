package shell

import (
	"cmp"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func line(text func() string, color func() core.Color) core.Node {
	return core.Text{ContentFunc: text, MaxLines: 1, Style: core.Style{FontSize: 14, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(color)}
}

func row(cx *core.Scope, id string, title func() string, icon func() *core.SVG, selected func() bool, press func(), extra ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	tint := func() core.Color {
		if selected() {
			return colors.Accent()
		}
		return colors.Muted()
	}
	return motion.Button{TestID: id, LabelFunc: title, Selected: selected,
		Style: core.Style{Direction: core.Row, Height: core.Pt(38), AlignItems: core.AlignCenter, Padding: core.Symmetric(0, 10), Gap: 10, CornerRadius: 9, MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style {
			style := core.Style{Hover: &core.Style{Background: colors.Hover()}}
			if selected() {
				style.Background = colors.Hover()
			}
			return style
		}, OnPress: func(core.PressEvent) { press() },
		Children: append([]core.Node{theme.Icon(icon, 16, tint), line(title, colors.Text)}, extra...),
	}
}

func match(value, query string) bool {
	return strings.Contains(strings.ToLower(value), strings.ToLower(strings.TrimSpace(query)))
}

func (d *desk) sidebar(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	label := func() string { return locales.CoordinatorSearch(cx) }
	ws := func() string {
		if w := d.SelectedWorkspace(); w != nil {
			return cmp.Or(w.Title, w.Branch, locales.CoordinatorChooseWorkspace(cx))
		}
		return locales.CoordinatorChooseWorkspace(cx)
	}
	sides := func() []protocol.SessionSnapshot {
		list := d.SideChatsOf(d.mainID())
		q := d.query.Get()
		if q == "" {
			return list
		}
		var found []protocol.SessionSnapshot
		for _, a := range list {
			if match(a.Title, q) {
				found = append(found, a)
			}
		}
		return found
	}
	return core.View{Style: core.Style{Width: core.Pt(248), Padding: core.Symmetric(14, 12), Gap: 10, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: []core.Node{
		motion.Input{TestID: "coord-search", Value: d.query.Get, OnChange: d.query.Set, LabelFunc: label, PlaceholderFunc: label, Style: core.Style{Height: core.Pt(34)}},
		row(cx, "coord-main", func() string { return locales.CoordinatorMain(cx) }, lucide.MessagesSquare, func() bool { return !d.side() && !d.settings() }, func() {
			if d.SelectedWorkspace() == nil {
				d.choosing.Set(true)
				return
			}
			d.show(d.mainID())
		}),
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(0, 8), Height: core.Pt(28)}, Children: []core.Node{
			theme.Textf(func() string { return locales.SideChatsTitle(cx) }, 12, ui.Medium, colors.Muted),
			core.View{Style: ui.FillRest},
			motion.IconButton{TestID: "coord-new-side", Icon: lucide.Plus, Size: 27, LabelFunc: func() string { return locales.CoordinatorNewSide(cx) }, Disabled: func() bool { return d.mainID() == "" || d.settings() }, OnPress: func() { d.assigning.Set(true) }},
		}},
		core.Scroll{Style: ui.FillRest, Children: []core.Node{
			core.View{Style: core.Style{Gap: 3}, Children: []core.Node{
				core.EachFunc(sides, func(a protocol.SessionSnapshot) string { return a.ID }, workspace.EqualSessionSnapshot, func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
					id := item().ID
					return row(cx, "coord-side-"+id, func() string { return cmp.Or(item().Title, locales.CoordinatorNewSide(cx)) }, lucide.MessageSquare, func() bool { return d.SelectedSessionID.Get() == id && !d.settings() }, func() { d.show(id) },
						activity(cx, item))
				}),
				core.Show{When: func() bool { return d.query.Get() != "" && len(sides()) == 0 }, Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.CommandNoResults(cx) }, 13, ui.Regular, colors.Muted)
				}},
			}},
		}},
		core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} }},
		row(cx, "coord-choose", ws, lucide.Folder, func() bool { return d.choosing.Get() }, func() { d.choosing.Set(true) }, theme.Icon(lucide.ChevronsUpDown, 14, colors.Muted)),
		row(cx, "coord-settings", func() string { return locales.NavSettings(cx) }, lucide.Settings, d.settings, func() {
			if d.settings() {
				d.show("")
			} else {
				d.ActiveNav.Set(state.NavSettings)
			}
		}),
	}}
}

func activity(cx *core.Scope, item func() protocol.SessionSnapshot) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{When: func() bool { return item().AttentionRequired }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4}, StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} }}
	}, Else: func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool {
			return item().Status == protocol.SessionStatusRunning || item().Status == protocol.SessionStatusInitializing
		}, Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 11} }}
	}}
}
