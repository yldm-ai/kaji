package review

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

type Review struct {
	local, choosing *core.Signal[bool]
	query           *core.Signal[string]
}

func New(cx *core.Scope, a *state.AppState) *Review {
	r := &Review{local: core.NewSignal(cx, true), choosing: core.NewSignal(cx, false), query: focus.WorkspaceQuery(cx, a)}
	cx.Effect(func() {
		_ = a.ActiveHostID.Get()
		r.choosing.Set(false)
	})
	return r
}

func (r *Review) Page(cx *core.Scope, a *state.AppState) core.Node {
	local, choosing, query := r.local, r.choosing, r.query
	colors := ui.ColorsOf(cx)
	reviewing := func() bool { return a.SelectedWorkspace() != nil && !choosing.Get() }
	choose := func(id string) {
		cx.Batch(func() {
			a.SelectWorkspace(id)
			a.ActivePane.Set(state.PaneDiff)
			a.ActiveNav.Set(state.NavPulls)
			choosing.Set(false)
		})
	}
	return core.View{Style: ui.FillRest, Children: []core.Node{
		focus.Bar(motion.Tabs[bool]{TestID: "review-scope", OptionsFunc: func() []ui.Option[bool] {
			return []ui.Option[bool]{{Value: true, Label: locales.FocusLocal(cx), TestID: "review-local"}, {Value: false, Label: locales.FocusPulls(cx), TestID: "review-pulls"}}
		}, Value: local.Get, OnChange: local.Set}, core.View{Style: ui.FillRest},
			core.Show{When: func() bool { return local.Get() && reviewing() }, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					motion.Action{TestID: "review-choose", Icon: lucide.GitBranch, Size: ui.SizeSmall, Variant: ui.ButtonGhost, TextFunc: func() string {
						if w := a.SelectedWorkspace(); w != nil {
							return a.WorkspaceChoice(*w)
						}
						return ""
					}, OnPress: func() { choosing.Set(true) }},
					workspace.PrimaryAction(cx, a),
				}
			}}),
		core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: theme.Filled(colors.Line)},
		core.Show{When: local.Get, Then: func(cx *core.Scope) core.Node {
			return core.Show{When: reviewing, Then: func(cx *core.Scope) core.Node {
				return core.Dynamic(func(cx *core.Scope) core.Node { _ = a.SelectedWorkspaceID.Get(); return workspace.ChangesPane(cx, a) })
			}, Else: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Width: core.Pct(100), MaxWidth: core.Pt(680), AlignSelf: core.AlignCenter, Padding: core.All(18)}, Children: []core.Node{
					focus.Bar(theme.Textf(func() string { return locales.FocusChooseWorkspace(cx) }, 18, ui.Semibold, colors.Text), core.View{Style: ui.FillRest}, core.Show{When: choosing.Get, Then: func(cx *core.Scope) core.Node {
						return motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, OnPress: func() { choosing.Set(false) }}
					}}),
					focus.Workspaces(cx, a, query, choose),
				}}
			}}
		}, Else: func(cx *core.Scope) core.Node { return screens.PullRequestsScreen(cx, a) }},
	}}
}
