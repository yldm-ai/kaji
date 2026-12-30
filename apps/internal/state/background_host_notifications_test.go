//go:build !js && !ios && !android

package state

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func startDesktopMultiHost(t *testing.T, activeDaemonURL string, remotes ...HostEntry) (*AppState, *nsgotest.App) {
	t.Helper()
	stored := func(v any) string {
		b, err := json.Marshal(map[string]any{"version": 0, "value": v})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	list, err := json.Marshal(remotes)
	if err != nil {
		t.Fatal(err)
	}
	storage := map[string]string{
		"kaji.remoteHosts": stored(string(list)),
	}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetLocale("en")
		s = NewAppState(cx, BootOptions{DaemonURL: activeDaemonURL, SkipFirstRun: true})
		return core.View{}
	},
		nsgotest.Size(1280, 840),
		nsgotest.Environment(core.Environment{Locale: "en", Idiom: core.IdiomDesktop, NotificationActions: true, NotificationReply: true}),
		nsgotest.Storage(storage),
		nsgotest.Secrets(map[string]string{}),
		func(a *nsgotest.App) { a.NotificationPermission = core.NotificationsGranted },
	)
	return s, app
}

// TestDesktopNotifiesForBackgroundHost verifies that a desktop client connected to one active host
// still sends heartbeats to background hosts, receives SessionAttentionEvent from a non-active host,
// delivers a notification tagged with the remote host's name and ServerID, resolves remote permissions,
// and retires the notification once attention clears.
func TestDesktopNotifiesForBackgroundHost(t *testing.T) {
	activeDaemon, _ := startPairingDaemon(t)
	bgDaemon, bgOwner := startPairingDaemon(t)

	s, app := startDesktopMultiHost(t, activeDaemon.WSURL(),
		HostEntry{ID: "build", Name: "BuildBox", URL: bgDaemon.WSURL()},
	)

	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "connected" && s.answers("build")
	})
	bgInfo := bgOwner.ServerInfo()
	if bgInfo.ServerID == "" {
		t.Fatal("expected background daemon ServerInfo")
	}
	app.WaitUntil(10*time.Second, func() bool {
		return s.RemoteSessions.GetUntracked()["build"].ServerID == bgInfo.ServerID
	})

	// Ensure desktop notifications are enabled with immediate delivery.
	app.Post(func() {
		prefs := s.NotificationPreferences()
		prefs.Enabled = true
		prefs.Events.SessionPermission = true
		prefs.Events.SessionFinished = true
		s.SetNotificationPreferences(prefs)
	})
	app.Settle()

	// Trigger a real permission prompt on the non-active background daemon.
	wsResp, err := bgOwner.CreateWorkspace(context.Background(), protocol.CreateWorkspaceRequest{
		Cwd:           t.TempDir(),
		Title:         "Remote Build",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Build Task"},
		InitialPrompt: "Run shell verification with permission",
	})
	if err != nil {
		t.Fatal(err)
	}
	if wsResp.Session == nil {
		t.Fatal("expected initial session on background daemon")
	}
	remoteSessionID := wsResp.Session.ID

	// Wait for the desktop app to receive the background host's SessionAttentionEvent and post an OS notification.
	var delivered core.Notification
	app.WaitUntil(20*time.Second, func() bool {
		for _, n := range app.Notifications {
			if n.ID == "session:"+remoteSessionID {
				delivered = n
				return true
			}
		}
		return false
	})

	if !strings.HasPrefix(delivered.Title, "BuildBox · ") {
		t.Errorf("notification title = %q, want prefix %q", delivered.Title, "BuildBox · ")
	}
	if len(delivered.Actions) < 2 {
		t.Fatalf("expected Allow/Deny permission actions on background host notification, got %+v", delivered.Actions)
	}
	var allowReply notificationReply
	if err := json.Unmarshal([]byte(delivered.Actions[0].ID), &allowReply); err != nil {
		t.Fatalf("invalid permission action payload %q: %v", delivered.Actions[0].ID, err)
	}
	lp, ok := parseLivePress(allowReply.Permission)
	if !ok {
		t.Fatalf("expected livePress permission payload, got %q", allowReply.Permission)
	}
	if lp.Server != bgInfo.ServerID {
		t.Errorf("permission action Server = %q, want background host ServerID %q", lp.Server, bgInfo.ServerID)
	}
	if !lp.Allow || lp.Session != remoteSessionID {
		t.Errorf("unexpected livePress payload: %+v", lp)
	}

	// Wait until remote sessions snapshot includes the pending permission, then answer via notification action.
	app.WaitUntil(10*time.Second, func() bool {
		h := s.RemoteSessions.GetUntracked()["build"]
		for _, ag := range h.Sessions {
			if ag.ID == remoteSessionID && len(ag.PendingPermissions) > 0 {
				return true
			}
		}
		return false
	})

	app.Post(func() {
		if !s.answerNotificationReply(core.NotificationResponse{NotificationID: delivered.ID, ActionID: delivered.Actions[0].ID}, true) {
			t.Errorf("answerNotificationReply did not handle background host permission action")
		}
	})

	// Once the permission is resolved on bgDaemon, the remote session's pending permission clears.
	app.WaitUntil(15*time.Second, func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		snap, err := bgOwner.GetSession(ctx, remoteSessionID)
		return err == nil && len(snap.PendingPermissions) == 0
	})
}

