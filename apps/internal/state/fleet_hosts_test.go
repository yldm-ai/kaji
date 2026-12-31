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

// A computer that is saved twice, by its pairing and by its address, has one group with its work, and none while it is the current one.
func TestAComputerSavedTwiceHasOneGroup(t *testing.T) {
	phone, app := startPairingPhone(t)
	work := []protocol.Workspace{{ID: "w1", Title: "Voice call"}}
	list := func() (other, fleet []string, count int) {
		phone.Scope.Untrack(func() {
			for _, h := range phone.OtherHosts("") {
				other = append(other, h.ID)
			}
			for _, h := range phone.FleetHosts("") {
				fleet = append(fleet, h.ID)
			}
			count = phone.countFleetHosts()
		})
		return other, fleet, count
	}
	for _, tc := range []struct {
		name, current string
		address       RemoteHostStatus
		want          []string
	}{
		{"both answer", "s-laptop", RemoteOnline, []string{"address"}},
		{"one does not answer", "s-laptop", RemoteOffline, []string{"paired"}},
		{"it is the current one", "s-studio", RemoteOnline, nil},
	} {
		app.Post(func() {
			phone.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: tc.current})
			phone.RemoteWorkspaces.Set([]HostWorkspace{{HostID: "address", HostName: "10.0.0.2", Workspace: work[0]}, {HostID: "paired", HostName: "Studio", Workspace: work[0]}})
			phone.RemoteSessions.Set(map[string]RemoteHost{
				"address": {ID: "address", Name: "10.0.0.2", ServerID: "s-studio", Status: tc.address, Workspaces: work},
				"paired":  {ID: "paired", Name: "Studio", ServerID: "s-studio", Status: RemoteOnline, Workspaces: work},
			})
		})
		app.Settle()
		if other, fleet, count := list(); !slices.Equal(other, tc.want) || !slices.Equal(fleet, tc.want) || count != len(tc.want) {
			t.Errorf("%s: %v and in the fleet %v, counted %d, want %v", tc.name, other, fleet, count, tc.want)
		}
	}
}
