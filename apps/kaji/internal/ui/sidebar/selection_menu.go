package sidebar

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SelectionMenu is what can be done with all selected workspaces besides archiving them: pin, read state, topic and labels. face shows the menu's button.
func SelectionMenu(cx *core.Scope, app *state.AppState, face core.Node) core.Node {
	sh := app.Shell
	open := core.NewSignal(cx, false)
	return motion.Menu{
		TestID:       "btn-selection-more",
		LabelFunc:    func() string { return locales.NavMore(cx) },
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Face:         face,
		Children: []core.Node{
			motion.MenuItem{
				TestID: "selection-pin",
				TextFunc: func() string {
					if sh.SelectionPinned() {
						return locales.ActionUnpin(cx)
					}
					return locales.ActionPin(cx)
				},
				Icon:     lucide.Pin,
				OnSelect: sh.ToggleSelectionPin,
			},
			core.Show{When: func() bool { return len(sh.SelectionUnread()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{TestID: "selection-read", TextFunc: func() string { return locales.WorkspaceMarkRead(cx) }, Icon: lucide.CheckCheck, OnSelect: sh.MarkSelectionRead}
			}},
			core.Show{When: func() bool { return len(sh.SelectionRead()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{TestID: "selection-unread", TextFunc: func() string { return locales.WorkspaceMarkUnread(cx) }, Icon: lucide.CircleDot, OnSelect: sh.MarkSelectionUnread}
			}},
			shellkit.SelectionTopicMenu(cx, app),
			ui.MenuSeparator{},
			core.Each(app.Labels.Get, func(l protocol.WorkspaceLabel) string { return l.ID }, func(cx *core.Scope, item func() protocol.WorkspaceLabel, _ func() int) core.Node {
				id := core.Untracked(cx, item).ID
				return motion.MenuItem{
					TestID:          "selection-label-" + id,
					TextFunc:        func() string { return item().Name },
					Leading:         core.View{Style: core.Style{Width: core.Pt(11), Height: core.Pt(11), CornerRadius: 6, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style { return core.Style{Background: theme.IdentityFill(item().Color)} }},
					Checked:         func() bool { return sh.SelectionLabeled(id) },
					NoCloseOnSelect: true,
					OnSelect:        func() { sh.ToggleSelectionLabel(id) },
				}
			}),
			motion.MenuItem{TestID: "selection-labels-manage", TextFunc: func() string { return locales.SidebarManageLabels(cx) }, Icon: lucide.Tag, OnSelect: func() { app.LabelManagerOpen.Set(true) }},
		},
	}
}
