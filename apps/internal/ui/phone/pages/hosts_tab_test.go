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

// Containers without a name of their own all have the same title, so each says its address.
func TestComputersWithoutANameSayTheirAddress(t *testing.T) {
	app, _ := startHostPage(t, []state.HostEntry{
		{ID: "one", Name: "0a1b2c3d4e5f", URL: "ws://100.64.0.1:6767/ws", Transport: protocol.SessionTransportTailscale},
		{ID: "two", Name: "100.64.0.2", URL: "ws://100.64.0.2:6767/ws", Transport: protocol.SessionTransportTailscale},
		{ID: "named", Name: "studio", URL: "ws://100.64.0.3:6767/ws", Transport: protocol.SessionTransportTailscale},
	}, PhoneHosts)
	for id, address := range map[string]string{"one": "100.64.0.1:6767", "two": "100.64.0.2:6767"} {
		if !app.Exists("id:host-card-"+id+" >> text:Computer") || !app.Exists("id:host-card-"+id+" >> text:/"+address+"/") {
			t.Errorf("%s does not say its address: %v", id, app.Texts())
		}
	}
	if app.Exists("id:host-card-named >> text:/100\\.64/") {
		t.Errorf("a computer with a name of its own says its address: %v", app.Texts())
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

// A computer's card counts the sessions at work as the lists do: not one that waits for an answer, which the daemon counts, but one that goes on after its usage limit.
func TestHostsTabCountsWorkAsTheListsDo(t *testing.T) {
	app, s := startHostPage(t, []state.HostEntry{{ID: "studio", Name: "Mac Studio", URL: "ws://192.168.1.20:6767/ws"}}, PhoneHosts)
	app.Post(func() {
		s.ActiveHostID.Set("studio")
		s.ConnStatus.Set("connected")
		s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "server-studio"})
		s.HubHosts.Set([]protocol.ConnectedHost{{ID: "build", Name: "Build Server", ServerID: "server-build", Status: "online"}})
		s.Sessions.Set([]protocol.SessionSnapshot{controlTalk("a", 1, controlWorks), controlTalk("b", 1, controlWorks, controlAsks("ls")), controlTalk("c", 1)})
		s.Nodes.SetReadingForTest("studio", &protocol.DaemonStatus{Sessions: 3, RunningSessions: 2}, &protocol.MachineStatus{Cores: 8})
		// Nothing is followed there, so the daemon's own count stays.
		s.Nodes.SetReadingForTest("build", &protocol.DaemonStatus{Sessions: 4, RunningSessions: 4}, &protocol.MachineStatus{Cores: 8})
	})
	app.Settle()
	for id, n := range map[string]string{"studio": "3 sessions · 1 running", "build": "4 sessions · 4 running"} {
		if !app.Exists("id:host-card-" + id + " >> text:" + n) {
			t.Errorf("%s does not say %q: %v", id, n, app.Texts())
		}
	}
}

