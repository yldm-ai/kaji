package state

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNodePhase(t *testing.T) {
	ok := nodeReading{status: &protocol.DaemonStatus{}}
	for _, tc := range []struct {
		name     string
		facts    nodeFacts
		reading  nodeReading
		answered bool
		want     NodePhase
		err      string
	}{
		{"answers", nodeFacts{reachable: true}, ok, true, NodeActive, ""},
		{"not asked yet", nodeFacts{reachable: true}, nodeReading{}, false, NodeChecking, ""},
		{"connecting", nodeFacts{connecting: true}, nodeReading{}, false, NodeChecking, ""},
		{"out of reach keeps no old state", nodeFacts{}, ok, true, NodeOffline, ""},
		{"holds new work", nodeFacts{reachable: true}, nodeReading{status: &protocol.DaemonStatus{Draining: true}}, true, NodeDraining, ""},
		{"gone while it updates", nodeFacts{updating: true}, nodeReading{}, false, NodeUpdating, ""},
		{"update failed", nodeFacts{reachable: true, updateFailed: true, updateError: "no space"}, ok, true, NodeFailed, "no space"},
		{"answers with an error", nodeFacts{reachable: true}, nodeReading{err: "refused"}, true, NodeFailed, "refused"},
		{"stopped answering", nodeFacts{reachable: true}, nodeReading{err: "no answer", silent: true}, true, NodeChecking, "no answer"},
		{"link is tried again", nodeFacts{connecting: true, linkTrouble: "no answer"}, nodeReading{}, false, NodeChecking, "no answer"},
		{"link does not come back", nodeFacts{linkTrouble: "no answer"}, nodeReading{}, false, NodeOffline, "no answer"},
		{"link is back", nodeFacts{reachable: true, linkTrouble: "no answer"}, ok, true, NodeActive, ""},
		{"link gave up", nodeFacts{linkError: "another identity"}, nodeReading{}, false, NodeFailed, "another identity"},
	} {
		if got, err := nodePhase(tc.facts, tc.reading, tc.answered); got != tc.want || err != tc.err {
			t.Errorf("%s: %s %q, want %s %q", tc.name, got, err, tc.want, tc.err)
		}
	}
}

func TestNodeDisplayNameUsesServerNameForAddressEntry(t *testing.T) {
	host := HostEntry{ID: "srv", Name: "100.90.223.104", URL: "ws://100.90.223.104:6767/ws"}
	if got := nodeDisplayName(host, "srv", "studio", "Computer"); got != "studio" {
		t.Fatalf("active address entry name = %q, want studio", got)
	}
	if got := nodeDisplayName(host, "other", "", "Computer"); got != "Computer" {
		t.Fatalf("unresolved address entry name = %q, want Computer", got)
	}
	if got := nodeDisplayName(HostEntry{ID: "srv", Name: "studio", URL: host.URL}, "srv", "other", "Computer"); got != "studio" {
		t.Fatalf("friendly entry name = %q, want studio", got)
	}
}

func TestUniqueNodesKeepsOneCardPerDaemon(t *testing.T) {
	nodes := []Node{
		{ID: "address", ServerID: "server-studio", Name: "Computer", Online: false},
		{ID: "paired", ServerID: "server-studio", Name: "Studio", Online: true, Reachable: true},
		{ID: "build", ServerID: "server-build", Name: "Build", Online: true},
	}

	got := uniqueNodes(nodes, "paired")
	if len(got) != 2 {
		t.Fatalf("got %d host cards, want 2: %+v", len(got), got)
	}
	if got[0].ID != "paired" || got[0].Name != "Studio" {
		t.Fatalf("kept stale alias %+v, want the live paired host", got[0])
	}
}

// A computer saved twice is listed once, by the entry in use. A page opened with the other entry still shows it, and the app's own computer is not told to update there.
func TestAComputerSavedTwiceIsListedOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	})
	app.Post(func() {
		s.Hosts.Set([]HostEntry{
			{ID: "local", Name: "Local", IsLocal: true},
			{ID: "paired", Name: "Studio", URL: "ws://192.168.1.20:6767/ws"},
			{ID: "build", Name: "Build", URL: "ws://192.168.1.21:6767/ws"},
		})
		s.ActiveHostID.Set("paired")
		s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "server-studio"})
		s.ConnStatus.Set("connected")
		s.RemoteSessions.Set(map[string]RemoteHost{
			"local": {ID: "local", ServerID: "server-studio", Status: RemoteOnline},
			"build": {ID: "build", ServerID: "server-build", Status: RemoteOnline},
		})
		s.Nodes.readings.Set(map[string]nodeReading{
			"local":  {status: &protocol.DaemonStatus{Version: "0.1.0", DesktopManaged: true}},
			"paired": {status: &protocol.DaemonStatus{Version: "0.1.0", DesktopManaged: true}},
			"build":  {status: &protocol.DaemonStatus{Version: "0.2.0"}},
		})
	})
	app.Settle()

	s.Scope.Untrack(func() {
		nodes := s.Nodes.List()
		if len(nodes) != 2 || nodes[0].ID != "paired" || nodes[1].ID != "build" {
			t.Fatalf("listed %+v, want paired and build", nodes)
		}
		if nodes[0].Behind != "" {
			t.Errorf("the app's own computer is behind %s", nodes[0].Behind)
		}
		if n, ok := s.Nodes.Node("local"); !ok || n.ID != "paired" {
			t.Errorf("the page of the other entry shows %+v, %v", n, ok)
		}
		if _, ok := s.Nodes.Node("gone"); ok {
			t.Error("a computer that nobody knows is there")
		}
	})
}

