//go:build !js

package bots

import (
	"context"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A bot that another bot of the owner writes to answers as it does to the owner, in its home session when that is free. What comes from outside through the other bot stays outside.
func TestAnotherBotReachesTheHomeSession(t *testing.T) {
	release := make(chan struct{})
	f := newGroupFixture(t, func(ctx context.Context, prompt string) string {
		if strings.Contains(prompt, "long work") {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return "long work is done"
		}
		return "answered"
	})
	var made []protocol.Bot
	for _, name := range []string{"Kaji", "QA"} {
		b, err := f.svc.CreateBot(protocol.BotCreateRequest{Name: name, Provider: "grouptest", PermissionMode: protocol.BotPermAsk, PermissionModeChosen: true})
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, b)
	}
	kaji, qa := made[0], made[1]
	chat := func(req protocol.BotChatRequest) protocol.SessionSnapshot {
		t.Helper()
		res, err := f.svc.Chat(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		return res.Session
	}
	ask := func(caller string, newChat bool) protocol.SessionSnapshot {
		t.Helper()
		res, reply, err := f.svc.MessageBot(t.Context(), qa.ID, caller, kaji.ID, "What is blocked?", newChat, true)
		if err != nil || reply != "answered" {
			t.Fatalf("reply = %q, err = %v", reply, err)
		}
		return res.Session
	}
	home := chat(protocol.BotChatRequest{BotID: kaji.ID, Prompt: "Hello"})
	from := chat(protocol.BotChatRequest{BotID: qa.ID, Prompt: "Hello"})
	for _, id := range []string{home.ID, from.ID} {
		if _, err := f.sessions.WaitForFinish(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	if got := ask(from.ID, false); got.ID != home.ID {
		t.Errorf("the message went to %s, want the home session %s", got.ID, home.ID)
	}
	if got := ask(from.ID, true); got.ID == home.ID || got.Labels["kaji.bot_role"] != "home" {
		t.Errorf("new chat = %s as %q", got.ID, got.Labels["kaji.bot_role"])
	}
	// While the owner has it at work, the answer comes from a session of its own.
	chat(protocol.BotChatRequest{BotID: kaji.ID, Prompt: "long work"})
	if got := ask(from.ID, false); got.ID == home.ID || got.Labels["kaji.bot_role"] != "home" {
		t.Errorf("beside the work of the owner it answered in %s as %q", got.ID, got.Labels["kaji.bot_role"])
	}
	close(release)
	if b, err := f.svc.GetBot(kaji.ID); err != nil || b.HomeSessionID != home.ID {
		t.Errorf("the conversation of the owner moved to %s, err = %v", b.HomeSessionID, err)
	}
	event := chat(protocol.BotChatRequest{BotID: qa.ID, Prompt: "Hello", Source: "webhook:x", UntrustedInput: true})
	if got := ask(event.ID, false); got.ID == home.ID || got.Labels["kaji.bot_role"] != "incoming" {
		t.Errorf("work from outside reached %s as %q", got.ID, got.Labels["kaji.bot_role"])
	}
}
