//go:build !js

package thread

import (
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
