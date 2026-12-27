//go:build (darwin && !ios) || windows || (linux && !android)

package pages

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestBotPageKeepsWhatIsWritten writes a message and a memory, and looks at another tab before either is sent or saved.
func TestBotPageKeepsWhatIsWritten(t *testing.T) {
	r := startBotPhone(t, lunaPage)
	r.host.always(protocol.MsgBotMemoryGetReq, protocol.BotMemorySnapshot{BotID: "luna", Soul: "Be brief", Memory: "Likes tea"})
	show := func(tab state.BotTab, id string) {
		t.Helper()
		r.Post(func() { r.s.Bots.ActiveTab.Set(tab) })
		r.WaitFor(id, 5*time.Second)
		r.Settle()
	}
	r.Post(func() { r.s.Bots.SelectBot("luna") })
	show(state.BotTabHome, "id:bot-chat-input")
	r.Type("id:bot-chat-input", "Look at the calendar")
	show(state.BotTabMemory, "id:bot-memory-editor")
	r.WaitUntil(5*time.Second, func() bool { return r.Find("id:bot-memory-editor").Text == "Likes tea" })
	r.Type("id:bot-memory-editor", " and cake")
	r.Type("id:bot-soul-editor", " and kind")

	show(state.BotTabHome, "id:bot-chat-input")
	if got := r.Find("id:bot-chat-input").Text; got != "Look at the calendar" {
		t.Errorf("the message holds %q", got)
	}
	show(state.BotTabMemory, "id:bot-memory-editor")
	for id, want := range map[string]string{"id:bot-memory-editor": "Likes tea and cake", "id:bot-soul-editor": "Be brief and kind"} {
		if got := r.Find(id).Text; got != want {
			t.Errorf("%s holds %q, want %q", id, got, want)
		}
	}
}

// TestBotConversationsStayWhereTheyAreRead scrolls up in a conversation while messages arrive: it stays there, follows again from its end, and goes there for a message of the user's own.
func TestBotConversationsStayWhereTheyAreRead(t *testing.T) {
	for _, c := range []struct {
		name, list, write, send string
		page                    func(*core.Scope, *state.AppState) core.Node
		put                     func(s *state.AppState, n int)
	}{
		{"bot", "id:bot-home-tab", "id:bot-chat-input", "id:bot-chat-send-btn", func(cx *core.Scope, s *state.AppState) core.Node {
			bot := protocol.Bot{ID: "luna", Name: "Luna", Provider: "codex", HomeSessionID: "agent-a"}
			s.Bots.Bots.Set([]protocol.Bot{bot})
			s.Bots.SelectedBotID.Set(bot.ID)
			s.Sessions.Set([]protocol.SessionSnapshot{controlTalk("a", 10)})
			return botPhoneHome(cx, s, func() protocol.Bot { return bot }, screens.BotsConfirms{NewChat: core.NewSignal(cx, false)})
		}, func(s *state.AppState, n int) {
			var rows []protocol.TimelineRow
			for i := range n {
				rows = append(rows, protocol.TimelineRow{SessionID: "agent-a", Sequence: int64(i + 1), Item: protocol.TimelineItem{ID: fmt.Sprint("m", i), Type: protocol.TimelineUserMessage, Text: fmt.Sprint("Message ", i)}})
			}
			s.TimelineSignal("agent-a").Set(rows)
		}},
		{"group", "id:bot-group-messages", "id:bot-group-composer", "id:bot-group-send-btn", func(cx *core.Scope, s *state.AppState) core.Node {
			s.Bots.Groups.Set([]protocol.BotGroup{{ID: "docs", Name: "Docs"}})
			s.Bots.SelectedGroupID.Set("docs")
			return botGroupPhoneChat(cx, s, screens.NewBotGroupPage(cx, s, "docs"))
		}, func(s *state.AppState, n int) {
			var msgs []protocol.BotGroupMessage
			for i := range n {
				msgs = append(msgs, protocol.BotGroupMessage{ID: fmt.Sprint("m", i), GroupID: "docs", SenderType: "owner", SenderName: "You", Content: fmt.Sprint("Message ", i)})
			}
			s.Bots.GroupMessages.Set(msgs)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var s *state.AppState
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				cx.Effect(func() {
					if s.ConnStatus.Get() != "connected" {
						cx.Untrack(func() { s.ConnStatus.Set("connected") })
					}
				})
				navigation.Mount(s)
				return core.View{Style: phone.Fill, Children: []core.Node{c.page(cx, s)}}
			}, nsgotest.Size(390, 500), nsgotest.Idiom(core.IdiomPhone))
			put := func(n int) {
				app.Post(func() { c.put(s, n) })
				app.Settle()
			}
			at := func() core.Points { return app.Find(c.list).Offset.Y }
			// ends reports whether the newest message is in view.
			ends := func(n int) bool {
				list, last := app.Find(c.list).WindowFrame(), app.Find(fmt.Sprintf("%s >> text:Message %d", c.list, n-1)).WindowFrame()
				return last.Origin.Y+last.Size.Height <= list.Origin.Y+list.Size.Height+1
			}
			put(20)
			if at() < 100 || !ends(20) {
				t.Fatalf("it opens at %v", at())
			}
			end := at()
			app.ScrollTo(c.list, core.Point{Y: end - 200})
			app.Settle()
			put(21)
			if got := at(); got != end-200 {
				t.Errorf("a message moved the reader from %v to %v", end-200, got)
			}
			app.Scroll(c.list, 10000)
			app.Settle()
			put(22)
			if !ends(22) {
				t.Errorf("back at the end it does not follow, at %v", at())
			}

			app.ScrollTo(c.list, core.Point{Y: at() - 200})
			app.Type(c.write, "Thanks")
			app.Press(c.send)
			put(23)
			if !ends(23) {
				t.Errorf("a message of the user's own is out of view, at %v", at())
			}
		})
	}
}
