//go:build !js && !ios && !android

package state

import (
	"encoding/base64"
	"fmt"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startFleetOf19 is a phone on "srv-entry", which is linked to 18 computers that are all online.
func startFleetOf19(t *testing.T, saved ...HostEntry) (*nsgotest.App, *AppState) {
	t.Helper()
	app, s := startFleetPhone(t, saved...)
	app.Post(func() { s.HubHosts.Set(fleetLinks("cloud-", "srv-entry", "online")) })
	app.Settle()
	return app, s
}

// fleetLinks is what computer self of the 19 lists: the 18 others with status. Each daemon has IDs of its own for them.
func fleetLinks(prefix, self, status string) []protocol.ConnectedHost {
	var out []protocol.ConnectedHost
	for i := range 19 {
		server := fmt.Sprint("srv-", i)
		if i == 18 {
			server = "srv-entry"
		}
		if server != self {
			out = append(out, protocol.ConnectedHost{ID: prefix + server, Name: "computer " + server, ServerID: server, Status: status})
		}
	}
	return out
}

// The phone goes to another computer of the fleet when its own is slow to answer. The others are no less online for that.
func TestTheCountStaysWhenThePhoneEntersByAnotherComputer(t *testing.T) {
	// It takes connections and says nothing, so the dial lasts longer than the test.
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	app, s := startFleetOf19(t)
	settle := app.Settle
	var headers, lists []int
	note := func() {
		header, list, _ := onlineCounts(s)
		if !slices.Contains(headers, header) {
			headers = append(headers, header)
		}
		if !slices.Contains(lists, list) {
			lists = append(lists, list)
		}
	}
	s.Scope.Post(func() {
		s.Scope.Effect(func() {
			s.OnlineComputers()
			s.Nodes.List()
			// Once all that follows from the change is done, as when a frame is drawn.
			s.Scope.Post(note)
		})
	})
	settle()
	way, ok := fleetEntry{ServerID: "srv-3", Name: "computer srv-3", Addresses: "ws://" + silent.Addr().String() + "/ws", Key: base64.StdEncoding.EncodeToString(make([]byte, 32))}.host(s.Hosts.GetUntracked()[0])
	if !ok {
		t.Fatal("the entry has no usable address")
	}
	s.Scope.Post(func() {
		s.ConnStatus.Set("connecting")
		s.enterBy(way, s.Hosts.GetUntracked()[0], "srv-entry")
	})
	for core.Untracked(s.Scope, s.ActiveHostID.Get) != "srv-3" {
		settle()
	}
	settle()
	if s.HubHosts.GetUntracked() != nil {
		t.Fatal("the links of the computer that the app left count as those of the next one")
	}
	for _, h := range s.RemoteSessions.GetUntracked() {
		if h.connected() || h.Hub && core.Untracked(s.Scope, func() bool { return s.asks(h) }) {
			t.Fatalf("a request could go to %s before the next computer has listed it", h.ID)
		}
	}
	// A dial to a busy computer outlasts silentGrace.
	app.FastForward(2 * silentGrace)
	// The next one has just started and still opens its links.
	for _, status := range []string{"connecting", "online"} {
		s.Scope.Post(func() {
			s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "srv-3"})
			s.ConnStatus.Set("connected")
			s.HubHosts.Set(fleetLinks("host-", "srv-3", status))
		})
		settle()
	}
	if !slices.Equal(headers, []int{19}) || !slices.Equal(lists, []int{19}) {
		t.Fatalf("the header counted %v and the list %v, want 19 all the time", headers, lists)
	}
	if n := len(core.Untracked(s.Scope, s.Nodes.List)); n != 19 {
		t.Fatalf("%d computers in the list, want 19", n)
	}
}

// A computer of another fleet knows nothing of these.
func TestAnotherFleetTakesNoComputersAlong(t *testing.T) {
	app, s := startFleetOf19(t, HostEntry{ID: "srv-elsewhere", Name: "Elsewhere", URL: "ws://192.168.7.7:6767/ws"})
	s.Scope.Post(func() {
		s.swapHostLists("srv-elsewhere")
		s.ActiveHostID.Set("srv-elsewhere")
		s.ConnStatus.Set("connecting")
	})
	app.Settle()
	if n := len(core.Untracked(s.Scope, s.Nodes.List)); n != 2 {
		t.Fatalf("%d computers in the list, want the two saved ones", n)
	}
}

// What the next computer does not list is gone, and what it calls away for longer than a drop takes is offline.
func TestTheNextComputersWordCountsAfterTheSwitch(t *testing.T) {
	app, s := startFleetOf19(t)
	app.Post(func() {
		s.swapHostLists("srv-3")
		s.ActiveHostID.Set("srv-3")
		s.dialed.Set(HostEntry{ID: "srv-3"})
		s.entries.host = HostEntry{ID: "srv-3"}
		s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "srv-3"})
		s.ConnStatus.Set("connected")
		links := fleetLinks("host-", "srv-3", "online")
		links[0].Status = "offline"
		s.HubHosts.Set(links[:10])
	})
	app.Settle()
	app.FastForward(regainGrace + 2*remoteSessionsTick)
	// srv-3 and nine of its links; the entry is saved and not listed.
	if header, list, all := onlineCounts(s); header != 10 || list != 10 || all != 12 {
		t.Fatalf("%d online in the header, %d of %d in the list, want 10 and 10 of 12", header, list, all)
	}
}

// The computer that the app left has the usual time to come back when the next one loses its link to it, in the header and in the list alike.
func TestTheComputerLeftBehindDropsFromBothCountsAtOnce(t *testing.T) {
	app, s := startFleetOf19(t)
	links := func(status string) []protocol.ConnectedHost {
		list := fleetLinks("host-", "srv-3", "online")
		list[slices.IndexFunc(list, func(h protocol.ConnectedHost) bool { return h.ServerID == "srv-entry" })].Status = status
		return list
	}
	app.Post(func() {
		s.noteAnswered("srv-entry", "srv-entry")
		s.swapHostLists("srv-3")
		s.ActiveHostID.Set("srv-3")
		s.dialed.Set(HostEntry{ID: "srv-3"})
		s.entries.host = HostEntry{ID: "srv-3"}
		s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "srv-3"})
		s.ConnStatus.Set("connected")
		s.HubHosts.Set(links("online"))
	})
	app.Settle()
	app.FastForward(regainGrace + 2*remoteSessionsTick)
	for _, step := range []struct {
		status string
		wait   time.Duration
		want   int
	}{{"online", 0, 19}, {"offline", 0, 19}, {"offline", regainGrace + 2*remoteSessionsTick, 18}} {
		app.Post(func() { s.HubHosts.Set(links(step.status)) })
		app.Settle()
		app.FastForward(step.wait)
		if header, list, all := onlineCounts(s); header != step.want || list != step.want || all != 19 {
			t.Errorf("link %s for %s: %d online in the header, %d of %d in the list, want %d of 19 in both", step.status, step.wait, header, list, all, step.want)
		}
	}
}
