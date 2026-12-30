package shell

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
	"slices"
)

var Client = focus.Client("Arena", lucide.Trophy, state.NavFleet, page)

func groups(all []protocol.Workspace) []screens.ArenaGroupView {
	var out []screens.ArenaGroupView
	index := map[string]int{}
	for _, w := range all {
		id := w.ArenaGroupID
		if id == "" || w.Archived {
			continue
		}
		i, ok := index[id]
		if !ok {
			i = len(out)
			index[id] = i
			out = append(out, screens.ArenaGroupView{GroupID: id, Prompt: w.ArenaPrompt})
		}
		out[i].Lanes = append(out[i].Lanes, w)
	}
	return out
}
func page(cx *core.Scope, a *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	list := func() []screens.ArenaGroupView { return groups(a.Workspaces.Get()) }
	launch := func() core.Node {
		return motion.Action{TestID: "arena-launch", Icon: lucide.Plus, TextFunc: func() string { return locales.FleetLaunchArena(cx) }, Variant: ui.ButtonPrimary, OnPress: func() { a.ArenaLauncherOpen.Set(true) }}
	}
	return core.Show{When: func() bool { return len(list()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Scroll{Style: ui.FillRest, Children: []core.Node{
			focus.Bar(theme.Textf(func() string { return locales.FleetArenaGroups(cx) }, 17, ui.Semibold, colors.Text), core.View{Style: ui.FillRest}, launch()),
			core.EachFunc(list, func(g screens.ArenaGroupView) string { return g.GroupID }, screens.EqualArenaGroupView, func(cx *core.Scope, g func() screens.ArenaGroupView, _ func() int) core.Node {
				return core.View{Style: core.Style{Margin: core.All(16), Padding: core.All(18), Gap: 16, CornerRadius: 14}, StyleFunc: theme.Filled(colors.Inset), Children: []core.Node{
					theme.Textf(func() string { return g().Prompt }, 16, ui.Semibold, colors.Text),
					core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 12}, Children: []core.Node{core.EachFunc(func() []protocol.Workspace { return g().Lanes }, func(w protocol.Workspace) string { return w.ID }, screens.EqualWorkspace, func(cx *core.Scope, item func() protocol.Workspace, _ func() int) core.Node {
						confirm := core.NewSignal(cx, false)
						reply := func() string {
							for _, s := range a.Sessions.Get() {
								if s.WorkspaceID == item().ID && s.LastAssistantText != "" {
									return s.LastAssistantText
								}
							}
							return ""
						}
						return core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(246), Gap: 10}, Children: []core.Node{
							screens.ArenaLaneCard(cx, a, item, func() bool { return false }, func() { confirm.Set(true) }),
							core.Show{When: func() bool { return reply() != "" }, Then: func(cx *core.Scope) core.Node {
								return core.Text{ContentFunc: reply, MaxLines: 6, Style: core.Style{FontSize: 13, LineHeight: 19, Padding: core.Symmetric(4, 10)}, StyleFunc: theme.Colored(colors.Muted)}
							}},
							motion.AlertDialog{TestID: "arena-merge-" + item().ID, Open: confirm.Get, OnOpenChange: func(open bool, _ base.Reason) { confirm.Set(open) },
								TitleFunc:       func() string { return locales.GitMergeIntoBase(cx, a.ProjectName(item().ProjectID)) },
								DescriptionFunc: func() string { return item().Title + " · " + item().Branch },
								Actions: []ui.AlertAction{
									{TestID: "arena-cancel-" + item().ID, TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { confirm.Set(false) }},
									{TestID: "arena-confirm-" + item().ID, TextFunc: func() string { return locales.GitMergeMenu(cx) }, OnPress: func() { confirm.Set(false); a.AdoptArenaWinner(item().ID, false) }},
								}},
						}}
					})}},
				}}
			}),
		}}
	}, Else: func(cx *core.Scope) core.Node {
		return focus.Empty(cx, func() string { return locales.FocusCompare(cx) }, core.Show{When: func() bool {
			return slices.ContainsFunc(a.Workspaces.Get(), func(w protocol.Workspace) bool { return !w.Archived })
		}, Then: func(*core.Scope) core.Node { return launch() }, Else: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "arena-new-workspace", Icon: lucide.FolderPlus, TextFunc: func() string { return locales.NewWorkspace(cx) }, Variant: ui.ButtonPrimary, OnPress: func() { a.NewWorkspaceOpen.Set(true) }}
		}})
	}}
}
