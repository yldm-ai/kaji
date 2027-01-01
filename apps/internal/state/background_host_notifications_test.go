//go:build !js && !ios && !android

package state

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/client"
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
		Cwd:            t.TempDir(),
		Title:          "Remote Build",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Build Task"},
		InitialPrompt:  "Run shell verification with permission",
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

// A daemon can be linked to a computer that the app has a session to as well. The list of that link is not read again, and must not take the notification of a session that still waits.
func TestNoticeStaysForAComputerReachedTwoWays(t *testing.T) {
	app, s := startNoticeApp(t, 0, false)
	waiting := protocol.SessionSnapshot{ID: "a", WorkspaceID: "w", AttentionRequired: true, AttentionReason: protocol.AttentionPermission}
	direct := RemoteHost{ID: "build", Name: "Build", ServerID: "srv-build", Sessions: []protocol.SessionSnapshot{waiting}}
	link := RemoteHost{ID: "link", Name: "Build", ServerID: "srv-build", Hub: true, Sessions: []protocol.SessionSnapshot{{ID: "a", WorkspaceID: "w"}}}
	s.RemoteSessions.Set(map[string]RemoteHost{"build": direct, "link": link})
	app.Settle()
	s.handleSessionAttentionOn("build", attention("a", protocol.AttentionPermission))
	app.Settle()
	direct.Workspaces = []protocol.Workspace{{ID: "w", Title: "Release"}}
	s.RemoteSessions.Set(map[string]RemoteHost{"build": direct, "link": link})
	app.Settle()
	if ids := noticeIDs(app.Notifications); !slices.Equal(ids, []string{"session:a"}) {
		t.Fatalf("while the session waits, the notifications are %v", ids)
	}
	waiting.AttentionRequired = false
	direct.Sessions = []protocol.SessionSnapshot{waiting}
	s.RemoteSessions.Set(map[string]RemoteHost{"build": direct, "link": link})
	app.Settle()
	if ids := noticeIDs(app.Notifications); len(ids) != 0 {
		t.Fatalf("once it was answered, the notifications are %v", ids)
	}
}

// startTwoComputers runs the app on one daemon with a session to another, "build", and returns their owners.
func startTwoComputers(t *testing.T) (s *AppState, app *nsgotest.App, here, build *client.Client) {
	t.Helper()
	activeDaemon, here := startPairingDaemon(t)
	buildDaemon, build := startPairingDaemon(t)
	s, app = startDesktopMultiHost(t, activeDaemon.WSURL(), HostEntry{ID: "build", Name: "BuildBox", URL: buildDaemon.WSURL()})
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "connected" && s.answers("build")
	})
	return s, app, here, build
}

// The session goes on waiting when the user looks at another computer, and so does its notification.
func TestNoticeStaysWhenTheUserGoesToAnotherComputer(t *testing.T) {
	app, s := startNoticeApp(t, 0, false)
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", WorkspaceID: "w", AttentionRequired: true, AttentionReason: protocol.AttentionPermission}})
	app.Settle()
	s.handleSessionAttention(attention("a", protocol.AttentionPermission))
	app.Settle()
	s.Scope.Batch(func() {
		left := RemoteHost{ID: "here", Name: "Here", ServerID: "srv-here", Sessions: s.Sessions.GetUntracked()}
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "b", WorkspaceID: "v"}})
		s.RemoteSessions.Set(map[string]RemoteHost{"here": left})
	})
	app.Settle()
	if ids := noticeIDs(app.Notifications); !slices.Equal(ids, []string{"session:a"}) {
		t.Fatalf("on the other computer the notifications are %v", ids)
	}
	s.RemoteSessions.Set(map[string]RemoteHost{"here": {ID: "here", Name: "Here", ServerID: "srv-here", Sessions: []protocol.SessionSnapshot{{ID: "a", WorkspaceID: "w"}}}})
	app.Settle()
	if ids := noticeIDs(app.Notifications); len(ids) != 0 {
		t.Fatalf("once it was answered there, the notifications are %v", ids)
	}
}

