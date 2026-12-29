//go:build !js && !ios && !android

package state

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A drop that the app makes good by itself never counts as offline, neither for the active computer nor for another one.
func TestABriefDropIsNotOffline(t *testing.T) {
	d, _ := startPairingDaemon(t)
	shown, other := startSwitchedHost(t), startSwitchedHost(t)
	shown.target.Store(new(d.Addr()))
	other.target.Store(new(d.Addr()))
	s, app := startSavedPhone(t, "shown", HostEntry{ID: "shown", Name: "Studio", URL: "ws://" + shown.addr + "/ws"}, HostEntry{ID: "other", Name: "Laptop", URL: "ws://" + other.addr + "/ws"})
	up := func() bool { return s.ConnStatus.GetUntracked() == "connected" && s.answers("other") }
	app.WaitUntil(20*time.Second, up)

	var offline, dropped, otherDropped atomic.Bool
	app.Post(func() {
		s.Scope.Effect(func() {
			if s.ConnStatus.Get() != "connected" {
				dropped.Store(true)
			}
			h := s.RemoteSessions.Get()["other"]
			if h.Status != RemoteOnline {
				otherDropped.Store(true)
			}
			if st := s.ShownStatus(); s.Unreachable() || st != "connected" && st != "connecting" || h.Status == RemoteOffline {
				offline.Store(true)
			}
		})
	})
	app.Settle()
	for _, c := range s.liveClients() {
		c.Drop()
	}
	app.WaitUntil(10*time.Second, func() bool { return dropped.Load() && otherDropped.Load() && up() })
	if offline.Load() {
		t.Fatal("a drop of a moment counted as offline")
	}
}

// liveClients are the connections the app has now.
func (s *AppState) liveClients() []*client.Client {
	out := []*client.Client{s.Client()}
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	for _, b := range s.hostExt.bg {
		out = append(out, b.cli)
	}
	return out
}

// A computer that stays away is offline after regainGrace, and gets that time again when the user comes back to the app.
func TestAComputerThatStaysAwayIsOffline(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	host := startSwitchedHost(t)
	host.target.Store(new(d.Addr()))
	s, app := startSavedPhone(t, "shown", HostEntry{ID: "shown", Name: "Studio", URL: "ws://" + host.addr + "/ws"})
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	away := func() bool { return core.Untracked(s.Scope, s.Unreachable) }

	host.target.Store(nil)
	s.Client().Drop()
	app.WaitUntil(10*time.Second, func() bool { return s.ConnStatus.GetUntracked() != "connected" })
	if away() {
		t.Fatal("offline at once")
	}
	// The status changes meanwhile, which does not touch the wait.
	app.Post(func() { s.ConnStatus.Set("error") })
	app.Settle()
	if away() || core.Untracked(s.Scope, s.ShownStatus) != "connecting" {
		t.Fatal("offline after the first failure")
	}
	app.FastForward(regainGrace)
	if !away() {
		t.Fatal("not offline after its time")
	}
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.FastForward(time.Hour)
	app.SetEnvironment(core.Environment{})
	app.Settle()
	if away() {
		t.Fatal("offline before the app had time to dial again")
	}
	app.FastForward(regainGrace)
	if !away() {
		t.Fatal("the return to the app hides for good that the computer is offline")
	}
}

// A refusal, which no waiting mends, is shown at once.
func TestARefusalEndsTheWait(t *testing.T) {
	addr, _, _ := deafHost(t, "127.0.0.1:0")
	s, app := startSavedPhone(t, "shown", HostEntry{ID: "shown", Name: "Studio", URL: "ws://" + addr + "/ws"})
	app.Post(func() {
		s.regain()
		s.connFailed(s.shownDial, "pair again", "refused", 1, false)
	})
	app.Settle()
	if !core.Untracked(s.Scope, s.Unreachable) {
		t.Fatal("a computer that needs the user counts as coming back")
	}
}

// A saved computer whose lists never arrive is offline in the end, although each dial reaches it.
func TestAHostThatAlwaysHangsUpIsOffline(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	h := RemoteHost{ID: "a", Status: RemoteOnline}
	h.lose(now)
	for at := time.Second; at < regainGrace; at += time.Second {
		h.Status, h.listing = RemoteStale, true // hostReached
		h.lose(now.Add(at))
		if h.Status != RemoteStale {
			t.Fatalf("offline after %v", at)
		}
	}
	h.Status, h.listing = RemoteStale, true
	if h.lose(now.Add(regainGrace)); h.Status != RemoteOffline || !h.Lost.Equal(now) {
		t.Fatalf("still %+v", h)
	}
}

