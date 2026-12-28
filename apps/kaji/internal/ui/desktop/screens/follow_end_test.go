//go:build !js

package screens

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestBotConversationsFollowTheirEnd opens a conversation longer than its view, a bot's own and a group's, on its newest message, leaves a reader who scrolled up where they are, and goes on with whoever came back to the end.
func TestBotConversationsFollowTheirEnd(t *testing.T) {
	const line = "The night train leaves at nine and arrives at seven."
	for _, c := range []struct {
		name, scroll string
		open         func(*state.AppState)
		// say adds message n, and grow makes the last one longer, as a reply does while it is being written.
		say  func(s *state.AppState, n int)
		grow func(s *state.AppState)
	}{
		{"bot", "id:bot-home-messages", func(s *state.AppState) {
			s.Sessions.Set([]protocol.SessionSnapshot{{ID: "home"}})
			s.Bots.Bots.Set([]protocol.Bot{{ID: "luna", Name: "Luna", HomeSessionID: "home"}})
			s.Bots.SelectedBotID.Set("luna")
			s.Bots.ActiveTab.Set(state.BotTabHome)
		}, func(s *state.AppState, n int) {
			s.TimelineSignal("home").Update(func(rows []protocol.TimelineRow) []protocol.TimelineRow {
				return append(rows[:len(rows):len(rows)], protocol.TimelineRow{Sequence: int64(n), Item: protocol.TimelineItem{ID: fmt.Sprint("m", n), Type: protocol.TimelineAssistantMessage, Text: fmt.Sprintf("Message %d. %s", n, line)}})
			})
		}, func(s *state.AppState) {
			s.TimelineSignal("home").Update(func(rows []protocol.TimelineRow) []protocol.TimelineRow {
				next := append([]protocol.TimelineRow(nil), rows...)
				next[len(next)-1].Item.Text += strings.Repeat("\n\n"+line, 6)
				return next
			})
		}},
		{"group", "id:bot-group-conversation", func(s *state.AppState) {
			s.Bots.Bots.Set([]protocol.Bot{{ID: "luna", Name: "Luna", Handle: "luna"}})
			s.Bots.Groups.Set([]protocol.BotGroup{{ID: "docs", Name: "Docs", MemberBotIDs: []string{"luna"}}})
			s.Bots.SelectedGroupID.Set("docs")
			s.Bots.ActiveGroupTab.Set(state.BotGroupTabChat)
		}, func(s *state.AppState, n int) {
			s.Bots.GroupMessages.Update(func(all []protocol.BotGroupMessage) []protocol.BotGroupMessage {
				return append(all[:len(all):len(all)], protocol.BotGroupMessage{ID: fmt.Sprint("m", n), GroupID: "docs", SenderType: "bot", SenderID: "luna", SenderName: "Luna", Content: fmt.Sprintf("Message %d. %s", n, line)})
			})
		}, func(s *state.AppState) {
			s.Bots.GroupMessages.Update(func(all []protocol.BotGroupMessage) []protocol.BotGroupMessage {
				next := append([]protocol.BotGroupMessage(nil), all...)
				next[len(next)-1].Content += strings.Repeat("\n\n"+line, 6)
				return next
			})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var s *state.AppState
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
				c.open(s)
				for n := 1; n <= 30; n++ {
					c.say(s, n)
				}
				return BotsScreen(cx, s)
			}, nsgotest.Size(1000, 760), nsgotest.Environment(core.Environment{Locale: "en"}))
			app.Settle()
			// left is how far below its view the conversation still goes.
			left := func() core.Points {
				v := app.Find(c.scroll)
				return v.Content.Height - v.Offset.Y - v.WindowFrame().Size.Height
			}
			if got := left(); got > 2 {
				t.Errorf("the conversation opens %v above its newest message", got)
			}
			app.Post(func() { c.grow(s) })
			app.Settle()
			if got := left(); got > 2 {
				t.Errorf("a growing reply ends %v below the view", got)
			}

			app.Scroll(c.scroll, -400)
			app.Settle()
			at := app.Find(c.scroll).Offset.Y
			app.Post(func() { c.say(s, 31) })
			app.Settle()
			app.Post(func() { c.grow(s) })
			app.Settle()
			if got := app.Find(c.scroll).Offset.Y; got != at {
				t.Errorf("a new message moved a reader from %v to %v", at, got)
			}

			app.Scroll(c.scroll, left())
			app.Settle()
			app.Post(func() { c.say(s, 32) })
			app.Settle()
			if got := left(); got > 2 {
				t.Errorf("back at the end, a new message is %v below the view", got)
			}
		})
	}
}
