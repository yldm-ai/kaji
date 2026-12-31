package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A computer that is saved twice, by its pairing and by its address, is one to choose for the remote desktop.
func TestRemoteDesktopListsAComputerSavedTwiceOnce(t *testing.T) {
	phone, app := startPairingPhone(t)
	for _, tc := range []struct {
		name, active, current string
		address, paired       RemoteHostStatus
		want                  string
	}{
		{"it is the current one", "address", "s-studio", RemoteOnline, RemoteOnline, "address"},
		{"it is the current one by its pairing", "paired", "s-studio", RemoteOnline, RemoteOnline, "paired"},
		{"only its pairing answers", "laptop", "s-laptop", RemoteOffline, RemoteOnline, "paired"},
		{"only its address answers", "laptop", "s-laptop", RemoteOnline, RemoteOffline, "address"},
	} {
		app.Post(func() {
			phone.Hosts.Set([]HostEntry{{ID: "laptop", Name: "Laptop", ServerID: "s-laptop"}, {ID: "paired", Name: "Studio", ServerID: "s-studio"}, {ID: "address", Name: "10.0.0.2", ServerID: "s-studio"}})
			phone.ActiveHostID.Set(tc.active)
			phone.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: tc.current})
			phone.RemoteSessions.Set(map[string]RemoteHost{
				"laptop":  {ID: "laptop", ServerID: "s-laptop", Status: RemoteOnline},
				"address": {ID: "address", ServerID: "s-studio", Status: tc.address},
				"paired":  {ID: "paired", ServerID: "s-studio", Status: tc.paired},
			})
		})
		app.Settle()
		var got []string
		phone.Scope.Untrack(func() {
			for _, c := range phone.RemoteDesktop.Computers.List() {
				if c.Key == "s-studio" {
					got = append(got, c.Host.ID)
				}
			}
		})
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s: listed by %v, want only %s", tc.name, got, tc.want)
		}
	}
}
