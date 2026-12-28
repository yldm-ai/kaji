//go:build !js

package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func setupPass10BotStore(b *testing.B) *Store {
	b.Helper()
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	if _, err := st.SaveBot(protocol.Bot{
		ID:             "bot-1",
		Handle:         "helper",
		Name:           "Helper",
		Provider:       "claude",
		PermissionMode: protocol.BotPermAsk,
		CreatedAt:      now,
		UpdatedAt:      now,
	}); err != nil {
		b.Fatal(err)
	}
	for i := range 4 {
		if _, err := st.SaveBotConnector(protocol.BotConnector{
			ID:           fmt.Sprintf("conn-%d", i),
			BotID:        "bot-1",
			Kind:         protocol.BotConnectorTelegram,
			AccountLabel: fmt.Sprintf("Telegram %d", i),
			Enabled:      true,
		}, fmt.Sprintf("secret-%d", i)); err != nil {
			b.Fatal(err)
		}
	}
	for i := range 8 {
		if _, err := st.SaveBotAccessRule(protocol.BotAccessRule{
			ID:        fmt.Sprintf("rule-%d", i),
			BotID:     "bot-1",
			Source:    protocol.BotConnectorTelegram,
			Principal: fmt.Sprintf("user-%d", i),
			MayDecide: i%2 == 0,
		}); err != nil {
			b.Fatal(err)
		}
	}
	for i := range 12 {
		if err := st.SaveBotChat(BotChat{
			Address:     fmt.Sprintf("conn-0:chat-%d", i),
			ConnectorID: "conn-0",
			Chat:        fmt.Sprintf("chat-%d", i),
			PersonID:    fmt.Sprintf("person-%d", i),
			Person:      fmt.Sprintf("Person %d", i),
			At:          now.Add(time.Duration(i) * time.Minute),
			BotChatSettings: BotChatSettings{
				Model:          "claude-opus-4-6",
				ModelInsteadOf: "claude/claude-sonnet-4-6",
				ProjectID:      "proj-1",
				Prompt:         "Keep answers concise.",
			},
		}); err != nil {
			b.Fatal(err)
		}
	}
	return st
}

func BenchmarkPass10StoreGetBotConnector(b *testing.B) {
	st := setupPass10BotStore(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c, sec, ok, err := st.GetBotConnector("conn-0")
		if err != nil || !ok || c.ID != "conn-0" || sec != "secret-0" {
			b.Fatalf("unexpected: %+v %q %v %v", c, sec, ok, err)
		}
	}
}

