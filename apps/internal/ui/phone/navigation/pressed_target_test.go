package navigation_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// listingHost is a computer with one session in one workspace, which it lists once ready is closed. Anything else it refuses.
func listingHost(t *testing.T, id string, ready <-chan struct{}) (url string) {
	t.Helper()
	return answeringHost(t, id, ready, nil, nil)
}

// answeringHost is a listingHost that also answers the kinds of requests in more, and tells heard of every request before it does.
func answeringHost(t *testing.T, id string, ready <-chan struct{}, more map[string]any, heard func(protocol.SessionMessage)) (url string) {
	t.Helper()
	workspaces := []protocol.Workspace{{ID: "ws-" + id, Title: id, Cwd: "/" + id}}
	sessions := []protocol.SessionSnapshot{{ID: "session-" + id, WorkspaceID: "ws-" + id, Cwd: "/" + id, Title: id, Provider: "claude", Status: protocol.SessionStatusIdle}}
	answers := map[string]any{
		protocol.MsgDirectoryChangesReq: protocol.DirectoryChangesResponse{Mode: protocol.DirectoryModeSnapshot, Workspaces: workspaces, Sessions: sessions},
		protocol.MsgFetchWorkspacesReq:  workspaces,
		protocol.MsgFetchSessionsReq:    sessions,
	}
	maps.Copy(answers, more)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		send := func(env protocol.Envelope) {
			b, _ := json.Marshal(env)
			_ = conn.Write(r.Context(), websocket.MessageText, b)
		}
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var env protocol.Envelope
			_ = json.Unmarshal(raw, &env)
			switch env.Type {
			case protocol.EnvelopeHello:
				info, _ := json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: id})
				send(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: info})
			case protocol.EnvelopePing:
				send(protocol.Envelope{Type: protocol.EnvelopePong, Timestamp: env.Timestamp})
			case protocol.EnvelopeSession:
				var req protocol.SessionMessage
				if json.Unmarshal(env.Payload, &req) != nil {
					continue
				}
				if heard != nil {
					heard(req)
				}
				go func() {
					resp := protocol.SessionMessage{Type: protocol.MsgRPCError, RequestID: req.RequestID, Error: "refused"}
					if answer, ok := answers[req.Type]; ok {
						select {
						case <-ready:
						case <-r.Context().Done():
							return
						}
						resp.Type, resp.Error = "answer", ""
						resp.Data, _ = protocol.MarshalSessionPayload(answer)
					}
					payload, _ := json.Marshal(resp)
					send(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: payload})
				}()
			}
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
}

// A press that starts the app reaches it before any computer has answered.
func TestPressedNotificationWaitsForItsHost(t *testing.T) {
	start := func(t *testing.T, target string, more ...state.HostEntry) (app *nsgotest.App, s *state.AppState, answer func(), opened *int) {
		t.Helper()
		ready := make(chan struct{})
		url := listingHost(t, "one", ready)
		opened = new(int)
		app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
			s = state.NewAppState(cx, state.BootOptions{DaemonURL: url, SkipFirstRun: true})
			s.Hosts.Update(func(hosts []state.HostEntry) []state.HostEntry { return append(hosts[:len(hosts):len(hosts)], more...) })
			navigation.Mount(s).SelectMobileTab(navigation.MobileTabControl)
			s.WatchPendingSessionLinks(cx)
			cx.Post(func() { s.OpenNotificationTarget(target, func() { *opened++ }) })
			return ui.Toasts{Toaster: s.Toasts}
		}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
		app.WaitUntil(10*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
		if *opened != 0 || !core.Untracked(s.Scope, s.HasPendingDestination) {
			t.Fatalf("opened %d times before the host listed anything", *opened)
		}
		return app, s, func() { close(ready) }, opened
	}
	listed := func(s *state.AppState) func() bool {
		return func() bool { return len(s.Sessions.GetUntracked()) == 1 }
	}

	t.Run("session", func(t *testing.T) {
		app, s, answer, opened := start(t, "session:session-one")
		answer()
		app.WaitUntil(10*time.Second, func() bool { return *opened == 1 })
		app.Settle()
		if got := s.SelectedSessionID.GetUntracked(); got != "session-one" || s.Shell.Pages.Position().Page != "thread" {
			t.Fatalf("shows session %q on %+v", got, s.Shell.Pages.Position())
		}
	})
	t.Run("terminal", func(t *testing.T) {
		app, s, answer, opened := start(t, "terminal:ws-one:term")
		answer()
		app.WaitUntil(10*time.Second, func() bool { return *opened == 1 })
		app.Settle()
		if s.SelectedWorkspaceID.GetUntracked() != "ws-one" || s.ActivePane.GetUntracked() != state.PaneTerminal || s.SelectedSessionID.GetUntracked() != "session-one" {
			t.Fatalf("shows %s of %q with session %q", s.ActivePane.GetUntracked(), s.SelectedWorkspaceID.GetUntracked(), s.SelectedSessionID.GetUntracked())
		}
	})
	t.Run("the user goes elsewhere", func(t *testing.T) {
		app, s, answer, opened := start(t, "session:session-one")
		navigation.Of(s.Shell).OpenSettings()
		app.Settle()
		answer()
		app.WaitUntil(10*time.Second, listed(s))
		app.Settle()
		if *opened != 0 || s.Shell.Pages.Position().Page != "settings" {
			t.Fatalf("left the settings for %+v", s.Shell.Pages.Position())
		}
	})
	t.Run("gone", func(t *testing.T) {
		app, s, answer, opened := start(t, "session:gone")
		answer()
		app.WaitUntil(10*time.Second, listed(s))
		app.WaitFor("text:"+locales.NotifyTargetNotFound(s.Scope, s.ActiveHostName()), 5*time.Second)
		if *opened != 0 {
			t.Fatal("something else opened")
		}
	})
	t.Run("another computer that answers too late", func(t *testing.T) {
		ready := make(chan struct{})
		app, s, answer, opened := start(t, "session:session-two", state.HostEntry{ID: "two", Name: "Two", URL: listingHost(t, "two", ready)})
		missing := "text:" + locales.NotifyTargetNotFound(s.Scope, s.ActiveHostName())
		answer()
		app.WaitUntil(10*time.Second, listed(s))
		app.Settle()
		if !core.Untracked(s.Scope, s.HasPendingDestination) || app.Exists(missing) {
			t.Fatal("it does not wait for the other computer")
		}
		// The app waits 15 seconds for the others.
		app.FastForward(16 * time.Second)
		app.WaitFor(missing, 5*time.Second)
		close(ready)
		app.WaitUntil(20*time.Second, func() bool { return len(s.RemoteSessions.GetUntracked()["two"].Sessions) == 1 })
		app.Settle()
		if host := s.ActiveHostID.GetUntracked(); *opened != 0 || host == "two" {
			t.Fatalf("a computer that woke up later moved the app to %q", host)
		}
	})
	t.Run("another computer", func(t *testing.T) {
		ready := make(chan struct{})
		app, s, answer, opened := start(t, "session:session-two", state.HostEntry{ID: "two", Name: "Two", URL: listingHost(t, "two", ready)})
		close(ready)
		answer()
		app.WaitUntil(20*time.Second, func() bool { return *opened == 1 })
		if host, session := s.ActiveHostID.GetUntracked(), s.SelectedSessionID.GetUntracked(); host != "two" || session != "session-two" {
			t.Fatalf("shows session %q of %q", session, host)
		}
	})
}
