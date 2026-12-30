package bots

import (
	"context"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The bot hears of every worker, but Stop in its conversation ends only those it started itself.
func TestAWorkerKnowsWhoStartedIt(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	_, bots := f.group(t, "Ann")
	chat, err := f.svc.Chat(t.Context(), protocol.BotChatRequest{BotID: bots[0].ID, Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	home := chat.Session.ID
	for name, c := range map[string]struct{ caller, starter string }{"the bot": {home, home}, "the user": {"", ""}} {
		res, err := f.svc.SpawnWorker(t.Context(), protocol.BotWorkerSpawnRequest{BotID: bots[0].ID, Prompt: "Fix the link", CallerSessionID: c.caller})
		if err != nil {
			t.Fatal(err)
		}
		if res.Session.ParentSessionID != home || res.Session.Labels["kaji.started-by"] != c.starter {
			t.Errorf("started by %s: parent %q, starter %q", name, res.Session.ParentSessionID, res.Session.Labels["kaji.started-by"])
		}
	}
}
