package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A bot load that read its items before an item was created and another deleted lands with both changes applied over it.
func TestBotItemsAfterKeepsChangesNewerThanTheLoad(t *testing.T) {
	b := &BotsState{}
	b.noteItem(protocol.BotItem{ID: "old", BotID: "bot"}, false)
	since := b.writes.Load()
	b.noteItem(protocol.BotItem{ID: "new", BotID: "bot"}, false)
	b.noteItem(protocol.BotItem{ID: "gone"}, true)
	b.noteItem(protocol.BotItem{ID: "other", BotID: "another-bot"}, false)

	loaded := []protocol.BotItem{{ID: "old", BotID: "bot"}, {ID: "gone", BotID: "bot"}}
	got := b.itemsAfter(loaded, since, func(it protocol.BotItem) bool { return it.BotID == "bot" })
	ids := map[string]bool{}
	for _, it := range got {
		ids[it.ID] = true
	}
	if len(got) != 2 || !ids["old"] || !ids["new"] {
		t.Fatalf("items = %+v, want old and new", got)
	}
}

// A refresh that listed the bots before the host changed one, made one and deleted another lands with these changes applied over it.
func TestBotsAfterKeepsChangesNewerThanTheRefresh(t *testing.T) {
	b := &BotsState{}
	b.noteBot(protocol.BotChangedEvent{BotID: "kaji", Bot: &protocol.Bot{ID: "kaji", IsPrimary: true, Provider: "opencode"}})
	since := b.writes.Load()
	b.noteBot(protocol.BotChangedEvent{BotID: "kaji", Bot: &protocol.Bot{ID: "kaji", IsPrimary: true, Provider: "codex"}})
	b.noteBot(protocol.BotChangedEvent{BotID: "new", Bot: &protocol.Bot{ID: "new", IsPrimary: true}})
	b.noteBot(protocol.BotChangedEvent{BotID: "gone", Deleted: true})

	loaded := []protocol.Bot{{ID: "kaji", IsPrimary: true, Provider: "claude"}, {ID: "gone"}}
	got := b.botsAfter(loaded, since)
	if len(got) != 2 || got[0].ID != "kaji" || got[0].Provider != "codex" || got[0].IsPrimary || got[1].ID != "new" || !got[1].IsPrimary {
		t.Fatalf("bots = %+v, want kaji on codex and the new primary bot", got)
	}
}
