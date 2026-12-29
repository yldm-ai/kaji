package thread

import (
	"github.com/nsgo-dev/nsgo/core"
	reviewui "github.com/yldm-ai/kaji/apps/companion/internal/phone/review"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
)

// rulingSheet reviews the rule a message gave rise to. The form is made anew for each message and stays while the sheet closes.
func (t *phoneThread) rulingSheet(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		row := t.ruling.row.Get()
		var p state.RuleSuggestion
		ok := false
		if row.Item.Type != "" {
			cx.Untrack(func() { p, ok = workspace.SuggestionFor(t.App, t.SessionID(), row) })
		}
		if !ok {
			return core.Group(nil)
		}
		return reviewui.RuleSheet(cx, workspace.NewRuleForm(cx, t.App, p, t.ruling.close), t.ruling.open.Get)
	})
}