func BenchmarkPass10StoreListBotConnectors(b *testing.B) {
	st := setupPass10BotStore(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListBotConnectors("bot-1")
		if err != nil || len(list) != 4 {
			b.Fatalf("unexpected: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkPass10StoreListBotAccessRules(b *testing.B) {
	st := setupPass10BotStore(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListBotAccessRules("bot-1")
		if err != nil || len(list) != 8 {
			b.Fatalf("unexpected: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkPass10StoreGetBotChat(b *testing.B) {
	st := setupPass10BotStore(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c, ok, err := st.GetBotChat("conn-0:chat-0")
		if err != nil || !ok || c.Address != "conn-0:chat-0" {
			b.Fatalf("unexpected: %+v %v %v", c, ok, err)
		}
	}
}

func BenchmarkPass10StoreListBotChats(b *testing.B) {
	st := setupPass10BotStore(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListBotChats("conn-0", 20)
		if err != nil || len(list) != 12 {
			b.Fatalf("unexpected: len=%d err=%v", len(list), err)
		}
	}
}

func TestPass10BotCacheIsolationAndInvalidation(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	if _, err := st.SaveBot(protocol.Bot{ID: "bot-1", Handle: "h1", Name: "H1", Provider: "claude", PermissionMode: protocol.BotPermAsk, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}

	// Negative cache then populate.
	if _, _, ok, err := st.GetBotConnector("conn-1"); err != nil || ok {
		t.Fatalf("expected miss, got ok=%v err=%v", ok, err)
	}
	if _, ok, err := st.GetBotChat("conn-1:c1"); err != nil || ok {
		t.Fatalf("expected chat miss, got ok=%v err=%v", ok, err)
	}

	if _, err := st.SaveBotConnector(protocol.BotConnector{
		ID:      "conn-1",
		BotID:   "bot-1",
		Kind:    protocol.BotConnectorTelegram,
		Enabled: true,
		Config:  map[string]string{"k": "v1"},
		Refused: []protocol.BotConnectorCaller{{ID: "u1"}},
	}, "sec-1"); err != nil {
		t.Fatal(err)
	}
	got, sec, ok, err := st.GetBotConnector("conn-1")
	if err != nil || !ok || sec != "sec-1" || got.Config["k"] != "v1" || len(got.Refused) != 1 {
		t.Fatalf("unexpected connector: %+v sec=%q ok=%v err=%v", got, sec, ok, err)
	}
	// Mutating returned maps/slices must not corrupt cached entry.
	got.Config["k"] = "mutated"
	got.Refused[0].ID = "mutated"
	got2, _, ok, err := st.GetBotConnector("conn-1")
	if err != nil || !ok || got2.Config["k"] != "v1" || got2.Refused[0].ID != "u1" {
		t.Fatalf("cache mutated: %+v", got2)
	}

	// UpdateBotConnector invalidates cache and preserves secret.
	updated, err := st.UpdateBotConnector("conn-1", func(c *protocol.BotConnector) bool {
		c.Problem = "rate_limited"
		return true
	})
	if err != nil || !updated {
		t.Fatalf("UpdateBotConnector: updated=%v err=%v", updated, err)
	}
	got3, sec3, ok, err := st.GetBotConnector("conn-1")
	if err != nil || !ok || sec3 != "sec-1" || got3.Problem != "rate_limited" {
		t.Fatalf("after update: %+v sec=%q ok=%v err=%v", got3, sec3, ok, err)
	}

	// Access rules cache & invalidation.
	if _, err := st.SaveBotAccessRule(protocol.BotAccessRule{ID: "r1", BotID: "bot-1", Source: protocol.BotConnectorTelegram, Principal: "u1"}); err != nil {
		t.Fatal(err)
	}
	rules, err := st.ListBotAccessRules("bot-1")
	if err != nil || len(rules) != 1 {
		t.Fatalf("ListBotAccessRules: %v %v", rules, err)
	}
	rules[0].Principal = "mutated"
	rules2, _ := st.ListBotAccessRules("bot-1")
	if rules2[0].Principal != "u1" {
		t.Fatalf("access rule cache mutated: %+v", rules2)
	}
	if err := st.DeleteBotAccessRule("r1"); err != nil {
		t.Fatal(err)
	}
	if rules3, err := st.ListBotAccessRules("bot-1"); err != nil || len(rules3) != 0 {
		t.Fatalf("expected 0 rules after delete, got %v %v", rules3, err)
	}

	// BotChat save, update, list, and DeleteBotConnector cascade.
	if err := st.SaveBotChat(BotChat{Address: "conn-1:c1", ConnectorID: "conn-1", Chat: "c1", PersonID: "p1", At: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateBotChat("conn-1:c1", func(s *BotChatSettings) { s.Model = "opus" }); err != nil {
		t.Fatal(err)
	}
	chat, ok, err := st.GetBotChat("conn-1:c1")
	if err != nil || !ok || chat.Model != "opus" {
		t.Fatalf("GetBotChat after update: %+v ok=%v err=%v", chat, ok, err)
	}
	if chats, err := st.ListBotChats("conn-1", 10); err != nil || len(chats) != 1 || chats[0].Model != "opus" {
		t.Fatalf("ListBotChats: %+v err=%v", chats, err)
	}
	if err := st.DeleteBotConnector("conn-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetBotChat("conn-1:c1"); err != nil || ok {
		t.Fatalf("expected chat deleted with connector, ok=%v err=%v", ok, err)
	}
}
