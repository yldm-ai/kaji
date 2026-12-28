//go:build (darwin && !ios) || windows || (linux && !android)

package pages

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestGroupOnThePhoneNamesTheModel has a member answer with one model and write the next answer with another, a message from before messages kept it, and a name that leaves no room.
func TestGroupOnThePhoneNamesTheModel(t *testing.T) {
	const long = "The reviewer of everything that is written for the documents of this group"
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		navigation.Mount(s)
		s.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "codex", Label: "Codex", Enabled: true}})
		s.Bots.Bots.Set([]protocol.Bot{{ID: "luna", Name: "Luna", Provider: "codex", Model: "gpt-new"}})
		s.Bots.Groups.Set([]protocol.BotGroup{{ID: "docs", Name: "Docs", MemberBotIDs: []string{"luna"}}})
		s.Bots.SelectedGroupID.Set("docs")
		s.Bots.GroupMessages.Set([]protocol.BotGroupMessage{
			{ID: "asked", GroupID: "docs", SenderType: "owner", SenderName: "You", Content: "Is it ready?"},
			{ID: "before", GroupID: "docs", SenderType: "bot", SenderID: "luna", SenderName: "Luna", Content: "Nearly"},
			{ID: "answer", GroupID: "docs", SenderType: "bot", SenderID: "luna", SenderName: "Luna", Content: "Yes", Provider: "codex", Model: "gpt-old"},
			{ID: "long", GroupID: "docs", SenderType: "bot", SenderID: "rev", SenderName: long, Content: "I agree", Provider: "codex"},
		})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "turn", Provider: "codex", Model: "gpt-new", Status: protocol.SessionStatusRunning, Labels: map[string]string{"kaji.bot_role": "group", "kaji.bot_group_id": "docs", "kaji.bot_id": "luna"}}})
		return core.View{Style: phone.Fill, Children: []core.Node{botGroupPhoneChat(cx, s, screens.NewBotGroupPage(cx, s, "docs"))}}
	}, nsgotest.Size(390, 900), nsgotest.Idiom(core.IdiomPhone))
	app.Settle()
	for _, want := range []string{
		"id:bot-group-msg-answer >> text:Codex · gpt-old",
		"id:bot-group-live-turn >> text:Codex · gpt-new",
	} {
		if !app.Exists(want) {
			t.Errorf("%s is not there", want)
		}
	}
	for _, id := range []string{"asked", "before"} {
		if sel := "id:bot-group-msg-" + id + " >> text:/Codex/"; app.Exists(sel) {
			t.Errorf("%s names an agent that the message does not", id)
		}
	}
	line, more := app.Find("id:bot-group-msg-long").WindowFrame(), app.Find("id:bot-group-msg-more-long").WindowFrame()
	if right := more.Origin.X + more.Size.Width; right > line.Origin.X+line.Size.Width {
		t.Errorf("a long name pushes the menu to %v, out of a line that ends at %v", right, line.Origin.X+line.Size.Width)
	}
}
