//go:build !js && !ios && !android

package navigation_test

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/daemontest"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMain(m *testing.M) {
	remove, err := daemontest.StandInAgents()
	if err != nil {
		fmt.Fprintln(os.Stderr, "stand-ins for the agents:", err)
		os.Exit(1)
	}
	code := daemontest.Run(m)
	remove()
	os.Exit(code)
}

// startHost starts a computer and returns its address and its owner's connection.
func startHost(t *testing.T) (url string, owner *client.Client) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	owner = client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientDesktop}, client.EventHandlers{})
	if err := owner.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { owner.Close() })
	return d.WSURL(), owner
}

// startTalk creates a workspace with a session on the host cl is connected to.
func startTalk(t *testing.T, cl *client.Client) (wsID string) {
	t.Helper()
	ws, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Config: protocol.SessionConfig{Provider: "demo"}}); err != nil {
		t.Fatal(err)
	}
	return ws.Workspace.ID
}

// startSavedPhone starts a phone that has saved hosts and used host last before.
func startSavedPhone(t *testing.T, last string, hosts ...state.HostEntry) (*state.AppState, *nsgotest.App) {
	t.Helper()
	stored := func(v any) string {
		b, err := json.Marshal(map[string]any{"version": 0, "value": v})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	list, err := json.Marshal(hosts)
	if err != nil {
		t.Fatal(err)
	}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		navigation.Mount(s)
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Secrets(map[string]string{}), nsgotest.Storage(map[string]string{"kaji.remoteHosts": stored(string(list)), "kaji.lastHost": stored(last)}))
	return s, app
}

// Opening another computer's conversation from within one closes the first and opens the second, whatever the first lay over.
func TestOpeningAnotherHostsConversationFromAConversation(t *testing.T) {
	t.Run("over a tab", func(t *testing.T) { openAnotherHostsConversation(t, false) })
	t.Run("over a bot's page", func(t *testing.T) { openAnotherHostsConversation(t, true) })
}

func openAnotherHostsConversation(t *testing.T, overBot bool) {
	t.Helper()
	da, ownerA := startHost(t)
	db, ownerB := startHost(t)
	first := startTalk(t, ownerA)
	second := startTalk(t, ownerB)
	s, app := startSavedPhone(t, "a", state.HostEntry{ID: "a", Name: "Laptop", URL: da}, state.HostEntry{ID: "b", Name: "Studio", URL: db})
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "connected" && slices.ContainsFunc(s.Workspaces.GetUntracked(), func(w protocol.Workspace) bool { return w.ID == first }) && len(s.RemoteSessions.GetUntracked()["b"].Workspaces) == 1
	})
	if overBot {
		app.Post(func() {
			s.Bots.SelectedBotID.Set("bot")
			s.ActiveNav.Set(state.NavBotHub)
		})
		app.Settle()
	}
	app.Post(func() { s.SelectWorkspace(first) })
	app.Settle()
	if routes := core.Untracked(s.Scope, navigation.Of(s.Shell).PhoneRoutes); overBot && (len(routes) != 2 || routes[0].Page != navigation.PhoneBot) {
		t.Fatalf("the conversation lies over %+v", routes)
	}
	app.Post(func() { s.OpenRemoteAttention("b", second) })
	app.WaitUntil(20*time.Second, func() bool {
		return s.SelectedWorkspaceID.GetUntracked() == second && core.Untracked(s.Scope, s.Shell.Pages.Position).Page == "thread"
	})
	if host := s.ActiveHostID.GetUntracked(); host != "b" {
		t.Fatalf("it opened on %q", host)
	}
}