// High-load status stays quiet inside each host's card, dismisses in one tap without popping back up, and uses plain-language actions without jargon.
func TestHostsTabQuietLoadStatusDismissAndPlainMenu(t *testing.T) {
	app, s := startHostPage(t, []state.HostEntry{{ID: "studio", Name: "Mac Studio", URL: "ws://192.168.1.20:6767/ws"}}, PhoneHosts)
	cpuHigh, loadHigh := 92.0, 6.2
	memTotal, memAvail := uint64(32<<30), uint64(2<<30)
	t0 := time.Now().Add(-time.Minute)
	app.Post(func() {
		s.ActiveHostID.Set("studio")
		s.ConnStatus.Set("connected")
		s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "server-studio", Features: protocol.ServerFeatures{Placement: true}})
		s.HubHosts.Set([]protocol.ConnectedHost{{ID: "build", Name: "Build Server", ServerID: "server-build", Status: "online"}})
		s.Nodes.SetReadingForTest("studio",
			&protocol.DaemonStatus{Sessions: 3, RunningSessions: 1},
			&protocol.MachineStatus{Cores: 8, CPUBusyPercent: &cpuHigh, Load1: &loadHigh, MemoryTotal: &memTotal, MemoryAvailable: &memAvail},
		)
		s.Nodes.SetReadingForTest("build",
			&protocol.DaemonStatus{Sessions: 1, RunningSessions: 1},
			&protocol.MachineStatus{Cores: 8, MemoryTotal: &memTotal, MemoryAvailable: &memAvail},
		)
		s.Nodes.SetPlacementForTest(protocol.PlacementHost{
			ServerID: "server-build",
			Name:     "Build Server",
			Reason:   protocol.PlacementTaint,
			Load:     &protocol.HostLoad{Caps: protocol.PlacementConfig{Taints: []string{"ci", "gpu=true"}}},
		})
		s.Resources.Pressure.Set(&protocol.HostPressure{
			Kind:     protocol.PressureCPU,
			Severity: protocol.PressureWarning,
			Since:    t0,
			Heaviest: []protocol.ResourceUsage{{Kind: protocol.ResourceKindSession, ID: "s1", Name: "Refactor auth", CPUPercent: 160}},
		})
	})
	app.Settle()

	// No noisy top banner over the host list.
	if app.Exists("id:host-pressure-notice") || app.Exists("text:Machine overloaded") {
		t.Fatal("the Hosts tab still shows a noisy top pressure banner")
	}
	// Each busy host has its own quiet single-line status inside its card.
	if !app.Exists("id:host-alert-studio >> text:High CPU") {
		t.Fatalf("studio missing quiet High CPU status line: %v", app.Texts())
	}
	if !app.Exists("id:host-alert-build >> text:Low memory") {
		t.Fatalf("build missing quiet Low memory status line: %v", app.Texts())
	}
	// Jargon such as taints or daemon is removed from the phone host screen.
	for _, text := range app.Texts() {
		lower := strings.ToLower(text)
		if strings.Contains(lower, "taint") || strings.Contains(lower, "daemon") || strings.Contains(lower, "draining") {
			t.Errorf("jargon shown on phone host screen: %q", text)
		}
	}
	if !app.Exists("id:host-card-build >> text:Only selected tasks") {
		t.Fatalf("expected plain availability note on build card, got %v", app.Texts())
	}

	// Opening the options menu shows only clear plain-language actions.
	app.Press("id:host-alert-menu-studio")
	app.WaitFor("id:host-alert-sheet", 2*time.Second)
	for _, want := range []string{"Open host details", "Dismiss warning", "Mute warnings for 1 hour", "Turn off load warnings"} {
		if !app.Exists("id:host-alert-sheet >> text:" + want) {
			t.Errorf("options sheet missing clear action %q; texts=%v", want, app.Texts())
		}
	}
	for _, bad := range []string{"Until it clears", "For 1 hour", "Until tomorrow"} {
		if app.Exists("text:" + bad) {
			t.Errorf("incomprehensible fragment %q still shown in options", bad)
		}
	}
	// Close the sheet without dismissing so we can test direct one-tap close next.
	app.Back()
	app.WaitForGone("id:host-alert-sheet", 2*time.Second)

	// Tapping close dismisses immediately (no popup menu) and stays dismissed across fresh pressure events.
	app.Press("id:host-alert-close-studio")
	app.Settle()
	if app.Exists("id:host-alert-sheet") {
		t.Fatal("tapping close opened a sheet instead of dismissing")
	}
	if app.Exists("id:host-alert-studio") {
		t.Fatal("studio alert did not dismiss on tap")
	}
	// Other hosts remain unaffected.
	if !app.Exists("id:host-alert-build") {
		t.Fatal("dismissing studio unexpectedly hid build's status line")
	}
	// A fresh pressure sample with a new Since and different Kind must NOT pop studio back up.
	app.Post(func() {
		s.Resources.Pressure.Set(&protocol.HostPressure{
			Kind:     protocol.PressureMemory,
			Severity: protocol.PressureSevere,
			Since:    t0.Add(5 * time.Minute),
		})
	})
	app.Settle()
	if app.Exists("id:host-alert-studio") {
		t.Fatal("dismissed host status line popped back up on a new pressure event")
	}

	// Touch targets stay >= 44pt and inside 320pt narrow width.
	for _, id := range []string{"host-alert-menu-build", "host-alert-close-build"} {
		f := app.Find("id:" + id).WindowFrame()
		if f.Size.Width < phone.Target || f.Size.Height < phone.Target || f.Origin.X < 0 || f.Origin.X+f.Size.Width > 320.5 {
			t.Errorf("%s clipped or too small on 320pt phone: %+v", id, f)
		}
	}
}
