//go:build !js

package bots

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func chatSays(t *testing.T, tg *fakeTelegram, text, want string) string {
	t.Helper()
	tg.write(7, 7, text)
	m := tg.answer(t)
	got := m["text"] + m["rich_message"]
	if !strings.Contains(got, want) {
		t.Fatalf("answer to %q = %v, want %q", text, m, want)
	}
	return got
}

func chatModels(f *groupFixture) {
	f.svc.deps.Models = func(_ context.Context, provider string) []protocol.AgentModelDefinition {
		return []protocol.AgentModelDefinition{
			{Provider: provider, ID: "swift-2", Label: "Swift 2", IsDefault: true, IsSelectable: true},
			{Provider: provider, ID: "deep-2", Label: "Deep 2", IsSelectable: true},
			{Provider: provider, ID: "deep-2-pro", Label: "Deep 2 Pro", IsSelectable: true},
			{Provider: provider, ID: "hidden", Label: "Hidden"},
		}
	}
}

func TestChatModel(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, _ := telegramBot(t, tg, func(string) string { return "answer" }, protocol.BotConnector{})
	chatModels(f)
	allowTelegram(t, f, b, "7")
	models := func() []string {
		var out []string
		for _, a := range f.sessions.List("", false) {
			out = append(out, a.Model)
		}
		slices.Sort(out)
		return out
	}
	chatSays(t, tg, "hello", "answer")
	if list := chatSays(t, tg, "/model", "Swift 2 (in use)"); strings.Contains(list, "Hidden") {
		t.Errorf("models = %s", list)
	}
	chatSays(t, tg, "/model nothing", "No model has this name")
	chatSays(t, tg, "/model deep", "Which one?")
	chatSays(t, tg, "/model DEEP 2", "uses Deep 2 from")
	chatSays(t, tg, "and now?", "answer")
	if got := models(); !slices.Equal(got, []string{"deep-2"}) {
		t.Errorf("the conversation did not go on with the model: %q", got)
	}
	chatSays(t, tg, "/new", "New conversation")
	chatSays(t, tg, "again", "answer")
	if got := models(); !slices.Equal(got, []string{"deep-2", "deep-2"}) {
		t.Errorf("models after /new = %q", got)
	}
	// What the owner sets counts from then on.
	model := "swift-2"
	if _, err := f.svc.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, Model: &model}); err != nil {
		t.Fatal(err)
	}
	chatSays(t, tg, "/model", "Swift 2 (in use)")
	chatSays(t, tg, "once more", "answer")
	if got := models(); !slices.Equal(got, []string{"deep-2", "deep-2", "swift-2"}) {
		t.Errorf("models after the owner's change = %q", got)
	}
}

// TestChatModelNeedsAName lets everybody in a chat ask but not choose the model.
func TestChatModelNeedsAName(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, _ := telegramBot(t, tg, func(string) string { return "answer" }, protocol.BotConnector{ChannelOrRepo: "7"})
	chatModels(f)
	allowTelegram(t, f, b, "*")
	chatSays(t, tg, "/model deep 2", "Only people whom the owner")
	allowTelegram(t, f, b, "@user7")
	chatSays(t, tg, "/model deep 2", "uses Deep 2 from")
}

func TestChatThreads(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, _ := telegramBot(t, tg, func(string) string { return "answer" }, protocol.BotConnector{})
	allowTelegram(t, f, b, "7")
	allowTelegram(t, f, b, "8")
	chatSays(t, tg, "/threads", "no conversations yet")
	chatSays(t, tg, "/continue", "no such conversation")
	chatSays(t, tg, "Plan the trip\nto Kyoto", "answer")
	chatSays(t, tg, "/new", "New conversation")
	chatSays(t, tg, "Fix the roof", "answer")
	tg.write(8, 8, "Not for the others")
	tg.answer(t)
	list := chatSays(t, tg, "/threads", "#2 Fix the roof")
	if !strings.Contains(list, "#1 Plan the trip, ") || strings.Count(list, "(this one)") != 1 || strings.Contains(list, "others") {
		t.Errorf("threads = %s", list)
	}
	chatSays(t, tg, "/continue 3", "no such conversation")
	chatSays(t, tg, "/continue 1", "Back to: Plan the trip")
	chatSays(t, tg, "which day?", "answer")
	in := func(topic string) protocol.SessionSnapshot {
		for _, a := range f.sessions.List("", true) {
			if a.Labels[chatTopicLabel] == topic {
				return a
			}
		}
		t.Fatalf("no session %q", topic)
		return protocol.SessionSnapshot{}
	}
	trip := in("Plan the trip")
	if rows, _, _, err := f.store.FetchTimeline(trip.ID, 0, 100, false); err != nil || !slices.ContainsFunc(rows, func(r protocol.TimelineRow) bool { return strings.Contains(r.Item.Text, "which day?") }) {
		t.Errorf("the message did not go to the earlier conversation: %v", err)
	}
	if n := len(f.sessions.List("", true)); n != 3 {
		t.Errorf("%d sessions", n)
	}
	chatSays(t, tg, "/continue", "Back to: Fix the roof")
	// Words after the number are a question for the bot.
	chatSays(t, tg, "/continue the work on it", "answer")
	if _, err := f.sessions.Archive(trip.ID, true); err != nil {
		t.Fatal(err)
	}
	if list := chatSays(t, tg, "/threads", "#2 Fix the roof"); strings.Contains(list, "Plan the trip") {
		t.Errorf("threads after one was archived = %s", list)
	}
	chatSays(t, tg, "/continue 1", "no such conversation")
}

// TestChatContinueKeepsWhatTheOwnerSet goes back to a conversation from when the bot could do everything.
func TestChatContinueKeepsWhatTheOwnerSet(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, _ := telegramBot(t, tg, func(string) string { return "answer" }, protocol.BotConnector{})
	allowTelegram(t, f, b, "7")
	set := func(mode protocol.BotPermissionMode) {
		t.Helper()
		if _, err := f.svc.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, PermissionMode: &mode}); err != nil {
			t.Fatal(err)
		}
	}
	set(protocol.BotPermFull)
	chatSays(t, tg, "first", "answer")
	set(protocol.BotPermAsk)
	chatSays(t, tg, "second", "answer")
	chatSays(t, tg, "/continue 1", "Back to: first")
	for _, a := range f.sessions.List("", false) {
		if a.Labels[chatLabel] != "" && a.Labels[chatTopicLabel] == "first" && a.Mode != mapBotPermToSessionMode(protocol.BotPermAsk) {
			t.Errorf("mode = %q", a.Mode)
		}
	}
	chatSays(t, tg, "third", "answer")
	if n := len(f.sessions.List("", false)); n != 2 {
		t.Errorf("%d sessions", n)
	}
}
