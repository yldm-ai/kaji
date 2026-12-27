package navigation

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTurnHaptic(t *testing.T) {
	var sh *Stack
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		sh = &Stack{app: &state.AppState{Scope: cx, SelectedSessionID: core.NewSignal(cx, "shown")}, phoneRoutes: core.NewSignalFunc(cx, []PhoneRoute{{Page: PhoneThread}}, nil)}
		return core.View{}
	}, nsgotest.Idiom(core.IdiomPhone))
	expect := func(what, session string, ev protocol.SessionStreamEventType, want core.Haptic) {
		t.Helper()
		var got core.Haptic
		app.Post(func() { got = sh.TurnHaptic(protocol.SessionStreamEvent{SessionID: session, Type: ev}) })
		app.Settle()
		if got != want {
			t.Errorf("%s: haptic %v, want %v", what, got, want)
		}
	}
	expect("the turn on screen", "shown", protocol.StreamTurnCompleted, core.HapticSuccess)
	expect("a failed turn", "shown", protocol.StreamTurnFailed, core.HapticError)
	expect("a stopped turn", "shown", protocol.StreamTurnCanceled, 0)
	expect("a turn elsewhere", "other", protocol.StreamTurnCompleted, 0)
	app.Post(func() { sh.phoneRoutes.Set([]PhoneRoute{{Page: PhoneThread}, {Page: PhoneContact}}) })
	expect("a page over the conversation", "shown", protocol.StreamTurnCompleted, 0)
}
