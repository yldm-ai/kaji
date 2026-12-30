//go:build !js

package state

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startFleetPhone is a phone connected to computer "entry".
func startFleetPhone(t *testing.T, saved ...HostEntry) (*nsgotest.App, *AppState) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Idiom(core.IdiomPhone))
	app.Post(func() {
		s.Hosts.Set(append([]HostEntry{{ID: "srv-entry", Name: "Entry", URL: "ws://192.168.1.20:6767/ws"}}, saved...))
		s.ActiveHostID.Set("srv-entry")
		s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "srv-entry"})
		s.ConnStatus.Set("connected")
	})
	app.Settle()
	return app, s
}

// onlineCounts are the computers online in the header and in the list of computers, and how many the list has.
func onlineCounts(s *AppState) (header, list, all int) {
	header = core.Untracked(s.Scope, s.OnlineComputers)
	nodes := core.Untracked(s.Scope, s.Nodes.List)
	for _, n := range nodes {
		if n.Online {
			list++
		}
	}
	return header, list, len(nodes)
}

// A worker that the control computer reaches and that reaches nobody itself lists the fleet as it is, but passes no request on. Its word counts, not the requests that fail.
func TestAnEntryThatPassesNothingOnShowsTheWholeFleetOnline(t *testing.T) {
	app, s := startFleetPhone(t)
	hubs := []protocol.ConnectedHost{{ID: "host-pro", Name: "macbook-pro", ServerID: "srv-pro", Status: "offline"}, {ID: "host-black", Name: "blackmac", ServerID: "srv-black", Status: "offline"}}
	for i := range 10 {
		hubs = append(hubs, protocol.ConnectedHost{ID: fmt.Sprint("host-", i), Name: fmt.Sprint("computer-", i), ServerID: fmt.Sprint("srv-", i), Status: "online"})
	}
	app.Post(func() { s.HubHosts.Set(hubs) })
	app.Settle()
	app.Post(func() {
		for i := range 10 {
			s.updateRemoteHost(fmt.Sprint("host-", i), func(h *RemoteHost) {
				h.Status = remoteHostStatus(errors.New("connected host is not online: only the control computer reaches it"), h.Fetched, s.Scope.Now())
			})
		}
	})
	app.FastForward(2 * remoteSessionsStaleAfter)
	if header, list, all := onlineCounts(s); header != 11 || list != 11 || all != 13 {
		t.Fatalf("%d online in the header, %d of %d in the list, want 11 and 11 of 13", header, list, all)
	}
	// The daemon still has the last word: a link that it calls down is offline after the usual time.
	app.Post(func() {
		down := append([]protocol.ConnectedHost(nil), hubs...)
		down[2].Status = "offline"
		s.HubHosts.Set(down)
	})
	app.Settle()
	app.FastForward(regainGrace + 2*remoteSessionsTick)
	if header, list, _ := onlineCounts(s); header != 10 || list != 10 {
		t.Fatalf("after one went away %d online in the header and %d in the list, want 10", header, list)
	}
}

// A computer that the phone is paired with, and cannot dial itself, counts once and as online while the entry reaches it.
func TestAPairedComputerOnlyTheEntryReachesIsOnline(t *testing.T) {
	app, s := startFleetPhone(t, HostEntry{ID: "srv-studio", Name: "Studio", URL: "ws://192.168.1.21:6767/ws"})
	app.Post(func() {
		s.RemoteSessions.Set(map[string]RemoteHost{"srv-studio": {ID: "srv-studio", Name: "Studio", ServerID: "srv-studio", Status: RemoteOffline, Lost: s.Scope.Now().Add(-time.Hour)}})
		s.HubHosts.Set([]protocol.ConnectedHost{{ID: "host-studio", Name: "studio", ServerID: "srv-studio", Status: "online"}})
	})
	app.Settle()
	if header, list, all := onlineCounts(s); header != 2 || list != 2 || all != 2 {
		t.Fatalf("%d online in the header, %d of %d in the list, want 2 and 2 of 2", header, list, all)
	}
	app.Post(func() {
		s.HubHosts.Set([]protocol.ConnectedHost{{ID: "host-studio", Name: "studio", ServerID: "srv-studio", Status: "error"}})
	})
	app.Settle()
	if header, list, all := onlineCounts(s); header != 1 || list != 1 || all != 2 {
		t.Fatalf("with the link gone %d online in the header, %d of %d in the list, want 1 and 1 of 2", header, list, all)
	}
}

// The active computer can have lost its way to one that the entry reaches.
func TestTheEntrysWordCountsForAComputerTheActiveOneLost(t *testing.T) {
	app, s := startFleetPhone(t)
	app.Post(func() {
		s.HubHosts.Set([]protocol.ConnectedHost{
			{ID: "host-a", Name: "a", ServerID: "srv-a", Status: "offline"},
			{ID: "host-b", Name: "b", ServerID: "srv-b", Status: "online"},
			{ID: "host-c", Name: "c", ServerID: "srv-c", Status: "offline"},
			{ID: "host-d", Name: "d", ServerID: "srv-d", Status: "offline", Disabled: true},
		})
		s.entryLinks.Set([]protocol.ConnectedHost{
			{ID: "cloud-a", Name: "a", ServerID: "srv-a", Status: "online"},
			{ID: "cloud-b", Name: "b", ServerID: "srv-b", Status: "offline"},
			{ID: "cloud-c", Name: "c", ServerID: "srv-c", Status: "offline"},
			{ID: "cloud-d", Name: "d", ServerID: "srv-d", Status: "online"},
		})
	})
	app.Settle()
	got := map[string]string{}
	for _, h := range core.Untracked(s.Scope, s.linkedHosts) {
		got[h.ID] = h.Status
	}
	want := map[string]string{"cloud-a": "online", "host-b": "online", "host-c": "offline", "host-d": "offline"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("linked computers %v, want %v", got, want)
	}
}
