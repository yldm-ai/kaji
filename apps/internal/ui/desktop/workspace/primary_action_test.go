//go:build !js

package workspace

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/client"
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

// TestAFailedStepOpensInFull reads why a commit failed, of which the header shows the beginning only.
func TestAFailedStepOpensInFull(t *testing.T) {
	r := fakehost.Start(t, nil, func(cx *core.Scope, app *state.AppState) core.Node {
		open := core.NewSignal(cx, false)
		view := core.NewMemoFunc(cx, func() shipActionView { return shipActionView{} }, nil)
		return core.View{Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)}, Children: []core.Node{
			shipStatusText(cx, app, view, ui.ColorsOf(cx), open), shipOutputDialog(cx, app, open),
		}}
	})
	r.State.Workspaces.Set([]protocol.Workspace{{ID: "w", Cwd: "/w"}})
	r.State.SelectedWorkspaceID.Set("w")
	r.Settle()
	r.State.Ship.Run(state.ShipCommit, 5*time.Second, func(context.Context, *client.Client, protocol.Workspace, func(state.ShipStage)) (state.ShipResult, error) {
		return state.ShipResult{}, &protocol.CheckoutError{Code: protocol.CheckoutErrNoIdentity, Message: "no identity", Output: "Please tell me who you are."}
	})
	r.WaitFor("id:ship-error", 5*time.Second)
	r.Press("id:ship-error")
	r.WaitFor("id:ship-output-reason", 3*time.Second)
	if got := r.Find("id:ship-output-reason").Text; !strings.Contains(got, "git config --global user.email") {
		t.Errorf("the reason reads %q, which does not say how to set an email", got)
	}
	r.WaitFor("text:Please tell me who you are.", 3*time.Second)
}
