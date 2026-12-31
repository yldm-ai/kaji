package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAMissedSessionLinkNamesItsOwnComputer lets links wait in vain while another computer is active: one to a linked computer that the user went back from, one to a saved computer that is away, and one to a computer that the app cannot tell, because it is not known or never answered.
func TestAMissedSessionLinkNamesItsOwnComputer(t *testing.T) {
	for server, want := range map[string]string{
		"server-linked": "Not found on Build box",
		"server-saved":  "Not found on Old laptop",
		"server-gone":   "Kaji cannot reach the computer of this link, or does not know it",
	} {
		t.Run(server, func(t *testing.T) {
			app, s, _ := startSurfaceApp(t)
			app.Post(func() {
				s.Hosts.Set([]HostEntry{{ID: "desk", Name: "Desk", ServerID: "server-desk"}, {ID: "host-1", Name: "Old laptop", Answered: "server-saved"}})
				s.ActiveHostID.Set("desk")
				s.dialed.Set(HostEntry{ID: "desk", Name: "Desk"})
				s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "server-desk"})
				s.HubHosts.Set([]protocol.ConnectedHost{{ID: "hub-1", Name: "Build box", ServerID: "server-linked", Status: "offline"}})
				s.OpenSessionDeepLink(SessionDeepLink{ServerID: server, SessionID: "s-1"})
			})
			if server == "server-linked" {
				app.WaitUntil(5*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "hub-1" })
				go s.ConnectHost(HostEntry{ID: "desk", Name: "Desk", URL: "ws://127.0.0.1:1/ws"})
				app.WaitUntil(5*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "desk" })
			}
			app.Settle()
			app.Advance(sessionLinkWait + time.Second)
			app.WaitFor("text:"+want, 5*time.Second)
		})
	}
}
