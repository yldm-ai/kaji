//go:build !js

package hostview

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

// TestLabelsTellComputersApart has names that one computer has, that two have, and one computer that is saved here and linked to the daemon.
func TestLabelsTellComputersApart(t *testing.T) {
	saved := state.HostEntry{ID: "a", Name: "studio", URL: "ws://10.0.0.1:6767/ws", ServerID: "server-a"}
	same := protocol.ConnectedHost{ID: "link-a", Name: "studio", URL: "http://10.0.0.1:6767", ServerID: "server-a", Status: "online"}
	other := protocol.ConnectedHost{ID: "b", Name: "studio", URL: "http://10.0.0.2:6767", ServerID: "server-b", Status: "online"}
	single := protocol.ConnectedHost{ID: "c", Name: "laptop", URL: "http://10.0.0.3:6767", ServerID: "server-c", Status: "online"}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.View{}
	})
	check := func(when, want string, label func() string) {
		t.Helper()
		if got := core.Untracked(st.Scope, label); got != want {
			t.Errorf("%s: %q, want %q", when, got, want)
		}
	}
	show := func(hubs ...protocol.ConnectedHost) {
		st.Hosts.Set([]state.HostEntry{saved})
		st.HubHosts.Set(hubs)
		app.Settle()
	}
	show(same, single)
	check("saved, and linked under another ID", "studio", func() string { return Label(st, saved) })
	check("linked, and saved under another ID", "studio", func() string { return LinkedLabel(st, same) })
	check("the only one of its name", "laptop", func() string { return LinkedLabel(st, single) })
	show(same, other, single)
	check("saved, beside another studio", "studio · 10.0.0.1:6767", func() string { return Label(st, saved) })
	check("saved and linked, beside another studio", "studio · 10.0.0.1:6767", func() string { return LinkedLabel(st, same) })
	check("linked, beside another studio", "studio · 10.0.0.2:6767", func() string { return LinkedLabel(st, other) })
	check("the only laptop", "laptop", func() string { return LinkedLabel(st, single) })
	check("proposed", "studio · 10.0.0.2:6767", func() string {
		return ProposedLabel(st, protocol.SessionMoveProposal{HostID: "b", HostName: "studio"})
	})
	check("proposed, but not linked any more", "attic", func() string {
		return ProposedLabel(st, protocol.SessionMoveProposal{HostID: "gone", HostName: "attic"})
	})
}
