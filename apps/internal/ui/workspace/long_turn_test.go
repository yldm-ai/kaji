package workspace

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The rows of a long turn are kept from piece to piece. Whatever changes about a step after others have followed it still reaches the screen: its result, its words, what changes while it is folded away, the language and the colors.
func TestALongTurnShowsWhatChangesLate(t *testing.T) {
	const group = transcript + " >> id:tool-group"
	s := startReading(t)
	step := func(i int, status protocol.ToolCallStatus, command string) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "a", Sequence: int64(i + 1), Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", CallID: fmt.Sprint(i), ToolStatus: status, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: command}}}
	}
	rows := []protocol.TimelineRow{{SessionID: "a", Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Check every package"}}}
	for i := 1; i <= 12; i++ {
		status := protocol.ToolCallCompleted
		if i == 3 {
			status = protocol.ToolCallRunning
		}
		rows = append(rows, step(i, status, fmt.Sprintf("check package %d.", i)))
	}
	rows = append(rows, protocol.TimelineRow{SessionID: "a", Sequence: 14, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Streaming: true, Text: "So far"}})
	// The app changes rows in place and sets the same list again.
	set := func(change func()) {
		t.Helper()
		s.Post(func() {
			change()
			s.state.TimelineSignal("a").Set(rows)
		})
		s.Settle()
	}
	pieces := 0
	piece := func() {
		t.Helper()
		pieces++
		set(func() { rows[13].Item.Text = fmt.Sprintf("So far %d", pieces) })
	}
	texts := func(selector string) string {
		t.Helper()
		var b strings.Builder
		var walk func(v *nsgotest.View)
		walk = func(v *nsgotest.View) {
			b.WriteString(v.Text + "\n")
			for _, c := range v.Children {
				walk(c)
			}
		}
		walk(s.Find(selector))
		return b.String()
	}
	says := func(when, selector, want, not string) {
		t.Helper()
		got := texts(selector)
		if !strings.Contains(got, want) {
			t.Errorf("%s nothing says %q: %q", when, want, got)
		}
		if not != "" && strings.Contains(got, not) {
			t.Errorf("%s it still says %q: %q", when, not, got)
		}
	}

	s.Post(func() {
		_ = s.state.Chat.Display.Set(string(chatview.DisplayCollapseTurns))
		s.state.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", Status: protocol.SessionStatusRunning}})
		s.state.Scope.SetLocale("en")
		s.state.Scope.SetAppearance(core.AppearanceLight)
		s.state.TimelineView("a").Loaded.Set(true)
		s.state.SelectedSessionID.Set("a")
	})
	piece()
	piece()

	set(func() { rows[3] = step(3, protocol.ToolCallFailed, "check package 3.") })
	says("after a result that came late", group, "1 failed", "")

	s.Press(group)
	piece()
	set(func() { rows[5] = step(5, protocol.ToolCallCompleted, "check the edited package.") })
	says("after a step was edited", transcript, "check the edited package.", "check package 5.")

	s.Press(group)
	s.Settle()
	set(func() { rows[7] = step(7, protocol.ToolCallFailed, "check the folded package.") })
	piece()
	says("after a folded step changed", group, "2 failed", "")
	s.Press(group)
	s.Settle()
	says("once the steps are open again", transcript, "check the folded package.", "check package 7.")

	light := s.Find(group).Style.BorderColor
	s.Post(func() { s.state.Scope.SetAppearance(core.AppearanceDark) })
	s.Settle()
	if dark := s.Find(group).Style.BorderColor; dark == light {
		t.Errorf("the group keeps the color %v in the dark", dark)
	}
	before := texts(group)
	s.Post(func() { s.state.Scope.SetLocale("ja") })
	s.Settle()
	says("in Japanese", group, "失敗", "failed")
	if texts(group) == before {
		t.Error("the group keeps its language")
	}
	piece()
	says("after the next piece", transcript, fmt.Sprintf("So far %d", pieces), "")
}
