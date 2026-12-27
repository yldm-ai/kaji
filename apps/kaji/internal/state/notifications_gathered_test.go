//go:build ((darwin && !ios) || (linux && !android) || windows) && (amd64 || arm64)

package state

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func startNoticeApp(t *testing.T, every int, scheduled bool) (*nsgotest.App, *AppState) {
	t.Helper()
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetLocale("en")
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{Idiom: core.IdiomPhone, ScheduledNotifications: scheduled}), nsgotest.Storage(map[string]string{}), nsgotest.Secrets(map[string]string{}), func(a *nsgotest.App) { a.NotificationPermission = core.NotificationsGranted })
	_ = s.NotifyFinishedEvery.Set(every)
	prefs := s.NotificationPreferences()
	prefs.Events.SessionFinished, prefs.Events.TerminalFinished = true, true
	s.SetNotificationPreferences(prefs)
	app.Settle()
	return app, s
}

func attention(id, reason string) protocol.SessionAttentionEvent {
	return protocol.SessionAttentionEvent{SessionID: id, Reason: reason, ShouldNotify: true, Notification: protocol.AttentionNotification{Body: "Done with " + id}}
}

func noticeIDs(list []core.Notification) []string {
	var ids []string
	for _, n := range list {
		ids = append(ids, n.ID)
	}
	return ids
}

// TestFinishesAreGathered has finishes come together after the interval, while what waits for the user comes at once.
func TestFinishesAreGathered(t *testing.T) {
	app, s := startNoticeApp(t, 15, true)
	due := app.Clock.WallTime().Add(15 * time.Minute)
	s.handleSessionAttention(attention("a", protocol.AttentionFinished))
	app.Settle()
	if p := app.PendingNotifications; len(app.Notifications) != 0 || len(p) != 1 || p[0].ID != "session:a" || !p[0].At.Equal(due) {
		t.Fatalf("after one finish: shown %+v, pending %+v", app.Notifications, p)
	}
	app.Advance(5 * time.Minute)
	s.handleSessionAttention(attention("b", protocol.AttentionFinished))
	s.handleSessionAttention(attention("b", protocol.AttentionFinished))
	s.handleTerminalAttention(protocol.TerminalAttentionEvent{WorkspaceID: "w", TerminalID: "t", Reason: protocol.TerminalAttentionFinished, ShouldNotify: true})
	s.handleSessionAttention(attention("c", protocol.AttentionPermission))
	app.Settle()
	if p := app.PendingNotifications; len(p) != 1 || p[0].ID != gatheredNotificationID || p[0].Title != "3 finished" || !p[0].At.Equal(due) {
		t.Fatalf("after three finishes: pending %+v", p)
	}
	if ids := noticeIDs(app.Notifications); !slices.Equal(ids, []string{"session:c"}) {
		t.Fatalf("the request for the user is not shown at once: %v", ids)
	}
	// Two were read on another device meanwhile, so what is left is a single one again.
	s.retireNotification("session:a")
	s.retireNotification("terminal:w:t")
	app.Settle()
	if ids := noticeIDs(app.PendingNotifications); !slices.Equal(ids, []string{"session:b"}) {
		t.Fatalf("after two were read: pending %v", ids)
	}
	app.Advance(10 * time.Minute)
	if ids := noticeIDs(app.Notifications); !slices.Contains(ids, "session:b") || len(app.PendingNotifications) != 0 {
		t.Fatalf("at the end of the interval: shown %v, pending %+v", ids, app.PendingNotifications)
	}
	// A session that asks before its finish was told asks at once, and the finish is not told anymore.
	s.handleSessionAttention(attention("e", protocol.AttentionFinished))
	s.handleSessionAttention(attention("e", protocol.AttentionPermission))
	app.Settle()
	if ids := noticeIDs(app.Notifications); !slices.Contains(ids, "session:e") || len(app.PendingNotifications) != 0 {
		t.Fatalf("after a request that follows a finish: shown %v, pending %+v", ids, app.PendingNotifications)
	}
	// The next finish begins an interval of its own.
	s.handleSessionAttention(attention("d", protocol.AttentionFinished))
	app.Settle()
	if p := app.PendingNotifications; len(p) != 1 || p[0].ID != "session:d" || !p[0].At.Equal(app.Clock.WallTime().Add(15*time.Minute)) {
		t.Fatalf("after the interval: pending %+v", p)
	}
	s.retireNotification("session:d")
	app.Settle()
	if len(app.PendingNotifications) != 0 {
		t.Fatalf("a finish that was read still comes: %+v", app.PendingNotifications)
	}
}

// TestFinishesComeAtOnce covers the default and a system that shows nothing later.
func TestFinishesComeAtOnce(t *testing.T) {
	for _, c := range []struct {
		every     int
		scheduled bool
	}{{0, true}, {15, false}} {
		app, s := startNoticeApp(t, c.every, c.scheduled)
		s.handleSessionAttention(attention("a", protocol.AttentionFinished))
		app.Settle()
		if ids := noticeIDs(app.Notifications); !slices.Equal(ids, []string{"session:a"}) || len(app.PendingNotifications) != 0 {
			t.Errorf("%+v: shown %v, pending %+v", c, ids, app.PendingNotifications)
		}
	}
}
