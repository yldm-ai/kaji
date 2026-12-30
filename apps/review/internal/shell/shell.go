package shell

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/workspace"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

var Client = focus.Client("Review", lucide.GitPullRequest, state.NavPulls, page)

func page(cx *core.Scope, a *state.AppState) core.Node {
	local := core.NewSignal(cx, true)
	colors := ui.ColorsOf(cx)
	return core.View{Style: ui.FillRest, Children: []core.Node{
		focus.Bar(motion.Tabs[bool]{TestID: "review-scope", OptionsFunc: func() []ui.Option[bool] {
			return []ui.Option[bool]{{Value: true, Label: locales.FocusLocal(cx), TestID: "review-local"}, {Value: false, Label: locales.FocusPulls(cx), TestID: "review-pulls"}}
		}, Value: local.Get, OnChange: local.Set}, core.View{Style: ui.FillRest},
			core.Show{When: func() bool { return local.Get() && a.SelectedWorkspace() != nil }, Then: func(cx *core.Scope) core.Node { return workspace.PrimaryAction(cx, a) }}),
		core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: theme.Filled(colors.Line)},
		core.Show{When: local.Get, Then: func(cx *core.Scope) core.Node {
			return focus.Split(cx, focus.Workspaces(cx, a, func(id string) {
				cx.Batch(func() { a.SelectWorkspace(id); a.ActivePane.Set(state.PaneDiff); a.ActiveNav.Set(state.NavPulls) })
			}), core.Show{When: func() bool { return a.SelectedWorkspace() != nil }, Then: func(cx *core.Scope) core.Node {
				return core.Dynamic(func(cx *core.Scope) core.Node { _ = a.SelectedWorkspaceID.Get(); return workspace.ChangesPane(cx, a) })
			}, Else: func(cx *core.Scope) core.Node {
				return focus.Empty(cx, func() string { return locales.FocusChooseWorkspace(cx) })
			}})
		}, Else: func(cx *core.Scope) core.Node { return screens.PullRequestsScreen(cx, a) }},
	}}
}
