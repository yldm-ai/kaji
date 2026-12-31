//go:build !js && !ios && !android

package state

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A phone whose connections died in the background renews them when the system lets it look, tells once what waits there without a word of the conversation, and does nothing while it is on screen, once the user turned it off or without a window.
func TestThePhoneLooksInTheBackground(t *testing.T) {
	d, owner := startPairingDaemon(t)
	made, err := owner.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Parser"})
	if err != nil {
		t.Fatal(err)
	}
	talk := func() string {
		a, err := owner.CreateSession(t.Context(), protocol.CreateSessionRequest{WorkspaceID: made.Workspace.ID, Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	first, second, third := talk(), talk(), talk()
	link := newSleepyLink(t, d)
	hosts, err := json.Marshal([]HostEntry{{ID: "studio", Name: "Studio", URL: link.url}})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := json.Marshal(map[string]any{"version": 0, "value": string(hosts)})
	if err != nil {
		t.Fatal(err)
	}
	// The handler waits for the interface, which the test runs meanwhile.
	var app *nsgotest.App
	core.OnBackgroundRefresh(func(run *core.BackgroundRefresh) error {
		done := make(chan error, 1)
		go func() { done <- RefreshInBackground(run) }()
		var err error
		app.WaitUntil(30*time.Second, func() bool {
			select {
			case err = <-done:
				return true
			default:
				return false
			}
		})
		return err
	})
	t.Cleanup(func() { core.OnBackgroundRefresh(nil) })
	env := core.Environment{Idiom: core.IdiomPhone, Locale: "en"}
	var s *AppState
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Environment(env), nsgotest.BackgroundRefresh(), nsgotest.Secrets(map[string]string{}),
		nsgotest.Storage(map[string]string{"kaji.remoteHosts": string(stored), "kaji.lastHost": `{"version":0,"value":"studio"}`}),
		func(a *nsgotest.App) { a.NotificationPermission = core.NotificationsGranted })
	app.Post(func() {
		prefs := s.NotificationPreferences()
		prefs.Enabled, prefs.Events.SessionFinished = true, true
		s.SetNotificationPreferences(prefs)
	})
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "connected" && len(s.Sessions.GetUntracked()) == 3
	})
	if every := app.BackgroundRefreshInterval(); every != 15*time.Minute {
		t.Fatalf("the system is asked every %v", every)
	}

	finish := func(cl *client.Client, id string) {
		t.Helper()
		if _, err := cl.SendMessage(t.Context(), protocol.SendSessionMessageRequest{SessionID: id, Text: "Rename the parser"}); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.WaitForFinish(t.Context(), id, 20000); err != nil {
			t.Fatal(err)
		}
	}
	look := func() {
		t.Helper()
		if err := app.RunBackgroundRefresh(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	told := func() (ids []string) {
		for _, n := range app.Notifications {
			ids = append(ids, n.ID)
		}
		return ids
	}

	away := env
	away.Lifecycle = core.LifecycleBackground
	app.SetEnvironment(away)
	link.sleep()
	finish(owner, first)
	look()
	if len(app.Notifications) != 1 {
		t.Fatalf("told %q", told())
	}
	if n := app.Notifications[0]; n.ID != protocol.SessionNotificationID(first) || !strings.HasPrefix(n.Title, "Parser") || n.Body != "" || len(n.Actions) != 0 {
		t.Fatalf("told %+v", n)
	}
	if a := s.sessionUntracked(first); a == nil || !a.AttentionRequired {
		t.Fatal("the look ended before the app listed what waits")
	}
	look()
	if len(app.Notifications) != 1 {
		t.Fatalf("a second look told %q", told())
	}

	// The computer itself tells over a connection that works, so there must be none, also not one that the app makes meanwhile.
	app.SetEnvironment(env)
	link.setDown(true)
	finish(owner, second)
	look()
	if len(app.Notifications) != 1 {
		t.Fatalf("on screen it told %q", told())
	}
	// The app has to hear of it while it is on screen: what it hears first when it is away it tells, with or without the refresh.
	link.setDown(false)
	app.Post(func() { s.checkConnections(false) })
	app.WaitUntil(30*time.Second, func() bool {
		a := s.sessionUntracked(second)
		return a != nil && a.AttentionRequired
	})

	app.SetEnvironment(away)
	app.Post(func() {
		if err := s.Refresh.SetOn(false); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if every := app.BackgroundRefreshInterval(); every != 0 {
		t.Fatalf("turned off, the system is still asked every %v", every)
	}
	link.setDown(true)
	finish(owner, third)
	look()
	if len(app.Notifications) != 1 {
		t.Fatalf("turned off it told %q", told())
	}

	window := refreshWindow.Swap(nil)
	defer refreshWindow.Store(window)
	if err := app.RunBackgroundRefresh(context.Background()); err != nil {
		t.Fatalf("without a window: %v", err)
	}
}

// TestThePhoneIsToldOfRequestsAndLinkedComputers lets the phone look while a session asks for a permission on the computer it is paired with, and another one on a computer that only that one is linked to.
func TestThePhoneIsToldOfRequestsAndLinkedComputers(t *testing.T) {
	entry, entryOwner := startPairingDaemon(t)
	far, farOwner := startPairingDaemon(t)
	if _, err := entryOwner.AddHubHost(t.Context(), protocol.ConnectedHost{Name: "Mill", URL: far.WSURL()}); err != nil {
		t.Fatal(err)
	}
	talk := func(cl *client.Client, title string) string {
		t.Helper()
		made, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo", Title: title}})
		if err != nil || made.Session == nil {
			t.Fatalf("create %s: %v", title, err)
		}
		return made.Session.ID
	}
	near, away := talk(entryOwner, "Near"), talk(farOwner, "Away")
	link := newSleepyLink(t, entry)
	hosts, err := json.Marshal([]HostEntry{{ID: "studio", Name: "Studio", URL: link.url}})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := json.Marshal(map[string]any{"version": 0, "value": string(hosts)})
	if err != nil {
		t.Fatal(err)
	}
	env := core.Environment{Idiom: core.IdiomPhone, Locale: "en"}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Environment(env), nsgotest.BackgroundRefresh(), nsgotest.Secrets(map[string]string{}),
		nsgotest.Storage(map[string]string{"kaji.remoteHosts": string(stored), "kaji.lastHost": `{"version":0,"value":"studio"}`}),
		func(a *nsgotest.App) { a.NotificationPermission = core.NotificationsGranted })
	app.Post(func() {
		prefs := s.NotificationPreferences()
		prefs.Enabled, prefs.Events.SessionPermission = true, true
		s.SetNotificationPreferences(prefs)
	})
	app.WaitUntil(20*time.Second, func() bool {
		_, listed := s.remoteHostOf(away)
		return listed && s.sessionUntracked(near) != nil
	})

	env.Lifecycle = core.LifecycleBackground
	app.SetEnvironment(env)
	link.sleep()
	for id, cl := range map[string]*client.Client{near: entryOwner, away: farOwner} {
		if _, err := cl.SendMessage(t.Context(), protocol.SendSessionMessageRequest{SessionID: id, Text: "Run shell verification with permission"}); err != nil {
			t.Fatal(err)
		}
		for asked := false; !asked; time.Sleep(20 * time.Millisecond) {
			a, err := cl.GetSession(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			asked = len(a.PendingPermissions) > 0
		}
	}
	for range 2 {
		done := make(chan struct{})
		go func() {
			defer close(done)
			ctx, cancel := context.WithTimeout(t.Context(), refreshDeadline)
			defer cancel()
			s.Refresh.look(ctx)
		}()
		app.WaitUntil(30*time.Second, func() bool {
			select {
			case <-done:
				return true
			default:
				return false
			}
		})
	}
	titles := map[string]string{}
	for _, n := range app.Notifications {
		titles[n.ID] = n.Title
	}
	asks := locales.In("en").NotifyTitleSessionPermission()
	want := map[string]string{protocol.SessionNotificationID(near): asks + " · Near", protocol.SessionNotificationID(away): "Mill · " + asks + " · Away"}
	if len(app.Notifications) != 2 || !maps.Equal(titles, want) {
		t.Fatalf("told %q in %d notifications, want %q", titles, len(app.Notifications), want)
	}
}
