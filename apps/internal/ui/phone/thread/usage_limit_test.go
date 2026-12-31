//go:build !js

package thread

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneUsageLimitIsSaidOnce ends a turn at the limit of the account: one card says so and offers the ways on, beside the provider's words in the thread.
func TestPhoneUsageLimitIsSaidOnce(t *testing.T) {
	const why = "You've hit your limit · resets 12:07am"
	rows := append(loginTurn(), protocol.TimelineItem{Type: protocol.TimelineError, Text: why})
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, rows, PhoneView)
	s.WaitFor("id:thread-failed", 3*time.Second)
	s.Post(func() {
		list := s.state.Sessions.GetUntracked()
		a := list[0]
		reset := s.state.Scope.WallTime().Add(time.Hour)
		a.Status, a.LastError, a.UsageLimit = protocol.SessionStatusError, why, &protocol.SessionUsageLimit{RunID: "t", ResetAt: &reset}
		s.state.Sessions.Set([]protocol.SessionSnapshot{a})
	})
	s.WaitFor("id:usage-limit-card", 3*time.Second)
	s.Settle()
	if s.Exists("id:thread-failed") {
		t.Error("a second card says that the turn failed")
	}
	if n := len(s.Query("text:" + why)); n != 1 {
		t.Errorf("the provider's words stand %d times", n)
	}
}

// TestACardOfAnotherChatSaysWhoseItIs has a second chat of the workspace at its usage limit. The chat on screen names it in a line, which opens the card, and says who asks to run a command.
func TestACardOfAnotherChatSaysWhoseItIs(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
	s.Post(func() {
		mine := s.state.Sessions.GetUntracked()[0]
		reset := s.state.Scope.WallTime().Add(time.Hour)
		other := protocol.SessionSnapshot{ID: "se-other", WorkspaceID: mine.WorkspaceID, Title: "Nightly check", Status: protocol.SessionStatusError, UsageLimit: &protocol.SessionUsageLimit{RunID: "t", ResetAt: &reset}}
		s.state.Sessions.Set([]protocol.SessionSnapshot{mine, other})
	})
	s.WaitFor("id:thread-other-chat", 3*time.Second)
	s.Find("id:thread-other-chat >> text:Nightly check")
	if s.Exists("id:usage-limit-card") {
		t.Error("the card of the other chat stands in this one")
	}
	s.Press("id:thread-other-chat")
	s.WaitFor("id:usage-limit-card", 3*time.Second)
	s.Post(func() { s.state.SelectedSessionID.Set("se-other") })
	s.WaitUntil(3*time.Second, func() bool { return !s.Exists("id:thread-other-chat") && s.Exists("id:usage-limit-card") })

	s.Post(func() {
		list := slices.Clone(s.state.Sessions.GetUntracked())
		list[1].Status, list[1].UsageLimit = protocol.SessionStatusRunning, nil
		list[1].PendingPermissions = []protocol.SessionPermissionRequest{{ID: "p1", SessionID: "se-other", ToolName: "Bash", Command: "make deploy", CreatedAt: time.Now()}}
		s.state.Sessions.Set(list)
	})
	s.WaitFor("id:request-text", 3*time.Second)
	if s.Exists("id:request-chat") {
		t.Error("the chat names itself in its own request")
	}
	s.Post(func() { s.state.SelectedSessionID.Set(s.state.Sessions.GetUntracked()[0].ID) })
	s.WaitFor("id:request-chat >> text:Nightly check", 3*time.Second)
}