// A schedule that failed on another computer is looked for there.
func TestAutomationNoticeOpensItsComputer(t *testing.T) {
	s, app, _, _ := startTwoComputers(t)
	app.Post(func() {
		s.handleAutomationAttentionOn("build", protocol.AutomationAttentionEvent{Kind: protocol.AutomationSchedule, ID: "nightly", Name: "Nightly", Reason: protocol.AttentionError, ShouldNotify: true})
	})
	opened := false
	app.Post(func() {
		s.OpenNotificationTarget(protocol.AutomationNotificationID(protocol.AutomationSchedule, "nightly"), func() { opened = true })
	})
	app.WaitUntil(20*time.Second, func() bool { return opened })
	if host, nav := s.ActiveHostID.GetUntracked(), s.ActiveNav.GetUntracked(); host != "build" || nav != NavAutomations {
		t.Fatalf("the notification opened %q on %q", nav, host)
	}
}

// A notification stays on screen when the app is started again, and then only the alerts of the computers tell where it came from.
func TestAutomationNoticeOfAnEarlierStartOpensItsComputer(t *testing.T) {
	s, app, _, _ := startTwoComputers(t)
	opened := false
	app.Post(func() {
		s.updateRemoteHost("build", func(h *RemoteHost) {
			h.Alerts = []protocol.AutomationAlert{{Automation: protocol.AutomationSchedule, ID: "nightly", Name: "Nightly", Reason: protocol.AttentionError}}
		})
		s.OpenNotificationTarget(protocol.AutomationNotificationID(protocol.AutomationSchedule, "nightly"), func() { opened = true })
	})
	app.WaitUntil(20*time.Second, func() bool { return opened })
	if host, nav := s.ActiveHostID.GetUntracked(), s.ActiveNav.GetUntracked(); host != "build" || nav != NavAutomations {
		t.Fatalf("the notification opened %q on %q", nav, host)
	}
}

// The app may be started by a press on the notification of a terminal, before the computer of the terminal has answered.
func TestPressedTerminalWaitsForItsComputer(t *testing.T) {
	s, app, _, _ := startTwoComputers(t)
	app.Post(func() { s.WatchPendingSessionLinks(s.Scope) })
	app.Post(func() {
		// Nothing listens there, so that the test says when the computer answers.
		s.Hosts.Set(append(slices.Clone(s.Hosts.GetUntracked()), HostEntry{ID: "late", Name: "Late", URL: "ws://127.0.0.1:1"}))
		s.SyncBackgroundHosts()
	})
	lists := 0
	app.Post(func() {
		lists = s.sessionLists
		s.OpenNotificationTarget(protocol.TerminalNotificationID("w-late", "t"), func() {})
	})
	app.WaitUntil(20*time.Second, func() bool { return s.sessionLists > lists })
	// Any news of a computer looks for the terminal again.
	app.Post(func() { s.upsertRemoteWorkspace("build", protocol.Workspace{ID: "other", Title: "Other"}) })
	app.Settle()
	if s.Lifecycle.pressed.GetUntracked() == nil {
		t.Fatal("the press was given up before the computer had answered")
	}
	app.Post(func() {
		next := cloneRemoteHosts(s.RemoteSessions.GetUntracked())
		next["late"] = RemoteHost{ID: "late", Name: "Late", ServerID: "srv-late", Workspaces: []protocol.Workspace{{ID: "w-late"}}}
		s.RemoteSessions.Set(next)
	})
	app.WaitUntil(20*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "late" })
}

// A move that the computer refuses takes back what it did, and nothing that came after it.
func TestFailedMoveKeepsANewerOne(t *testing.T) {
	s, app, _, _ := startTwoComputers(t)
	column := func(id string) protocol.WorkspaceBoardStatus {
		for _, w := range s.RemoteSessions.GetUntracked()["build"].Workspaces {
			if w.ID == id {
				return w.BoardStatus
			}
		}
		return ""
	}
	put := func(id string, status protocol.WorkspaceBoardStatus) {
		s.upsertRemoteWorkspace("build", protocol.Workspace{ID: id, Title: id, BoardStatus: status, Sequence: 1})
	}
	app.Post(func() {
		put("moved", protocol.BoardTodo)
		put("left", protocol.BoardTodo)
		s.SetHostWorkspaceBoardStatus("build", "moved", protocol.BoardInReview)
		s.SetHostWorkspaceBoardStatus("build", "left", protocol.BoardInReview)
		put("moved", protocol.BoardDone)
	})
	app.WaitUntil(20*time.Second, func() bool { return column("left") == protocol.BoardTodo })
	app.WaitUntil(20*time.Second, func() bool { return column("moved") != protocol.BoardInReview })
	time.Sleep(500 * time.Millisecond)
	app.Settle()
	if got := column("moved"); got != protocol.BoardDone {
		t.Fatalf("the refused move put the workspace into %q", got)
	}
}

