package workspace

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestRuleThatCannotBeStoredHasNotChanged writes a rule with no room left on the device, and one that changed meanwhile.
func TestRuleThatCannotBeStoredHasNotChanged(t *testing.T) {
	var st *state.AppState
	var edit *core.Signal[*state.ScopedRule]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.ProvideStorage("small", 64<<10)
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		edit = core.NewSignal[*state.ScopedRule](cx, nil)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{RuleEditor(cx, st, edit), ui.Toasts{Toaster: st.Toasts}}}
	}, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Storage(map[string]string{}), nsgotest.Secrets(map[string]string{}))
	app.Settle()
	changed := "text:" + locales.TaskRuleChanged(st.Scope)
	open := func(r state.ScopedRule) {
		t.Helper()
		app.Post(func() { edit.Set(&r) })
		app.Settle()
		app.Press("id:rule-editor-save")
		app.Settle()
		if edit.GetUntracked() == nil {
			t.Fatal("the rule was stored")
		}
	}
	open(state.ScopedRule{AppliedRule: protocol.AppliedRule{Scope: protocol.RuleScopeGlobal, Body: strings.Repeat("Say why. ", 10000)}})
	if app.Exists(changed) {
		t.Error("a new rule that found no room is said to have changed")
	}
	if !app.Exists("text:/storage is full/") {
		t.Error("nothing says that there is no room")
	}
	open(state.ScopedRule{AppliedRule: protocol.AppliedRule{ID: "gone", Version: 1, Scope: protocol.RuleScopeGlobal, Body: "Say why."}})
	if !app.Exists(changed) {
		t.Error("a rule that is gone is not said to have changed")
	}
}
