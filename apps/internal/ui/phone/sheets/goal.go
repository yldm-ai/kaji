package sheets

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
)

// GoalSheet is goalDialog on a phone.
func GoalSheet(cx *core.Scope, form formdata.GoalForm) core.Node {
	soFar := func() string {
		if g := form.Current(); g != nil {
			return workspace.GoalProgress(cx, *g, form.App.HostTime(time.Now()))
		}
		return ""
	}
	return phone.Sheet{TestID: "goal-dialog", Open: form.Open, OnClose: form.App.LeaveGoalDialog, Title: func() string { return locales.GoalStatusActive(cx) }, Children: []core.Node{phone.Pad(12,
		phone.OrderField{TestID: "goal-objective", Multiline: true, Label: func() string { return locales.GoalObjective(cx) }, Hint: func() string { return locales.GoalObjectiveExample(cx) }, Value: form.Objective.Get, OnChange: form.Objective.Set},
		core.Show{When: form.App.GoalChecks, Then: func(cx *core.Scope) core.Node {
			return phone.OrderField{TestID: "goal-check", Mono: true, Label: func() string { return locales.ArenaCheck(cx) }, Hint: func() string { return locales.ArenaCheckPlaceholder(cx) }, Value: form.Check.Get, OnChange: form.Check.Set}
		}},
		phone.OrderField{TestID: "goal-turns", Number: true, Label: func() string { return locales.GoalMaxTurns(cx) }, Hint: func() string { return locales.GoalNoLimitHint(cx) }, Value: form.Turns.Get, OnChange: form.Turns.Set},
		phone.OrderField{TestID: "goal-tokens", Number: true, Label: func() string { return locales.GoalMaxTokens(cx) }, Hint: soFar, Value: form.Tokens.Get, OnChange: form.Tokens.Set},
		phone.Button{TestID: "goal-start", Kind: phone.Primary, Text: func() string { return form.Verb(cx) }, Disabled: func() bool { return !form.Ready() || !phone.Online(form.App) }, OnPress: form.Send},
	)}}
}
