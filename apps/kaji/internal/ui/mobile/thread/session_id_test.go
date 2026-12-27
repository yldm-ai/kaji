//go:build !js

package thread

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneThreadShowsAndCopiesItsSessionID opens a session: its ID stands under the header, a tap copies it, and another session brings its own.
func TestPhoneThreadShowsAndCopiesItsSessionID(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
	s.state.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		first, second := all[0], all[0]
		first.ID, second.ID = "se-1a2b3c4d", "se-5e6f7a8b"
		return []protocol.SessionSnapshot{first, second}
	})
	for _, id := range []string{"se-1a2b3c4d", "se-5e6f7a8b"} {
		s.state.OpenSession(id)
		s.WaitFor("id:thread-session-id >> text:"+id, 3*time.Second)
		s.spoken(t, "thread-session-id", "Copy session ID "+id)
		s.Press("id:thread-session-id")
		if s.Clipboard != id {
			t.Errorf("the tap copied %q, want %q", s.Clipboard, id)
		}
	}
}
