package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A phone that is paired with a Studio and shows a laptop lists the work of both and of the cloud node that only the laptop leads to, each computer once.
func TestFleetHostsListsLinkedComputersOnce(t *testing.T) {
	phone, app := startPairingPhone(t)
	ws := func(id, title string) protocol.Workspace { return protocol.Workspace{ID: id, Title: title} }
	names := func(query string) (out []string) {
		for _, h := range core.Untracked(phone.Scope, func() []HostGroup { return phone.FleetHosts(query) }) {
			for _, w := range h.Workspaces {
				out = append(out, h.ID+"/"+w.Workspace.ID)
			}
			if len(h.Workspaces) == 0 {
				out = append(out, h.ID)
			}
		}
		return out
	}
	set := func(studio RemoteHostStatus) {
		app.Post(func() {
			phone.RemoteWorkspaces.Set([]HostWorkspace{{HostID: "studio", HostName: "Studio", Workspace: ws("w1", "Voice call")}})
			phone.RemoteSessions.Set(map[string]RemoteHost{
				"studio":      {ID: "studio", Name: "Studio", ServerID: "s-studio", Status: studio, Workspaces: []protocol.Workspace{ws("w1", "Voice call")}},
				"link-studio": {ID: "link-studio", Name: "Studio", ServerID: "s-studio", Hub: true, Status: RemoteOnline, Workspaces: []protocol.Workspace{ws("w1", "Voice call")}},
				"node":        {ID: "node", Name: "Node", ServerID: "s-node", Hub: true, Status: RemoteOnline, Workspaces: []protocol.Workspace{ws("w2", "Glass"), {ID: "old", Archived: true}}},
				"spare":       {ID: "spare", Name: "Spare", ServerID: "s-spare", Hub: true, Status: RemoteOnline},
				"gone":        {ID: "gone", Name: "Gone", ServerID: "s-gone", Hub: true, Status: RemoteOffline},
			})
		})
		app.Settle()
	}
	set(RemoteOnline)
	if got, want := names(""), []string{"node/w2", "spare", "studio/w1"}; !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v", got, want)
	}
	if got, want := names("glass"), []string{"node/w2"}; !slices.Equal(got, want) {
		t.Errorf("the filter leaves %v, want %v", got, want)
	}
	// The way to the Studio itself is lost, and the laptop still leads there.
	set(RemoteOffline)
	if got, want := names(""), []string{"node/w2", "spare", "link-studio/w1"}; !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v", got, want)
	}
}
