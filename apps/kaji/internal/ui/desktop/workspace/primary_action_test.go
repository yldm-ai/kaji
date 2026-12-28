//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestReturnOnCancelDoesNotPublish asks before a push that rewrites the remote and answers it with the keyboard.
func TestReturnOnCancelDoesNotPublish(t *testing.T) {
	var confirming *core.Signal[*state.ShipStep]
	ran := 0
	s := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app := state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		confirming = core.NewSignalFunc(cx, (*state.ShipStep)(nil), nil)
		method, anchor := core.NewSignal(cx, protocol.MergeMethodSquash), &core.Ref{}
		return core.View{Ref: anchor, Children: []core.Node{core.Show{When: func() bool { return confirming.Get() != nil }, Then: func(cx *core.Scope) core.Node {
			return shipConfirmLayer(cx, app, anchor, confirming, method, func() { ran++; confirming.Set(nil) }, func() string { return "PR" })
		}}}}
	}, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	ask := func() {
		confirming.Set(&state.ShipStep{Kind: state.ShipForcePush})
		s.WaitFor("id:ship-confirm-run", 3*time.Second)
		s.Settle()
	}
	ask()
	s.Focus("id:ship-confirm-cancel")
	s.Key("enter")
	s.WaitForGone("id:ship-confirm", 3*time.Second)
	if ran != 0 {
		t.Fatal("Return on Cancel went ahead")
	}
	ask()
	s.Key("enter")
	s.WaitForGone("id:ship-confirm", 3*time.Second)
	if ran != 1 {
		t.Fatalf("Return went ahead %d times, want once", ran)
	}
}
