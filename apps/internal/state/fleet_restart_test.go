//go:build !js && !ios && !android

package state

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A computer that is saved by its pairing and by its address is one computer after a restart too, also while it is away and nobody can say who answers there.
func TestAComputerSavedTwiceIsOneAfterARestartWithoutIt(t *testing.T) {
	d, _ := startPairingDaemon(t)
	paired, typed := startSwitchedHost(t), startSwitchedHost(t)
	paired.target.Store(new(d.Addr()))
	typed.target.Store(new(d.Addr()))
	s, app := startKeepingPhone(t, t.TempDir(), "paired", HostEntry{ID: "paired", Name: "Studio", URL: "ws://" + paired.addr + "/ws"}, HostEntry{ID: "typed", Name: "Studio", URL: "ws://" + typed.addr + "/ws"})
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" && s.answers("typed") })
	var saved []HostEntry
	if err := unmarshalJSONString(s.RemoteHostsPref.GetUntracked(), &saved); err != nil || len(saved) != 2 {
		t.Fatalf("saved %+v, %v", saved, err)
	}

	paired.target.Store(nil)
	typed.target.Store(nil)
	for _, last := range []string{"paired", "typed"} {
		dir := t.TempDir()
		keepsWaiting(t, dir, "paired")
		keepsWaiting(t, dir, "typed")
		s, app = startKeepingPhone(t, dir, last, saved...)
		app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "error" })
		app.Settle()
		if n := waitingCount(s); n != 1 {
			t.Errorf("starting with %s, %d wait, want 1", last, n)
		}
		if _, _, all := onlineCounts(s); all != 1 {
			t.Errorf("starting with %s, the list has %d computers, want 1", last, all)
		}
	}
}

// The phone starts while the computer it is paired with is away and enters the fleet by another one. What waits on a third computer that is away counts on, and what changes there meanwhile is kept for the next start.
func TestWaitingOutlivesARestartThatEntersByAnotherComputer(t *testing.T) {
	entry, dir := startSwitchedHost(t), t.TempDir()
	k := &PhoneCopyState{dir: dir}
	if err := os.MkdirAll(k.hostDir("entry"), 0o700); err != nil {
		t.Fatal(err)
	}
	asks, at := asking("asks", "w"), time.Now().Add(-time.Hour)
	k.put(filepath.Join(k.hostDir("entry"), "list.json"), copiedList{Version: copiedVersion, Host: "entry", At: at, Projects: []protocol.Project{{ID: "p", Name: "App"}},
		Linked: []copiedLinked{{ID: "host-1", Name: "Worker", ServerID: "srv-worker", At: at, Workspaces: []protocol.Workspace{{ID: "w", Title: "Deploy"}}, Sessions: []protocol.SessionSnapshot{keepSession(&asks)}}}})
	entries, err := json.Marshal(map[string][]fleetEntry{"entry": {{ServerID: "srv-next", Name: "Next"}}})
	if err != nil {
		t.Fatal(err)
	}
	s, app := startKeepingPhoneWith(t, dir, "entry", []HostEntry{{ID: "entry", Name: "Studio", URL: "ws://" + entry.addr + "/ws", Answered: "srv-entry"}}, map[string]any{"kaji.fleetEntries": string(entries)})
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "error" })
	links := []protocol.ConnectedHost{{ID: "other-1", Name: "Worker", ServerID: "srv-worker", Status: "offline"}, {ID: "other-2", Name: "Studio", ServerID: "srv-entry", Status: "offline"}}
	app.Post(func() {
		next := HostEntry{ID: "srv-next", ServerID: "srv-next", Name: "Next"}
		s.entries.host, s.entries.paired = next, "entry"
		s.swapHostLists(next.ID)
		s.ActiveHostID.Set(next.ID)
		s.dialed.Set(next)
	})
	app.Settle()
	if n := waitingCount(s); n != 1 {
		t.Fatalf("%d wait while the next computer is dialed, want 1", n)
	}
	app.Post(func() {
		s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "srv-next"})
		s.ConnStatus.Set("connected")
		s.HubHosts.Set(links)
	})
	app.Settle()
	if n := waitingCount(s); n != 1 {
		t.Fatalf("%d wait once the next computer calls the worker away, want 1", n)
	}
	if _, _, all := onlineCounts(s); all != 3 {
		t.Fatalf("the list has %d computers, want 3", all)
	}

	app.Post(func() {
		s.Workspaces.Set([]protocol.Workspace{{ID: "v", Title: "Docs"}})
		s.Sessions.Set([]protocol.SessionSnapshot{asking("here", "v")})
		s.updateRemoteHost("other-1", func(h *RemoteHost) { h.Sessions = nil })
	})
	app.Settle()
	app.Post(s.PhoneCopy.write)
	app.WaitUntil(10*time.Second, func() bool { l, ok := s.PhoneCopy.readList("entry"); return ok && len(l.Linked) == 2 })
	l, _ := s.PhoneCopy.readList("entry")
	byServer := map[string]int{}
	for _, c := range l.Linked {
		byServer[c.ServerID] = len(c.Sessions)
	}
	if byServer["srv-next"] != 1 || byServer["srv-worker"] != 0 {
		t.Fatalf("kept %v sessions, want the one of the next computer and none of the worker", byServer)
	}
	if !slices.ContainsFunc(l.Projects, func(p protocol.Project) bool { return p.ID == "p" }) || !l.At.Equal(at) {
		t.Fatalf("the own list of the paired computer changed: %+v", l)
	}
}

// The daemon that leads to a computer says that the link is down. That is no failure of the computer, and is worded in the language of the app.
func TestALinkThatIsDownIsNoFailure(t *testing.T) {
	app, s := startFleetOf19(t)
	down := func(ctx context.Context, _ string, _, _ any) error {
		return errors.New("connected host is not online: computer srv-0: the computer is on, but its daemon does not answer in time")
	}
	for range nodeFailures {
		s.Nodes.read("cloud-srv-0", down)
		app.Settle()
	}
	n := core.Untracked(s.Scope, func() Node { n, _ := s.Nodes.Node("cloud-srv-0"); return n })
	if want := core.Untracked(s.Scope, func() string { return locales.RequestNoAnswer(s.Scope) }); n.Phase != NodeChecking || n.Error != want || !n.Online {
		t.Fatalf("it is %s (%q), online %v, want %s (%q)", n.Phase, n.Error, n.Online, NodeChecking, want)
	}
}
