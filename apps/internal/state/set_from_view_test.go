//go:build !js && !ios && !android

package state

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSignInPortClosesAfterItsQuestion opens a sign-in from the question's button, which goes with the question: the port that carries the page back closes all the same once its time is over.
func TestSignInPortClosesAfterItsQuestion(t *testing.T) {
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return core.Show{When: func() bool { return s.SignInLink.Get() != nil }, Then: func(cx *core.Scope) core.Node {
			return ui.Button{TestID: "open", Text: "Open", OnPress: func() { s.OpenSignIn(false) }}
		}}
	}, nsgotest.Size(600, 400), nsgotest.Idiom(core.IdiomDesktop))
	port := freePort(t)
	app.Post(func() {
		s.SignInLink.Set(&SignInLink{URL: signInPage(port), Port: port, port: port, host: s.forwardHost(), dest: "127.0.0.1"})
	})
	app.Press("id:open")
	if app.Exists("id:open") || len(s.Browser.returns) != 1 {
		t.Fatalf("%d ports are open", len(s.Browser.returns))
	}
	app.FastForward(returnTime + time.Second)
	if n := len(s.Browser.returns); n != 0 {
		t.Fatalf("%d ports are open after their time", n)
	}
	waitClosed(t, app, fmt.Sprintf("http://127.0.0.1:%d/", port))
}

// TestRestoringIsSaidAfterItsNotice takes an archiving back from the notice about it, which goes at the press, on a host that takes long.
func TestRestoringIsSaidAfterItsNotice(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.hold(protocol.MsgUndoArchiveReq)
	app.Post(func() {
		s.Workspaces.Set([]protocol.Workspace{{ID: "a", Title: "Attic", Archived: true}})
		s.Toasts.Show(ui.ToastContent{ID: "archived", Title: "Archived", Action: "Undo", OnAction: func() { s.UnarchiveWorkspace("a") }})
	})
	app.WaitFor("text:Undo", 5*time.Second)
	app.Press("text:Undo")
	app.WaitForGone("text:Undo", 5*time.Second)
	app.WaitFor("text:"+core.Untracked(s.Scope, func() string { return locales.WorkspaceRestoring(s.Scope, "Attic") }), 5*time.Second)
}

// TestPickedSimulatorIsLookedAtAgain picks a simulator that runs and has no picture yet from a list that closes at the press: the app goes on asking for the picture.
func TestPickedSimulatorIsLookedAtAgain(t *testing.T) {
	var s *AppState
	var picker *core.Signal[bool]
	sim := protocol.RemoteSimulator{ID: "sim", Name: "Phone", State: protocol.RemoteSimulatorOn}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		picker = core.NewSignal(cx, true)
		return core.Show{When: picker.Get, Then: func(cx *core.Scope) core.Node {
			return ui.Button{TestID: "sim", Text: "Phone", OnPress: func() {
				picker.Set(false)
				s.RemoteDesktop.Simulators.Open(sim)
			}}
		}}
	}, nsgotest.Size(600, 400), nsgotest.Idiom(core.IdiomDesktop))
	sims := s.RemoteDesktop.Simulators
	app.Post(func() {
		s.RemoteDesktop.Open.Set(true)
		sims.List.Set([]protocol.RemoteSimulator{sim})
	})
	app.Press("id:sim")
	app.Settle()
	if sims.next == nil || app.Exists("id:sim") {
		t.Fatal("the simulator is not waited for")
	}
	app.FastForward(simulatorCheck + time.Second)
	// Without a connection the question ends here, which is how it shows.
	if sims.Loaded.GetUntracked() {
		t.Fatal("nothing asks for the picture of the picked simulator")
	}
}
