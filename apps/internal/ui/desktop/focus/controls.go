package focus

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"strings"
)

func Bar(children ...core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(12, 16)}, Children: children}
}

func Split(cx *core.Scope, rail, body core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pt(278), MinHeight: core.Pt(0), Borders: core.Edges{Right: 1}}, StyleFunc: func() core.Style {
			return core.Style{BorderColors: core.EdgeColors{Right: colors.Line()}, Background: colors.Inset()}
		}, Children: []core.Node{rail}},
		core.View{Style: ui.FillRest, Children: []core.Node{body}},
	}}
}
func Empty(cx *core.Scope, label func() string, extra ...core.Node) core.Node {
	return core.View{Style: core.Style{FlexGrow: 1, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Padding: core.All(24), Gap: 14}, Children: append([]core.Node{theme.Textf(label, 15, ui.Medium, ui.ColorsOf(cx).Muted)}, extra...)}
}

func Search(cx *core.Scope, q *core.Signal[string]) core.Node {
	hint := func() string { return locales.FocusSearch(cx) }
	return motion.Input{TestID: "focus-search", Value: q.Get, OnChange: q.Set, PlaceholderFunc: hint, LabelFunc: hint, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Height: core.Pt(34)}}
}
func Matches(text, q string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(strings.TrimSpace(q)))
}

func Entry(cx *core.Scope, id string, icon func() *core.SVG, title, note func() string, selected func() bool, press func()) core.Node {
	c := ui.ColorsOf(cx)
	return core.View{TestID: id, Role: core.RoleButton, LabelFunc: title, OnPress: func(core.PressEvent) { press() }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(10, 12), Gap: 10, CornerRadius: 9}, StyleFunc: func() core.Style {
		if selected != nil && selected() {
			return core.Style{Background: c.Surface()}
		}
		return core.Style{Hover: &core.Style{Background: c.Surface()}}
	}, Children: []core.Node{theme.Icon(icon, 17, c.Accent), core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 3}, Children: []core.Node{
		core.Text{ContentFunc: title, MaxLines: 1, Style: core.Style{FontSize: 14, FontWeight: ui.Medium}, StyleFunc: theme.Colored(c.Text)},
		core.Show{When: func() bool { return note != nil && note() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.Text{ContentFunc: note, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(c.Muted)}
		}},
	}}}}
}

func ResetSessions(cx *core.Scope, id string, query *core.Signal[string], category *core.Signal[state.SessionCategory]) core.Node {
	return core.Show{When: func() bool { return query.Get() != "" || category.Get() != state.SessionsAll }, Then: func(cx *core.Scope) core.Node {
		return motion.IconButton{TestID: id, Icon: lucide.ListRestart, LabelFunc: func() string { return locales.FocusReset(cx) }, OnPress: func() {
			cx.Batch(func() { query.Set(""); category.Set(state.SessionsAll) })
		}}
	}}
}

func MissingSessions(cx *core.Scope, id string, l *state.SessionList) core.Node {
	return core.Show{When: func() bool { return len(l.Missing()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Text{TestID: id, ContentFunc: func() string { return locales.PhSessionsMissing(cx, strings.Join(l.Missing(), ", ")) }, Style: core.Style{FontSize: 13, Padding: core.Symmetric(4, 16)}, StyleFunc: func() core.Style { return core.Style{Color: theme.DotWarning(cx.Dark())} }}
	}}
}
