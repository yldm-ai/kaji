//go:build !js

package thread

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// said is n turns of a prompt and a reply long enough to fill a third of the screen.
func said(from, to int) []protocol.TimelineRow {
	var rows []protocol.TimelineRow
	for i := from; i <= to; i++ {
		at := time.Now().Add(time.Duration(i-200) * time.Minute)
		rows = append(rows,
			protocol.TimelineRow{SessionID: "a", Sequence: int64(2*i - 1), Timestamp: at, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: fmt.Sprintf("Question %d", i)}},
			protocol.TimelineRow{SessionID: "a", Sequence: int64(2 * i), Timestamp: at, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: fmt.Sprint(i), Text: fmt.Sprintf("Answer %d. ", i) + strings.Repeat("A sentence that says something about it. ", 14)}})
	}
	return rows
}

// TestPhoneConversationShowsWhatIsNew leaves a conversation and comes back once more has arrived: a line stands above it, a button leads up to the line and counts the messages, and goes once the line has been seen.
func TestPhoneConversationShowsWhatIsNew(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 700}, nil, PhoneView)
	put := func(rows []protocol.TimelineRow) {
		s.Post(func() {
			s.state.TimelineSignal("a").Set(rows)
			v := s.state.TimelineView("a")
			v.Loaded.Set(true)
			v.Status.Set(state.TimelineSynced)
		})
		s.Settle()
	}
	lifecycle := func(l core.Lifecycle) {
		s.SetEnvironment(core.Environment{Locale: "en", OS: core.OSIOS, Idiom: core.IdiomPhone, Lifecycle: l})
		s.Settle()
	}
	put(said(1, 6))
	if s.Exists("id:unread-line") || s.Exists("id:thread-new") {
		t.Fatal("a conversation read to its end has something new")
	}

	lifecycle(core.LifecycleBackground)
	put(said(1, 10))
	lifecycle(core.LifecycleActive)
	if !s.Exists("id:unread-line") {
		t.Fatal("nothing marks what arrived in the background")
	}
	if got := s.Find("id:thread-new").Props.Label; got != "4 new" {
		t.Fatalf("the button says %q, want 4 new", got)
	}
	s.Press("id:thread-new")
	s.Advance(time.Second)
	s.Settle()
	line, page := s.Find("id:unread-line").WindowFrame(), s.Find("id:session-conversation").WindowFrame()
	if line.Origin.Y < page.Origin.Y || line.Origin.Y > page.Origin.Y+page.Size.Height/2 {
		t.Fatalf("the line stands at %v of a page at %v", line, page)
	}
	if next := s.Find("text:/^Answer 7/").WindowFrame(); next.Origin.Y < line.Origin.Y || next.Origin.Y > line.Origin.Y+60 {
		t.Errorf("answer 7 at %v, the line at %v", next, line)
	}
	if s.Exists("id:thread-new") {
		t.Error("the button stays although the line has been seen")
	}

	// What comes in below while the user reads further up is counted at the way down.
	put(said(1, 12))
	if got := s.Find("id:thread-latest").Props.Label; !strings.HasSuffix(got, ", 2 new") {
		t.Errorf("the way down says %q", got)
	}
	s.Press("id:thread-latest")
	s.Settle()
	if s.Exists("id:thread-latest") || !s.Exists("id:unread-line") {
		t.Error("the end of the conversation does not hold, or the line went while it was open")
	}

	// Nothing has arrived since, so the next visit has no button. One more message moves the line.
	lifecycle(core.LifecycleBackground)
	put(said(1, 13))
	lifecycle(core.LifecycleActive)
	if s.Exists("id:thread-new") && s.Find("id:thread-new").Props.Label != "1 new" {
		t.Errorf("the button says %q", s.Find("id:thread-new").Props.Label)
	}
	if next := s.Find("text:/^Answer 13/").WindowFrame().Origin.Y - s.Find("id:unread-line").WindowFrame().Origin.Y; next < 0 || next > 60 {
		t.Errorf("answer 13 stands %v below the line", next)
	}
}
