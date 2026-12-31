//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestWhatIsPressedSaysThereIsNoConnection presses what the app still shows while it connects to the computer again.
func TestWhatIsPressedSaysThereIsNoConnection(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	app.Post(func() {
		s.SelectedWorkspaceID.Set("a")
		s.mu.Lock()
		s.client = nil
		s.mu.Unlock()
	})
	app.Settle()
	why := "text:" + core.Untracked(s.Scope, func() string { return locales.DaemonNotConnected(s.Scope) })
	ws := protocol.Workspace{ID: "a", Cwd: "/a"}
	until := time.Now().Add(time.Hour)
	for name, press := range map[string]func(){
		"archive a session":       func() { s.ArchiveSession("session-a") },
		"fork a session":          func() { s.ForkSession("session-a", 0) },
		"rewind a session":        func() { s.RewindSession("session-a", 3) },
		"compact a session":       func() { s.CompactSession("session-a", "") },
		"limit a session":         func() { s.SetSessionLimits(protocol.SessionLimitsSetRequest{SessionID: "session-a"}) },
		"mute a session":          func() { s.SetSessionMute("session-a", true, nil) },
		"send a queued message":   func() { s.SendQueuedMessageNow("session-a", "m") },
		"pause a goal":            func() { s.SetSessionGoalPaused("session-a", true) },
		"review a session":        func() { s.Reviews.Start("session-a", protocol.ReviewScopeBranch, nil, "") },
		"pin a workspace":         func() { s.Shell.TogglePin("a") },
		"color a workspace":       func() { s.SetWorkspaceColor("a", "") },
		"mark a workspace unread": func() { s.MarkWorkspaceUnread("a") },
		"restore a workspace":     func() { s.UnarchiveWorkspace("a") },
		"wake a workspace":        func() { s.WakeWorkspace("a") },
		"snooze workspaces":       func() { s.Shell.SnoozeWorkspaces([]string{"a"}, until, false) },
		"label a workspace":       func() { s.ToggleWorkspaceLabel("a", "label", true) },
		"trust a workspace":       func() { s.TrustWorkspace("a") },
		"add a folder":            func() { s.setWorkspaceFolders(ws, []string{"/b"}, nil) },
		"close a terminal":        func() { s.KillTerminal("t") },
		"open a terminal":         func() { s.CreateAndAttachTerminal() },
		"delete a file":           func() { s.DeleteEntry("a.txt", false, nil, nil) },
		"delete a schedule":       func() { s.DeleteSchedule("schedule") },
		"end a swarm":             func() { s.EndSwarm("swarm") },
		"tell a swarm":            func() { s.TellSwarm("swarm", "", "go on", func(bool) {}) },
		"pause a bot":             func() { s.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: "bot"}) },
		"delete a bot":            func() { s.Bots.DeleteBot("bot", false) },
		"stop a group":            func() { s.Bots.StopGroup("group") },
		"measure the storage":     func() { s.OpenDaemonStorage() },
		"restart the daemon":      func() { s.RestartDaemon() },
		"change a setting":        func() { s.SetProviderFallback(true) },
	} {
		app.Post(s.Toasts.DismissAll)
		app.WaitForGone(why, 5*time.Second)
		app.Post(press)
		app.Settle()
		if !app.Exists(why) {
			t.Errorf("nothing says why it did not %s", name)
		}
	}
	if said := "text:/" + core.Untracked(s.Scope, func() string { return locales.InboxSnoozedOne(s.Scope, "") }) + "/"; app.Exists(said) {
		t.Error("says that a workspace is snoozed")
	}
}

// TestStorageSaysThatTheConnectionBroke loses the connection while the daemon's storage is measured, and has another one before that is known.
func TestStorageSaysThatTheConnectionBroke(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.hold(protocol.MsgStorageUsageReq)
	st := s.Lifecycle.Storage
	app.Post(s.OpenDaemonStorage)
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgStorageUsageReq) == 1 })
	app.Post(func() {
		old := s.Client()
		s.mu.Lock()
		s.client = nil
		s.mu.Unlock()
		_ = old.Close()
	})
	app.WaitUntil(5*time.Second, func() bool { return st.Err.GetUntracked() != "" })
}
