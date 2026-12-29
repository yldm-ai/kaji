package modals

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// goalDialog gives a session a goal with its check and limits, or changes them.
func goalDialog(cx *core.Scope, app *state.AppState) core.Node {
	form := formdata.NewGoalForm(cx, app)
	if s := sheetViews.Use(cx); s != nil {
		return s.Goal(cx, form)
	}
	limit := func(id string, label func() string, value *core.Signal[string], valid func() bool) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{formdata.ModalField(cx, label, "",
			motion.Input{TestID: id, Value: value.Get, OnChange: value.Set, LabelFunc: label, PlaceholderFunc: func() string { return locales.GoalNoLimit(cx) }, Invalid: func() bool { return !valid() }, OnSubmit: func(string) { form.Send() }})}}
	}
	return motion.Dialog{
		TestID:    "goal-dialog",
		Open:      form.Open,
		TitleFunc: func() string { return locales.GoalStatusActive(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.LeaveGoalDialog()
			}
		},
		Children: []core.Node{core.View{
			Style: core.Style{Gap: 12},
			Children: []core.Node{
				formdata.ModalField(cx, func() string { return locales.GoalObjective(cx) }, "",
					motion.Input{TestID: "goal-objective", Multiline: true, Value: form.Objective.Get, OnChange: form.Objective.Set, LabelFunc: func() string { return locales.GoalObjective(cx) }, PlaceholderFunc: func() string { return locales.GoalObjectiveExample(cx) }}),
				core.Show{When: app.GoalChecks, Then: func(cx *core.Scope) core.Node {
					label := func() string { return locales.ArenaCheck(cx) }
					return formdata.ModalField(cx, label, "",
						motion.Input{TestID: "goal-check", Value: form.Check.Get, OnChange: form.Check.Set, NoAutoCorrect: true, LabelFunc: label, PlaceholderFunc: func() string { return locales.ArenaCheckPlaceholder(cx) }, Invalid: func() bool { return !form.CheckValid() }, OnSubmit: func(string) { form.Send() }})
				}},
				core.View{Style: core.Style{Direction: core.Row, Gap: 12}, Children: []core.Node{
					limit("goal-turns", func() string { return locales.GoalMaxTurns(cx) }, form.Turns, form.TurnsValid),
					limit("goal-tokens", func() string { return locales.GoalMaxTokens(cx) }, form.Tokens, form.TokensValid),
				}},
				core.Show{When: func() bool { return form.Current() != nil }, Then: func(cx *core.Scope) core.Node {
					return core.Text{TestID: "goal-so-far", ContentFunc: func() string {
						if g := form.Current(); g != nil {
							return workspace.GoalProgress(cx, *g, time.Now())
						}
						return ""
					}, Style: core.Style{FontSize: 12}, StyleFunc: func() core.Style { return core.Style{Color: ui.ColorsOf(cx).Muted()} }}
				}},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
					Children: []core.Node{
						motion.Action{TestID: "goal-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: app.LeaveGoalDialog},
						motion.Action{TestID: "goal-start", TextFunc: func() string { return form.Verb(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, Disabled: func() bool { return !form.Ready() }, OnPress: form.Send},
					},
				},
			},
		}},
	}
}