// Only a daemon that nobody but the app on its computer can update is told apart as behind, and only a release counts as newer.
func TestNodesBehind(t *testing.T) {
	app, service := &protocol.DaemonStatus{DesktopManaged: true}, &protocol.DaemonStatus{}
	for _, tc := range []struct {
		name  string
		own   string
		nodes []Node
		want  string
	}{
		{"another computer has a newer release", "0.1.0", []Node{{Version: "0.1.1.4", Status: app}, {Version: "v0.2.0", Status: service}}, "0.2.0"},
		{"this app is newer", "0.2.0.3", []Node{{Version: "0.2.0.1", Status: app}}, "0.2.0.3"},
		{"same release", "0.2.0", []Node{{Version: "v0.2.0", Status: app}}, ""},
		{"newer than all", "0.1.0", []Node{{Version: "0.2.0", Status: app}, {Version: "0.1.9", Status: service}}, ""},
		{"updated from here", "0.2.0", []Node{{Version: "0.1.0", Status: service}}, ""},
		{"only a development build is newer", "0.3.0-dev.5", []Node{{Version: "0.2.0", Status: app}}, ""},
		{"out of reach", "0.2.0", []Node{{Version: "0.1.0"}}, ""},
		{"no version known", "", []Node{{Status: app}}, ""},
	} {
		if markBehind(tc.nodes, tc.own); tc.nodes[0].Behind != tc.want {
			t.Errorf("%s: behind %q, want %q", tc.name, tc.nodes[0].Behind, tc.want)
		}
	}
}

// One slow answer keeps the last reading, several in a row fail the daemon, and the charts keep the newest NodeHistory readings.
func TestNodeReadingFollow(t *testing.T) {
	busy, total, avail := 40.0, uint64(100), uint64(25)
	good := nodeReading{status: &protocol.DaemonStatus{}, machine: &protocol.MachineStatus{CPUBusyPercent: &busy, MemoryTotal: &total, MemoryAvailable: &avail}}
	var r nodeReading
	for range NodeHistory + 5 {
		r = good.follow(r)
	}
	if len(r.cpu) != NodeHistory || len(r.memory) != NodeHistory || r.memory[0] != 75 || len(r.load) != 0 {
		t.Fatalf("history: %d cpu, %d memory, %d load", len(r.cpu), len(r.memory), len(r.load))
	}
	if len(r.cpuSystem) != 0 || len(r.netIn) != 0 {
		t.Fatalf("a daemon that tells neither the system nor the network has %v and %v", r.cpuSystem, r.netIn)
	}
	system := 10.0
	good.machine.CPUSystemPercent, good.machine.NetworkTraffic = &system, &protocol.Traffic{In: 2, Out: 1}
	if r = good.follow(r); len(r.cpuSystem) != 1 || r.cpuSystem[0] != 10 || len(r.netIn) != 1 || r.netIn[0] != 2 || r.netOut[0] != 1 {
		t.Fatalf("system %v, received %v, sent %v", r.cpuSystem, r.netIn, r.netOut)
	}
	bad := nodeReading{err: "timeout"}
	if r = bad.follow(r); r.err != "" || r.status == nil {
		t.Fatalf("one failure already shows: %+v", r)
	}
	r = bad.follow(bad.follow(r))
	if r.err != "timeout" {
		t.Fatal("three failures in a row do not show")
	}
	if r = good.follow(r); r.err != "" || r.failures != 0 {
		t.Fatal("an answer does not clear the failure")
	}
}

