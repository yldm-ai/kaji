//go:build !js

package modals

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestDialogsTellComputersApart lists two computers of one name to move a session to and to share something with.
func TestDialogsTellComputersApart(t *testing.T) {
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true, InitialAppearance: "light"})
		return Root{App: st, OpenDesk: func(state.NavSection) {}}.Render(cx)
	}, nsgotest.Size(1000, 760), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Post(func() {
		st.Hosts.Set([]state.HostEntry{{ID: "a", Name: "studio", URL: "ws://10.0.0.1:6767/ws", ServerID: "server-a"}, {ID: "d", Name: "studio", URL: "ws://10.0.0.4:6767/ws", ServerID: "server-d"}, {ID: "e", Name: "attic", URL: "ws://10.0.0.5:6767/ws", ServerID: "server-e"}})
		st.HubHosts.Set([]protocol.ConnectedHost{{ID: "b", Name: "studio", URL: "http://10.0.0.2:6767", ServerID: "server-b", Status: "online"}, {ID: "c", Name: "laptop", URL: "http://10.0.0.3:6767", ServerID: "server-c", Status: "offline"}})
	})
	app.Post(func() { st.SessionMove.HostID.Set("b"); st.SessionMove.SessionID.Set("s") })
	app.WaitFor("id:session-move-dialog", 3*time.Second)
	app.Press("id:session-move-host")
	app.WaitFor("id:session-move-host-b", 3*time.Second)
	app.Settle()
	app.Screenshot("one-name/desktop-move")
	if !app.Exists("id:session-move-host-b >> text:/10.0.0.2:6767/") {
		t.Errorf("two computers of one name look the same: %q", app.Texts())
	}
	if !app.Exists("id:session-move-host-c") || app.Exists("id:session-move-host-c >> text:/10.0.0.3/") {
		t.Error("the only laptop shows its address, or is not listed")
	}
	app.Key("Escape")
	app.Post(st.SessionMove.Close)
	app.WaitForGone("id:session-move-dialog", 3*time.Second)

	app.Post(func() { st.Shares.Receive([]core.SharedItem{{Text: "The login page crashes"}}) })
	app.WaitFor("id:share-target-dialog", 3*time.Second)
	app.Press("id:share-host")
	app.WaitFor("id:share-host-d", 3*time.Second)
	app.Settle()
	app.Screenshot("one-name/desktop-share")
	if !app.Exists("id:share-host-d >> text:/10.0.0.4:6767/") {
		t.Errorf("two computers of one name look the same: %q", app.Texts())
	}
	if !app.Exists("id:share-host-e") || app.Exists("id:share-host-e >> text:/10.0.0.5/") {
		t.Error("the only attic shows its address, or is not listed")
	}
}
