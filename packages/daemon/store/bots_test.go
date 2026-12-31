//go:build !js

package store

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestBotCountsThatCannotBeReadAreNoZeros reads a bot with an open item while its items cannot be read, and again when they can.
func TestBotCountsThatCannotBeReadAreNoZeros(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	bot, err := st.SaveBot(protocol.Bot{ID: "bot-1", Handle: "ada", Name: "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveBotItem(protocol.BotItem{ID: "item-1", BotID: bot.ID, Title: "Decide", Status: protocol.BotItemNeedsYou}); err != nil {
		t.Fatal(err)
	}
	one := func() (int, error) { b, _, err := st.GetBot("bot-1"); return b.NeedsYouCount, err }
	list := func() (int, error) {
		bots, err := st.ListBots()
		if len(bots) == 0 {
			return 0, err
		}
		return bots[0].NeedsYouCount, err
	}
	for name, read := range map[string]func() (int, error){"one": one, "list": list} {
		if _, err := st.db.Exec(`ALTER TABLE bot_items RENAME TO bot_items_away`); err != nil {
			t.Fatal(err)
		}
		if n, err := read(); err == nil {
			t.Errorf("%s: %d items need the user, and nothing says that they could not be read", name, n)
		}
		if _, err := st.db.Exec(`ALTER TABLE bot_items_away RENAME TO bot_items`); err != nil {
			t.Fatal(err)
		}
		if n, err := read(); err != nil || n != 1 {
			t.Errorf("%s: %d items need the user once they can be read, %v", name, n, err)
		}
	}
}
