//go:build !js

package hosts

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/agents/browserauto"
	"github.com/yldm-ai/kaji/packages/daemon/agents/browsertools"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BrowserControl has a session hand a sign-in to the user, the user take the page over by themselves, and a payment wait for its approval: the small view says so over the conversation, no command reaches the page meanwhile, and each decision reaches the session.
func BrowserControl(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(signInPage))
	}))
	defer page.Close()
	d := fixture.StartTestDaemon(t)
	opts := []nsgotest.Option{nsgotest.Size(1280, 820), fixture.EnglishStorage(nil)}
	if fixture.Headless() {
		opts = append(opts, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, HasWebView: true}))
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, st)
	}, opts...)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	made, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Harbor tickets", InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Buy the tickets"}, InitialPrompt: "Buy the tickets while the build seems to hang forever"})
	if err != nil {
		t.Fatal(err)
	}
	ws := made.Workspace.ID
	fixture.WaitState(t, app, 10*time.Second, func() bool { return len(st.Workspaces.GetUntracked()) == 1 })
	app.Post(func() { st.SelectWorkspace(ws) })
	app.WaitFor("id:workspace-surface", 5*time.Second)
	fixture.WaitState(t, app, 15*time.Second, func() bool {
		a := st.Session(st.SelectedSessionID.GetUntracked())
		return a != nil && a.Status == protocol.SessionStatusRunning
	})
	session := fixture.ReadState(app, st.SelectedSessionID.GetUntracked)

	// Tool calls block until the browser or the user answers, so they run beside the UI.
	start := func(cmd protocol.BrowserAutomationCommand) chan protocol.BrowserAutomationResponse {
		ch := make(chan protocol.BrowserAutomationResponse, 1)
		go func() {
			ch <- d.ExecuteBrowserTool(ctx, browsertools.ExecuteInput{SessionID: session, WorkspaceID: ws, Command: cmd, Timeout: 50 * time.Second})
		}()
		return ch
	}
	answer := func(ch chan protocol.BrowserAutomationResponse) protocol.BrowserAutomationResponse {
		t.Helper()
		app.WaitUntil(20*time.Second, func() bool { return len(ch) > 0 })
		return <-ch
	}
	outcome := func(ch chan protocol.BrowserAutomationResponse, want string) {
		t.Helper()
		if res := answer(ch); !res.OK || res.Result.Outcome != want {
			t.Fatalf("the session hears %+v %+v, want %s", res.Result, res.Error, want)
		}
	}
	opened := answer(start(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab, URL: page.URL}))
	if !opened.OK {
		t.Fatalf("new tab: %+v", opened.Error)
	}
	tab := opened.Result.BrowserID
	refused := func(command, code string) {
		t.Helper()
		if res := answer(start(protocol.BrowserAutomationCommand{Command: command, BrowserID: tab})); res.OK || res.Error.Code != code {
			t.Fatalf("%s answers %+v, want %s", command, res, code)
		}
	}
	waitForUser := protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdWaitForUser, BrowserID: tab}

	asked := start(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdHandOver, BrowserID: tab, Text: "Sign in to Harbor tickets"})
	app.WaitFor("id:browser-mini-needs-you", 5*time.Second)
	app.Settle()
	app.Screenshot("browser-control/01-conversation")
	app.Press("id:browser-mini-open")
	app.WaitFor("id:browser-control >> text:Sign in to Harbor tickets", 5*time.Second)
	refused(protocol.BrowserCmdSnapshot, protocol.BrowserErrUserControl)
	app.Settle()
	app.Screenshot("browser-control/02-asked")
	app.Press("id:browser-give-back")
	outcome(asked, protocol.BrowserUserDone)
	app.WaitForGone("id:browser-control", 5*time.Second)

	app.Press("id:browser-take-over")
	app.WaitFor("id:browser-give-back", 5*time.Second)
	refused(protocol.BrowserCmdScreenshot, protocol.BrowserErrUserControl)
	app.Screenshot("browser-control/03-taken")
	waited := start(waitForUser)
	app.Press("id:browser-give-back")
	outcome(waited, protocol.BrowserUserDone)

	// What a page says about its payment needs a page that runs and is no server of the user's own, so the question comes from the state here.
	step := func() (held bool) {
		app.Post(func() {
			held = nil != st.Browser.AskToPay(protocol.BrowserAutomationRequest{SessionID: session, WorkspaceID: ws, Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdClick, BrowserID: tab}}, "https://tickets.example/checkout", browserauto.Payment{Host: "tickets.example", Label: "Place order", Amount: "$42.10"})
		})
		app.Settle()
		return held
	}
	pay := func() {
		t.Helper()
		if !step() {
			t.Fatal("the session pays without asking")
		}
		app.WaitFor("id:browser-control >> text:tickets.example", 5*time.Second)
	}
	pay()
	refused(protocol.BrowserCmdReload, protocol.BrowserErrApproval)
	app.Settle()
	app.Screenshot("browser-control/04-payment")
	waited = start(waitForUser)
	app.Press("id:browser-pay-approve")
	outcome(waited, protocol.BrowserUserApproved)
	app.WaitForGone("id:browser-control", 5*time.Second)
	if step() {
		t.Fatal("the approved payment is asked about again")
	}
	pay()
	if waited = start(waitForUser); !app.Exists("id:browser-take-over") {
		t.Fatal("the user cannot pay themselves")
	}
	app.Press("id:browser-decline")
	outcome(waited, protocol.BrowserUserDeclined)
}
