package desktop

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A new window gets all it takes to reach the host on show, whichever way that is.
func TestNewWindowOpensOnTheActiveHost(t *testing.T) {
	local := state.HostEntry{ID: "local", URL: "ws://127.0.0.1:6767/ws", IsLocal: true}
	token := state.HostEntry{ID: "token", URL: "wss://studio.example/ws", Token: "secret"}
	ssh := state.HostEntry{ID: "ssh", Transport: state.HostTransportSSH, SSHTarget: "dev@studio.example", DaemonPort: 6767}
	cx := core.NewRoot(core.RootOptions{})
	app := &state.AppState{Hosts: core.NewSignalFunc(cx, []state.HostEntry{local, token, ssh}, nil), ActiveHostID: core.NewSignal(cx, ""), Cloudflare: &state.CloudflareState{}}
	for _, want := range []state.HostEntry{token, ssh} {
		app.ActiveHostID.Set(want.ID)
		if got := windowOptions(app); got.DaemonURL != local.URL || got.Host == nil || *got.Host != want {
			t.Errorf("%s: a new window opens with %+v on %+v", want.ID, got, got.Host)
		}
	}
	app.ActiveHostID.Set("local")
	if got := windowOptions(app); got.DaemonURL != local.URL || got.Host != nil {
		t.Errorf("a new window opens with %+v", got)
	}
}

// The world of Kaji Studio covers the console, whose page must not name the window then.
func TestWindowIsNamedAfterWhatItShows(t *testing.T) {
	var title string
	var app *state.AppState
	var visible *core.Signal[bool]
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		visible = core.NewSignal(cx, false)
		cx.Effect(func() { title = windowTitle(cx, app, "Kaji Studio", visible.Get) })
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	show := func(nav state.NavSection, console bool) string {
		ui.Post(func() {
			app.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Storefront"}})
			app.SelectedWorkspaceID.Set("ws-1")
			app.ActiveNav.Set(nav)
			visible.Set(console)
		})
		ui.Settle()
		return title
	}
	for _, c := range []struct {
		nav     state.NavSection
		console bool
		want    string
	}{
		{state.NavBotHub, false, "Kaji Studio"},
		{state.NavBotHub, true, "Bots — Kaji Studio"},
		{state.NavWorkspace, true, "Storefront — Kaji Studio"},
		{state.NavWorkspace, false, "Kaji Studio"},
		{state.NavHome, true, "Kaji Studio"},
	} {
		if got := show(c.nav, c.console); got != c.want {
			t.Errorf("%s with the console shown %v: the window is called %q, want %q", c.nav, c.console, got, c.want)
		}
	}
}