// Refreshing while the active or background client is reconnecting must not call into a nil client and flip linked or regaining hosts to NodeFailed ("not connected").
func TestNodesRefreshDoesNotFailLinkedOrRegainingHostsWithoutClient(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Idiom(core.IdiomPhone))

	app.Post(func() {
		s.Hosts.Set([]HostEntry{
			{ID: "entry", Name: "Entry", URL: "ws://192.168.1.20:6767/ws"},
			{ID: "laptop", Name: "Laptop", URL: "ws://192.168.1.21:6767/ws"},
		})
		s.ActiveHostID.Set("entry")
		s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "server-entry"})
		s.ConnStatus.Set("connected")
		s.HubHosts.Set([]protocol.ConnectedHost{
			{ID: "build", Name: "Build", ServerID: "server-build", Status: "online"},
		})
		s.RemoteSessions.Set(map[string]RemoteHost{
			"laptop": {ID: "laptop", Name: "Laptop", ServerID: "server-laptop", Status: RemoteStale, Lost: s.Scope.Now()},
		})
		okReading := nodeReading{status: &protocol.DaemonStatus{}, cpu: []float64{25}}
		s.Nodes.readings.Set(map[string]nodeReading{
			"entry":  okReading,
			"laptop": okReading,
			"build":  okReading,
		})
	})
	app.Settle()

	// Simulate minimize -> disconnect -> reopen silent resume: active client is nil while ShownStatus stays connected.
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.Settle()
	app.Post(func() { s.ConnStatus.Set("connecting") })
	app.Settle()
	app.SetEnvironment(core.Environment{})
	app.Settle()

	for range nodeFailures + 1 {
		app.Post(s.Nodes.Refresh)
		app.Settle()
		time.Sleep(20 * time.Millisecond)
		app.Settle()
	}

	var nodes []Node
	s.Scope.Untrack(func() { nodes = s.Nodes.List() })
	byID := map[string]Node{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	for _, id := range []string{"entry", "build", "laptop"} {
		n, ok := byID[id]
		if !ok {
			t.Fatalf("missing node %q in %+v", id, nodes)
		}
		if n.Phase != NodeActive || n.Error != "" {
			t.Errorf("%s flipped to phase=%s err=%q during reconnect, want active with no error", id, n.Phase, n.Error)
		}
		if len(n.CPU) != 1 || n.CPU[0] != 25 {
			t.Errorf("%s lost cached readings during reconnect: cpu=%v", id, n.CPU)
		}
	}
}

// The page of a computer says why it does not answer as every other message does, and not in the words of the request.
func TestAComputerSaysInPlainWordsWhyItDoesNotAnswer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Post(func() {
		s.Hosts.Set([]HostEntry{{ID: "studio", Name: "Studio", URL: "ws://192.168.1.20:6767/ws"}})
		s.ActiveHostID.Set("studio")
		s.ConnStatus.Set("connected")
	})
	app.Settle()
	for range nodeFailures {
		s.Nodes.read("studio", func(context.Context, string, any, any) error { return client.ErrConnectionLost })
		app.Settle()
	}
	s.Scope.Untrack(func() {
		n, ok := s.Nodes.Node("studio")
		if want := "The connection was lost before the computer answered."; !ok || n.Phase != NodeChecking || !n.Online || n.Error != want {
			t.Fatalf("the computer is %s and says %q, want %q", n.Phase, n.Error, want)
		}
	})
}

// The address that was dialed fills the card of a computer, which already has its name, so that nobody could read what to do about it.
func TestAnOfflineComputerLeadsWithTheReason(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	})
	says := map[string]string{
		"dial ssh://someone@ssh.example.com:2222: the host is unreachable: the machine is suspended": "the host is unreachable: the machine is suspended",
		"dial tcp 192.0.2.1:22: connect: connection refused":                                         "dial tcp 192.0.2.1:22: connect: connection refused",
		"dial ssh://someone@ssh.example.com:2222":                                                    "dial ssh://someone@ssh.example.com:2222",
	}
	var hosts []protocol.ConnectedHost
	for raw := range says {
		for _, status := range []string{"offline", "error"} {
			id := status + " " + raw
			hosts = append(hosts, protocol.ConnectedHost{ID: id, Name: id, ServerID: "s " + id, Status: status, Error: raw})
		}
	}
	app.Post(func() { s.HubHosts.Set(hosts) })
	app.Settle()
	s.Scope.Untrack(func() {
		for _, h := range hosts {
			if n, ok := s.Nodes.Node(h.ID); !ok || n.Error != says[h.Error] {
				t.Errorf("%s says %q, want %q", h.ID, n.Error, says[h.Error])
			}
		}
	})
}

// A linked computer whose daemon answers too late is described in the language of the app, and not in the words of the daemon that is linked to it.
func TestABusyComputerIsDescribedInTheUsersLanguage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Environment(core.Environment{Locale: "zh-Hans"}))
	words := locales.In("zh-Hans")
	app.Post(func() {
		s.HubHosts.Set([]protocol.ConnectedHost{
			{ID: "slow", Name: "Slow", ServerID: "s-slow", Status: "busy", Error: "the computer is on, but its daemon does not answer in time; it may be out of CPU"},
			{ID: "gone", Name: "Gone", ServerID: "s-gone", Status: "offline", Error: "context deadline exceeded"},
		})
	})
	app.Settle()
	s.Scope.Untrack(func() {
		for id, want := range map[string]string{"slow": words.HostBusy(), "gone": words.RequestNoAnswer()} {
			if n, ok := s.Nodes.Node(id); !ok || n.Error != want {
				t.Errorf("%s says %q, want %q", id, n.Error, want)
			}
		}
	})
}
