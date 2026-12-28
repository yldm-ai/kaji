package thread

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pagesRead says under the reply that ended a turn how many web pages the turn read, and opens the list of them. Each is a link that shows the address it leads to.
func (t *phoneThread) pagesRead(cx *core.Scope, row func() protocol.TimelineRow) core.Node {
	app, colors := t.App, t.colors
	pages := workspace.NewTurnPages(cx, app, t.SessionID, row)
	return core.Show{When: func() bool { return len(pages()) > 0 }, Then: func(cx *core.Scope) core.Node {
		open := core.NewSignal(cx, false)
		count := func() string { return locales.ChatPagesRead(cx, len(pages())) }
		line := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(phone.Target), MaxWidth: core.Pct(100)}
		return core.View{Style: core.Style{AlignItems: core.AlignStart, MinWidth: core.Pt(0)}, Children: []core.Node{
			base.Button{TestID: "reply-pages", LabelFunc: count, Expanded: open.Get, OnPress: func(core.PressEvent) { open.Set(!open.GetUntracked()) }, Style: line, StyleFunc: phone.Pressed(cx), Children: []core.Node{
				theme.Icon(lucide.Globe, 16, colors.Muted), phone.Label(count, phone.TypeMeta, colors.Muted, 1),
				core.Show{When: open.Get, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.ChevronDown, 16, colors.Faint) }, Else: func(*core.Scope) core.Node { return theme.Icon(lucide.ChevronRight, 16, colors.Faint) }},
			}},
			core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "reply-pages-list", Style: core.Style{MaxWidth: core.Pct(100), Padding: core.Edges{Left: 24}}, Children: []core.Node{
					core.Each(pages, func(p string) string { return p }, func(cx *core.Scope, item func() string, _ func() int) core.Node {
						page := core.Untracked(cx, item)
						return base.Button{TestID: "reply-page", Label: page, Role: core.RoleLink, OnPress: func(core.PressEvent) { app.OpenWebLink(page) }, Style: line, StyleFunc: phone.Pressed(cx), Children: []core.Node{
							phone.Label(func() string { return page }, phone.TypeMeta.Merge(phone.Grow), colors.AccentText, 3),
						}}
					}),
				}}
			}},
		}}
	}}
}
