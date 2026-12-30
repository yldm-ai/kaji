//go:build !js

package pages

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

// startHostPage mounts a page of a phone that has paired hosts and is connected to none.
func startHostPage(t *testing.T, hosts []state.HostEntry, page func(*core.Scope, *state.AppState) core.Node) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		navigation.Mount(s)
		s.Hosts.Set(hosts)
		return core.View{Style: phone.Fill, Children: []core.Node{page(cx, s)}}
	}, nsgotest.Size(320, 700), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()
	return app, s
}

// The current computer leads whatever its place in the list, and the others keep theirs.
func TestHostOrder(t *testing.T) {
	nodes := []state.Node{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	for current, want := range map[string]string{"": "abc", "a": "abc", "b": "bac", "c": "cab", "gone": "abc"} {
		got := ""
		for _, n := range hostOrder(nodes, current) {
			got += n.ID
		}
		if got != want {
			t.Errorf("with %q current the order is %s, not %s", current, got, want)
		}
	}
	if nodes[0].ID != "a" || nodes[1].ID != "b" || nodes[2].ID != "c" {
		t.Errorf("the order changed the list itself: %v", nodes)
	}
}

func TestCurrentTailscaleHostUsesDaemonNameAsTitle(t *testing.T) {
	app, s := startHostPage(t, []state.HostEntry{{
		ID: "srv", Name: "100.90.223.104", URL: "ws://100.90.223.104:6767/ws", Transport: protocol.SessionTransportTailscale,
	}}, PhoneHosts)
	app.Post(func() {
		s.ActiveHostID.Set("srv")
		s.ConnStatus.Set("connected")
		s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "srv", Hostname: "studio"})
	})
	app.Settle()
	app.Screenshot("hosts/current-friendly-name")
	if !app.Exists("id:host-card-srv >> text:/studio/") {
		t.Fatal("current host card does not show the daemon's friendly name")
	}
	if app.Exists("id:host-card-srv >> text:/^100\\.90\\.223\\.104$/") {
		t.Fatal("current host card uses the Tailscale IP as its title")
	}
}

func TestHostsTabCountsTheWholeLiveFleetBeforeDetailReads(t *testing.T) {
	app, s := startHostPage(t, []state.HostEntry{{ID: "entry", Name: "entry", URL: "ws://192.168.1.20:6767/ws"}}, PhoneHosts)
	app.Post(func() {
		s.ActiveHostID.Set("entry")
		s.ConnStatus.Set("connected")
		s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "server-entry"})
		hubs := make([]protocol.ConnectedHost, 10)
		for i := range hubs {
			hubs[i] = protocol.ConnectedHost{ID: "host-" + strconv.Itoa(i), Name: "host", ServerID: "server-" + strconv.Itoa(i), Status: "online"}
		}
		s.HubHosts.Set(hubs)
	})
	app.Settle()
	if !slices.Contains(app.Texts(), "11 of 11 online") {
		t.Fatalf("host count = %v", app.Texts())
	}
}

// Pulling to refresh over an unstable connection keeps the count: a computer leaves it only once its link or connection stayed away for longer than getting it back takes.
func TestHostsTabCountSurvivesShortDrops(t *testing.T) {
	app, s := startHostPage(t, []state.HostEntry{{ID: "entry", Name: "entry", URL: "ws://192.168.1.20:6767/ws"}}, PhoneHosts)
	link := func(status string) {
		app.Post(func() {
			s.HubHosts.Set([]protocol.ConnectedHost{
				// The daemon lists itself too, which is no second computer.
				{ID: "self", Name: "entry", ServerID: "server-entry", Status: "online"},
				{ID: "build", Name: "build", ServerID: "server-build", Status: status},
				{ID: "gone", Name: "gone", ServerID: "server-gone", Status: "offline"},
			})
		})
		app.Settle()
	}
	conn := func(status string) {
		app.Post(func() { s.ConnStatus.Set(status) })
		app.Settle()
	}
	counts := func(when, want string) {
		t.Helper()
		app.Post(s.Nodes.Refresh)
		app.Settle()
		if got := app.Find("id:hosts-online").Text; got != want {
			t.Fatalf("%s: %q, want %q", when, got, want)
		}
	}
	app.Post(func() {
		s.ActiveHostID.Set("entry")
		s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "server-entry"})
	})
	link("online")
	counts("before the first connection", "1 of 3 online")
	conn("connected")
	counts("connected", "2 of 3 online")

	for _, status := range []string{"offline", "connecting", "unknown", "online", "busy"} {
		link(status)
		counts("link "+status, "2 of 3 online")
	}
	app.FastForward(30 * time.Second)
	counts("a link that stays away", "1 of 3 online")
	link("online")
	counts("the link is back", "2 of 3 online")
	link("error")
	counts("a link that gave up", "1 of 3 online")
	link("online")

	for _, status := range []string{"connecting", "error", "connected", "error"} {
		conn(status)
		counts("connection "+status, "2 of 3 online")
	}
	app.FastForward(30 * time.Second)
	counts("a connection that stays away", "1 of 3 online")
}