// A move cannot reach a computer that is away, and the card stays where it is. The user is told why.
func TestMoveOnAComputerThatIsAwaySaysSo(t *testing.T) {
	s, app, _, _ := startTwoComputers(t)
	app.Post(func() {
		next := cloneRemoteHosts(s.RemoteSessions.GetUntracked())
		h := next["build"]
		h.Status = RemoteOffline
		next["build"] = h
		s.RemoteSessions.Set(next)
		s.mu.Lock()
		cl := s.client
		s.client = nil
		s.mu.Unlock()
		for _, host := range []string{"build", ""} {
			s.Toasts.DismissAll()
			told := countToasts(s)
			s.SetHostWorkspaceBoardStatus(host, "moved", protocol.BoardInReview)
			if told() != 1 {
				t.Errorf("computer %q: the user was not told that the move did not happen", host)
			}
		}
		s.mu.Lock()
		s.client = cl
		s.mu.Unlock()
	})
	app.Settle()
}

// An agent in a terminal of another computer asks, and is answered there: its notification has nothing left to say.
func TestTerminalNoticeOfAnotherComputerGoesOnceAnswered(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s, app, _, build := startTwoComputers(t)
	app.Post(func() { s.UpdateNotifications(func(p *protocol.NotificationPreferences) { p.Enabled = true }) })
	app.Settle()
	info, err := build.CreateTerminal(t.Context(), protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	report := terminalReporter(t, build, info.ID)
	report(protocol.HookActivityNeedsInput)
	id := protocol.TerminalNotificationID(info.WorkspaceID, info.ID)
	app.WaitUntil(20*time.Second, func() bool { return slices.Contains(noticeIDs(app.Notifications), id) })
	report(protocol.HookActivityRunning)
	app.WaitUntil(20*time.Second, func() bool { return !slices.Contains(noticeIDs(app.Notifications), id) })
}

// terminalReporter returns a function that reports activity as the hooks of an agent in the terminal do.
func terminalReporter(t *testing.T, cl *client.Client, terminalID string) func(state string) {
	t.Helper()
	env := filepath.Join(t.TempDir(), "env")
	var token, url string
	for try := 0; url == ""; try++ {
		if try > 600 {
			t.Fatal("the terminal did not write its environment")
		}
		// A shell that is slow to start can drop what was typed before its first prompt.
		if try%100 == 0 {
			if err := cl.SendTerminalInput(t.Context(), terminalID, "printf '%s %s ' \"$KAJI_ACTIVITY_TOKEN\" \"$KAJI_TERMINAL_ACTIVITY_URL\" > '"+env+"'\r"); err != nil {
				t.Fatal(err)
			}
		}
		b, _ := os.ReadFile(env)
		if fields := strings.Fields(string(b)); len(fields) == 2 && strings.HasSuffix(string(b), " ") {
			token, url = fields[0], fields[1]
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	return func(state string) {
		t.Helper()
		body, _ := json.Marshal(protocol.TerminalActivityReport{TerminalID: terminalID, Token: token, State: state})
		resp, err := http.Post(url, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if _ = resp.Body.Close(); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("report %s: %s", state, resp.Status)
		}
	}
}

// What was answered while the computer was away shows in its list. A terminal that never told of its activity says nothing about its notification.
func TestTerminalNoticesFollowTheListOfTheirComputer(t *testing.T) {
	app, s := startNoticeApp(t, 0, false)
	terminal := func(id, reason string) protocol.TerminalInfo {
		return protocol.TerminalInfo{ID: id, WorkspaceID: "w", Active: true, Activity: &protocol.TerminalActivity{AttentionReason: reason}}
	}
	notices := remoteTerminalNotices{}
	for _, id := range []string{"answered", "ended", "waiting", "untold"} {
		if id != "untold" {
			notices.note(s, terminal(id, protocol.TerminalAttentionNeedsInput))
		}
		s.handleTerminalAttentionOn("build", protocol.TerminalAttentionEvent{WorkspaceID: "w", TerminalID: id, Reason: protocol.TerminalAttentionNeedsInput, ShouldNotify: true})
	}
	app.Settle()
	notices.list(s, []protocol.TerminalInfo{terminal("answered", ""), terminal("waiting", protocol.TerminalAttentionNeedsInput), {ID: "untold", WorkspaceID: "w", Active: true}})
	app.Settle()
	if ids := noticeIDs(app.Notifications); !slices.Equal(ids, []string{"terminal:w:waiting", "terminal:w:untold"}) {
		t.Errorf("the notifications are %v, want those of the terminals that wait", ids)
	}
}

// TestDesktopNotifiesForALinkedHost has a session ask on a computer that only the daemon of the app is linked to. The app lists that computer through its daemon, and nothing there knows the app.
func TestDesktopNotifiesForALinkedHost(t *testing.T) {
	control, controlOwner := startPairingDaemon(t)
	linked, linkedOwner := startPairingDaemon(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	ask := func(title string) string {
		t.Helper()
		made, err := linkedOwner.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo", Title: title}, InitialPrompt: "Run shell verification with permission"})
		if err != nil || made.Session == nil {
			t.Fatalf("create %s: %v", title, err)
		}
		return made.Session.ID
	}
	old := ask("Asked before")
	// A list from before it asks would make its request news.
	for {
		snap, err := linkedOwner.GetSession(ctx, old)
		if err != nil {
			t.Fatal(err)
		}
		if len(snap.PendingPermissions) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := controlOwner.AddHubHost(ctx, protocol.ConnectedHost{Name: "Mill", URL: linked.WSURL()}); err != nil {
		t.Fatal(err)
	}

	s, app := startDesktopMultiHost(t, control.WSURL())
	// lists advances the clock of the app, which asks for the lists again after a while.
	lists := func(what string, done func() bool) {
		t.Helper()
		for end := time.Now().Add(40 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			app.Advance(time.Second)
			if done() {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("no %s: %+v", what, app.Notifications)
			}
		}
	}
	waits := func(id string) bool {
		_, ok := s.remoteHostOf(id)
		return ok && s.waitsElsewhere(id)
	}
	noticeOf := func(id string) (core.Notification, bool) {
		i := slices.IndexFunc(app.Notifications, func(n core.Notification) bool { return n.ID == protocol.SessionNotificationID(id) })
		if i < 0 {
			return core.Notification{}, false
		}
		return app.Notifications[i], true
	}
	lists("list of the linked computer", func() bool { return waits(old) })
	app.Post(func() {
		prefs := s.NotificationPreferences()
		prefs.Enabled, prefs.Events.SessionPermission = true, true
		s.SetNotificationPreferences(prefs)
	})
	app.Settle()

	asked := ask("Grind")
	lists("notification", func() bool { _, ok := noticeOf(asked); return ok })
	n, _ := noticeOf(asked)
	if !strings.HasPrefix(n.Title, "Mill · ") || !strings.HasSuffix(n.Title, "Grind") || n.Body != "" {
		t.Errorf("the notification reads %q, %q", n.Title, n.Body)
	}
	if n, ok := noticeOf(old); ok {
		t.Errorf("what waited when the app came is told as news: %+v", n)
	}
	count := len(app.Notifications)
	for range 30 {
		app.Advance(time.Second)
		time.Sleep(10 * time.Millisecond)
	}
	if got := len(app.Notifications); got != count {
		t.Errorf("it is told again with the next lists: %d notifications, want %d", got, count)
	}

	snap, err := linkedOwner.GetSession(ctx, asked)
	if err != nil || len(snap.PendingPermissions) == 0 {
		t.Fatalf("the session asks nothing: %+v, %v", snap, err)
	}
	if err := linkedOwner.ResolvePermission(ctx, protocol.PermissionResponseRequest{SessionID: asked, PermissionID: snap.PendingPermissions[0].ID, Decision: protocol.PermissionDeny}); err != nil {
		t.Fatal(err)
	}
	lists("end of the notification once it is answered there", func() bool { _, ok := noticeOf(asked); return !ok })
}