// TestBackgroundHostBotsAndBoardStatus verifies that background hosts hydrate bots,
// reflect OnBotChanged updates in ClusterSortedBots, and support SetHostWorkspaceBoardStatus.
func TestBackgroundHostBotsAndBoardStatus(t *testing.T) {
	activeDaemon, activeOwner := startPairingDaemon(t)
	bgDaemon, bgOwner := startPairingDaemon(t)

	if _, err := activeOwner.CreateBot(context.Background(), protocol.BotCreateRequest{
		Name: "AlphaLocal", Provider: "demo",
	}); err != nil {
		t.Fatal(err)
	}
	bgBot, err := bgOwner.CreateBot(context.Background(), protocol.BotCreateRequest{
		Name: "BetaRemote", Provider: "demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	wsResp, err := bgOwner.CreateWorkspace(context.Background(), protocol.CreateWorkspaceRequest{
		Cwd:   t.TempDir(),
		Title: "Remote Board Card",
	})
	if err != nil {
		t.Fatal(err)
	}

	s, app := startDesktopMultiHost(t, activeDaemon.WSURL(),
		HostEntry{ID: "build", Name: "BuildBox", URL: bgDaemon.WSURL()},
	)

	app.WaitUntil(20*time.Second, func() bool {
		if s.ConnStatus.GetUntracked() != "connected" || !s.answers("build") {
			return false
		}
		bots := core.Untracked(s.Scope, s.Bots.ClusterSortedBots)
		var sawLocal, sawRemote bool
		for _, hb := range bots {
			if hb.HostID == "" && hb.Bot.Name == "AlphaLocal" {
				sawLocal = true
			}
			if hb.HostID == "build" && hb.HostName == "BuildBox" && hb.Bot.ID == bgBot.ID {
				sawRemote = true
			}
		}
		return sawLocal && sawRemote
	})

	// Create another bot on the background host after connection and verify OnBotChanged updates it.
	gammaBot, err := bgOwner.CreateBot(context.Background(), protocol.BotCreateRequest{
		Name: "GammaLive", Provider: "demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(15*time.Second, func() bool {
		for _, hb := range core.Untracked(s.Scope, s.Bots.ClusterSortedBots) {
			if hb.HostID == "build" && hb.Bot.ID == gammaBot.ID {
				return true
			}
		}
		return false
	})

	// Update board status of the remote workspace and verify it persists on bgDaemon.
	app.Post(func() {
		s.SetHostWorkspaceBoardStatus("build", wsResp.Workspace.ID, protocol.BoardInReview)
	})
	app.WaitUntil(15*time.Second, func() bool {
		list, err := bgOwner.ListWorkspaces(context.Background(), false)
		if err != nil {
			return false
		}
		for _, w := range list {
			if w.ID == wsResp.Workspace.ID && w.BoardStatus == protocol.BoardInReview {
				return true
			}
		}
		return false
	})
}