// Lists that a loaded computer sends late are asked for again over the same connection.
func TestLateListsKeepTheConnection(t *testing.T) {
	var conns, asked atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		conns.Add(1)
		defer c.CloseNow()
		send := func(kind protocol.EnvelopeType, payload any) {
			raw, _ := json.Marshal(payload)
			msg, _ := json.Marshal(protocol.Envelope{Type: kind, Payload: raw})
			_ = c.Write(r.Context(), websocket.MessageText, msg)
		}
		for {
			_, data, err := c.Read(r.Context())
			if err != nil {
				return
			}
			var env protocol.Envelope
			if json.Unmarshal(data, &env) != nil {
				continue
			}
			var ask protocol.SessionMessage
			_ = json.Unmarshal(env.Payload, &ask)
			switch {
			case env.Type == protocol.EnvelopeHello:
				send(protocol.EnvelopeStatus, protocol.ServerInfoPayload{Status: "server_info", ServerID: "slow", ProtocolVersion: protocol.ProtocolVersion, MinProtocolVersion: protocol.MinProtocolVersion})
			case ask.Type == protocol.MsgFetchWorkspacesReq:
				// The first two answers never come.
				if asked.Add(1) > 2 {
					send(protocol.EnvelopeSession, protocol.SessionMessage{Type: protocol.MsgFetchWorkspacesResp, RequestID: ask.RequestID, Data: json.RawMessage(`[{"id":"w"}]`)})
				}
			}
		}
	}))
	defer srv.Close()
	cl := client.New(client.Options{URL: "ws" + strings.TrimPrefix(srv.URL, "http"), ClientType: protocol.ClientDesktop}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	var list []protocol.Workspace
	err := listPatiently(ctx, cl, 100*time.Millisecond, func(ctx context.Context) (err error) {
		list, err = cl.ListWorkspaces(ctx, false)
		return err
	})
	// A busy computer can take longer than the timeout over the third answer as well, which is then asked for once more.
	if err != nil || len(list) != 1 || asked.Load() < 3 || conns.Load() != 1 {
		t.Fatalf("%v, %d workspaces after %d questions over %d connections", err, len(list), asked.Load(), conns.Load())
	}
	// A refusal is an answer, and nobody is asked after the connection is gone.
	refused, tries := errors.New("refused"), 0
	if err := listPatiently(ctx, cl, time.Second, func(context.Context) error { tries++; return refused }); err != refused || tries != 1 {
		t.Fatalf("a refusal was asked for %d times: %v", tries, err)
	}
	cl.Close()
	if err := listPatiently(ctx, cl, time.Second, func(context.Context) error { tries++; return context.DeadlineExceeded }); err == nil || tries != 2 {
		t.Fatalf("a closed connection was asked %d times", tries-1)
	}
}

// An answer to a computer that has just dropped is not sent into the dead connection, and its request stays.
func TestADroppedHostTakesNoAnswer(t *testing.T) {
	s, app := startPairingPhone(t)
	a := protocol.SessionSnapshot{ID: "s", WorkspaceID: "w", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}}
	card := SlotCard{Kind: SlotPermission, HostID: "mini", ServerID: "srv", Session: a, Permission: a.PendingPermissions[0]}
	h := RemoteHost{ID: "mini", ServerID: "srv", Sessions: []protocol.SessionSnapshot{a}}
	if !h.connected() {
		t.Fatal("a host that is there takes no answer")
	}
	h.lose(s.Scope.Now())
	app.Post(func() {
		s.RemoteSessions.Set(map[string]RemoteHost{"mini": h})
		if s.DecidePermission(card, protocol.PermissionAllowOnce, "") {
			t.Error("the answer counts as given")
		}
	})
	app.Settle()
	if got := s.RemoteSessions.GetUntracked()["mini"]; got.Status != RemoteStale || len(got.Sessions[0].PendingPermissions) != 1 {
		t.Errorf("the request is gone: %+v", got)
	}
}
