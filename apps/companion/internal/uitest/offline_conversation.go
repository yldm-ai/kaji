//go:build !js

package mobile

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileOfflineConversation reads a conversation, starts the phone anew while the computer is away, finds the list and the conversation there with their time, is told of one it never opened, and deletes everything with the switch in the settings.
func MobileOfflineConversation(t *testing.T) {
	if !fixture.Headless() && !strings.HasPrefix(nsgotest.Target(), "ios") {
		t.Skip("requires a phone idiom: the window of a computer looks for the daemon beside it instead of the paired one")
	}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	owner := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	talk := func(title, text string) string {
		ws, err := owner.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title})
		if err != nil {
			t.Fatal(err)
		}
		a, err := owner.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := owner.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: a.ID, Text: text}); err != nil {
			t.Fatal(err)
		}
		if _, err := owner.WaitForFinish(ctx, a.ID, 20000); err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	read, unread := talk("Parser", "Rename the parser"), talk("Site", "Make the header smaller")

	stored := func(v any) string {
		b, err := json.Marshal(map[string]any{"version": 0, "value": v})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	dir := t.TempDir()
	start := func(url string) (*nsgotest.App, *state.AppState) {
		hosts, err := json.Marshal([]state.HostEntry{{ID: "studio", Name: "Studio", URL: url}})
		if err != nil {
			t.Fatal(err)
		}
		var st *state.AppState
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			st = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true, ConversationsDir: dir})
			return fixture.RootOf(cx, st)
		}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Secrets(map[string]string{}),
			fixture.EnglishStorage(map[string]string{"kaji.remoteHosts": stored(string(hosts)), "kaji.lastHost": stored("studio")}))
		return app, st
	}
	open := func(app *nsgotest.App, st *state.AppState, id string) {
		app.Post(func() { st.OpenSession(id) })
		app.WaitFor("id:session-conversation", 10*time.Second)
	}

	app, st := start(d.WSURL())
	fixture.WaitState(t, app, 20*time.Second, func() bool { return len(st.Sessions.GetUntracked()) == 2 })
	open(app, st, read)
	app.WaitFor("id:user-message >> text:Rename the parser", 10*time.Second)
	if app.Exists("id:phone-offline") {
		t.Fatal("a computer that answers counts as offline")
	}
	app.SetEnvironment(core.Environment{Idiom: core.IdiomPhone, OS: core.OSIOS, Lifecycle: core.LifecycleBackground})
	// The files are written beside the app, so the next start waits for the one that holds the conversation.
	app.WaitUntil(20*time.Second, func() bool {
		paths, _ := filepath.Glob(filepath.Join(dir, "*", "*.json"))
		return slices.ContainsFunc(paths, func(path string) bool {
			data, _ := os.ReadFile(path)
			return strings.Contains(string(data), `"rows"`) && strings.Contains(string(data), "Rename the parser")
		})
	})

	// A longer conversation, of which the copy has the last messages alone.
	paths, _ := filepath.Glob(filepath.Join(dir, "*", "*.json"))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), `"rows"`) {
			err = os.WriteFile(path, []byte(strings.Replace(string(data), `"rows"`, `"older":true,"rows"`, 1)), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}

	app, st = start("ws://127.0.0.1:1/ws")
	fixture.WaitState(t, app, 20*time.Second, func() bool { return len(st.Sessions.GetUntracked()) == 2 })
	const bar = "id:phone-offline >> text:Offline copy from"
	// The app first gets the time in which a computer that is there answers.
	app.FastForward(20 * time.Second)
	app.WaitFor(bar, 10*time.Second)
	app.Screenshot("offline-conversation/list")
	fixture.PressMobileTab(app, "tab-hosts")
	app.WaitFor("id:host-card-studio", 5*time.Second)
	app.Settle()
	app.Screenshot("offline-conversation/computers")
	if !app.Exists("id:host-card-studio >> text:/^Offline · /") {
		t.Error("the list of computers does not say since when the computer is offline")
	}
	fixture.PressMobileTab(app, "tab-control")
	open(app, st, read)
	app.WaitFor("id:user-message >> text:Rename the parser", 10*time.Second)
	app.WaitFor(bar, 3*time.Second)
	app.WaitFor("id:thread-older-away >> text:Older messages are on the computer", 3*time.Second)
	app.Screenshot("offline-conversation/kept")
	open(app, st, unread)
	app.WaitFor("id:thread-not-kept", 10*time.Second)
	if app.Exists("id:timeline-loading") || app.Exists("id:thread-empty") {
		t.Fatal("a conversation that was not kept shows as loading or empty")
	}
	app.Screenshot("offline-conversation/not-kept")

	app.Post(func() { st.OpenSetting("general.keep-conversations") })
	const toggle = "id:settings-keep-conversations"
	app.WaitFor(toggle, 5*time.Second)
	app.ScrollIntoView(toggle)
	app.Settle()
	app.Screenshot("offline-conversation/setting")
	if !app.Find(toggle).Props.Checked {
		t.Fatal("conversations are not kept from the start")
	}
	app.Press(toggle)
	app.WaitUntil(5*time.Second, func() bool { return !app.Find(toggle).Props.Checked })
	fixture.WaitState(t, app, 5*time.Second, func() bool { return len(st.Sessions.GetUntracked()) == 0 })

	app, st = start("ws://127.0.0.1:1/ws")
	fixture.WaitState(t, app, 20*time.Second, func() bool { return st.ConnStatus.GetUntracked() != "connecting" })
	app.Settle()
	if n := fixture.ReadState(app, func() int { return len(st.Sessions.GetUntracked()) }); n != 0 {
		t.Fatalf("%d conversations are still there", n)
	}
}
