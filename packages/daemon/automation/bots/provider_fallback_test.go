//go:build !js

package bots

import (
	"context"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ringProvider is a provider of the automatic fallback, whose usage limit is reached when limited is set.
type ringProvider struct {
	*groupProvider
	id      string
	limited bool
}

func (p *ringProvider) ID() string { return p.id }

func (p *ringProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{
		Provider: p.id, Status: protocol.ProviderStatusReady, Enabled: true,
		Modes: []protocol.SessionMode{{ID: protocol.SessionModeDefault}, {ID: protocol.SessionModeFullAccess}},
	}
}

func (p *ringProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if p.limited {
		p.started <- req.Prompt
		return providers.TurnResult{}, &providers.UsageLimitError{Message: "You've hit your limit"}
	}
	return p.groupProvider.RunTurn(ctx, req, sink)
}

// A bot whose provider reached its limit goes on with another one in the same conversation. The next message belongs there too, and not in a new session of the provider that is still limited.
func TestABotKeepsItsConversationAfterAFallback(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	turns := func() *groupProvider {
		return &groupProvider{started: make(chan string, 64), reply: func(context.Context, string) string { return "ok" }}
	}
	own, backup := &ringProvider{groupProvider: turns(), id: "codex", limited: true}, &ringProvider{groupProvider: turns(), id: "claude"}
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(own)
	reg.Register(backup)
	sessions, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	sessions.SetLimitConfig(func() protocol.DaemonConfig { return protocol.DaemonConfig{ProviderFallback: true} })
	messages := make(chan protocol.BotGroupMessage, 64)
	svc := NewService(Deps{HomeDir: t.TempDir(), Store: st, Sessions: sessions, OnGroupMessage: func(m protocol.BotGroupMessage) {
		if m.SenderType != "owner" {
			messages <- m
		}
	}})
	bot, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Ann", Provider: "codex"})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("chat", func(t *testing.T) {
		var ids []string
		for _, text := range []string{"first", "second"} {
			res, err := svc.Chat(t.Context(), protocol.BotChatRequest{BotID: bot.ID, Prompt: text})
			if err != nil {
				t.Fatal(err)
			}
			receive(t, backup.started, "turn of the backup for "+text)
			if _, err := sessions.WaitForFinish(t.Context(), res.Session.ID); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, res.Session.ID)
		}
		if ids[0] != ids[1] {
			t.Errorf("the second message went to %s, and the conversation is in %s", ids[1], ids[0])
		}
		if n := len(own.started); n != 1 {
			t.Errorf("the limited provider was asked %d times, want once", n)
		}
	})

	t.Run("group", func(t *testing.T) {
		g, err := svc.UpsertGroup(protocol.BotGroup{Name: "Desk", MemberBotIDs: []string{bot.ID}})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, text := range []string{"first", "second"} {
			res, err := svc.SendGroupMessage(t.Context(), protocol.BotGroupSendRequest{GroupID: g.ID, Content: text})
			if err != nil || len(res.SessionIDs) != 1 {
				t.Fatalf("sessions = %v, %v", res.SessionIDs, err)
			}
			if m := receive(t, messages, "answer to "+text); m.IsError || m.Content != "ok" {
				t.Fatalf("answer = %+v", m)
			}
			ids = append(ids, res.SessionIDs[0])
		}
		if ids[0] != ids[1] {
			t.Errorf("the second message went to %s, and the conversation is in %s", ids[1], ids[0])
		}
	})

	t.Run("backup chosen for good", func(t *testing.T) {
		before, err := svc.GetBot(bot.ID)
		if err != nil {
			t.Fatal(err)
		}
		chosen := "claude"
		if _, err := svc.UpdateBot(protocol.BotUpdateRequest{BotID: bot.ID, Provider: &chosen}); err != nil {
			t.Fatal(err)
		}
		res, err := svc.Chat(t.Context(), protocol.BotChatRequest{BotID: bot.ID, Prompt: "third"})
		if err != nil {
			t.Fatal(err)
		}
		if res.Session.ID != before.HomeSessionID {
			t.Error("the bot left a conversation that runs on the provider its owner chose")
		}
	})
}