func TestLoadTone(t *testing.T) {
	for _, tc := range []struct {
		cpu  []float64
		want phone.LoadTone
	}{{nil, phone.LoadCalm}, {[]float64{99, 20}, phone.LoadCalm}, {[]float64{75}, phone.LoadHigh}, {[]float64{90}, phone.LoadCritical}} {
		if got := loadTones[hostview.CPU(state.Node{CPU: tc.cpu}).Level()]; got != tc.want {
			t.Errorf("CPU %v has tone %v, not %v", tc.cpu, got, tc.want)
		}
	}
}

// A phone without a computer says what to do, and the same row stays at the end of the list later.
func TestHostsTabWithoutHosts(t *testing.T) {
	app, s := startHostPage(t, nil, PhoneHosts)
	if !app.Exists("id:hosts-empty") || app.Exists("id:hosts-online") {
		t.Fatal("the tab without computers does not say so")
	}
	app.Press("id:hosts-tab-add")
	if !core.Untracked(s.Scope, s.AddHostOpen.Get) {
		t.Fatal("the button does not add a computer")
	}
	app.Post(func() { s.Hosts.Set([]state.HostEntry{{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}}) })
	app.Settle()
	if app.Exists("id:hosts-empty") || !app.Exists("id:host-card-a") || !app.Exists("id:hosts-tab-add") {
		t.Fatal("the tab does not follow the list of computers")
	}
}

// The page of a computer that is removed while it shows says so, and offers nothing that would fail.
func TestHostPageOfRemovedHost(t *testing.T) {
	app, s := startHostPage(t, []state.HostEntry{{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}}, func(cx *core.Scope, s *state.AppState) core.Node {
		return PhoneHostPage(cx, s, "a")
	})
	app.Post(func() { navigation.Of(s.Shell).OpenPhoneDetail(navigation.PhoneHost, "a") })
	app.Settle()
	if !app.Exists("id:host-settings") {
		t.Fatal("the page of another paired computer does not lead to its settings")
	}
	app.Post(func() { s.Hosts.Set(nil) })
	app.Settle()
	if !app.Exists("id:host-gone") || app.Exists("id:host-start") || app.Exists("id:host-settings") {
		t.Fatal("the page does not say that its computer is gone")
	}
	if !app.Exists("id:host-page >> text:studio") {
		t.Fatal("the page forgot the name of its computer")
	}
}

// A paired computer shows its address beside one of the same name that the phone reaches through another computer.
func TestAPairedHostIsToldApartFromALinkedOneOnItsCard(t *testing.T) {
	app, s := startHostPage(t, []state.HostEntry{{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}}, PhoneHosts)
	const address = "id:host-card-a >> text:/192.168.1.20:6767/"
	if app.Exists(address) {
		t.Error("the only computer called studio shows its address")
	}
	app.Post(func() {
		s.HubHosts.Set([]protocol.ConnectedHost{{ID: "b", Name: "studio", ServerID: "server-b", Status: "online"}})
	})
	app.Settle()
	app.Find("id:host-card-b")
	if !app.Exists(address) {
		t.Error("two computers called studio look the same")
	}
}

// Two computers of the same name that the phone reaches through another computer show the addresses that one has for them, and never the password of a private network's server.
func TestLinkedHostsOfOneNameAreToldApart(t *testing.T) {
	app, s := startHostPage(t, []state.HostEntry{{ID: "a", Name: "laptop", URL: "ws://192.168.1.20:6767/ws"}}, PhoneHosts)
	link := func(id, url string) protocol.ConnectedHost {
		return protocol.ConnectedHost{ID: id, Name: "studio", URL: url, ServerID: "server-" + id, Status: "online"}
	}
	first := link("b", "http://100.64.0.2:6767")
	app.Post(func() { s.HubHosts.Set([]protocol.ConnectedHost{first}) })
	app.Settle()
	if app.Find("id:host-card-b"); app.Exists("id:host-card-b >> text:/100.64.0.2/") {
		t.Error("the only computer called studio shows its address")
	}
	private := anytls.Target{Server: "gate.example.com:443", Password: "hidden-word", Daemon: "10.0.0.7:6767"}
	app.Post(func() {
		s.HubHosts.Set([]protocol.ConnectedHost{first, link("c", "http://100.64.0.3:6767"), link("d", private.URI())})
	})
	app.Settle()
	for id, address := range map[string]string{"b": "100.64.0.2:6767", "c": "100.64.0.3:6767", "d": "10.0.0.7:6767"} {
		if !app.Exists("id:host-card-" + id + " >> text:/" + address + "/") {
			t.Errorf("the card of %s does not show %s", id, address)
		}
	}
	for _, text := range app.Texts() {
		if strings.Contains(text, private.Password) {
			t.Errorf("a password is on the screen: %q", text)
		}
	}
}
