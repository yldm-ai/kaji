//go:build !js

package bots

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// primaryInHome is a bots service over a store on disk and the settings it writes, with its primary bot, and a connection beside the store's.
func primaryInHome(t *testing.T) (*Service, *protocol.DaemonConfig, protocol.Bot, *sql.DB) {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := &protocol.DaemonConfig{DefaultProvider: "demo"}
	svc := NewService(Deps{
		HomeDir: home, Store: st,
		Config:          func() protocol.DaemonConfig { return *cfg },
		SetPrimaryBotID: func(id string) error { cfg.Bots.PrimaryBotID = id; return nil },
		BaseURL:         func() string { return "http://127.0.0.1:6767" },
	})
	first, err := svc.CreateBot(protocol.BotCreateRequest{EnsurePrimary: true})
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "kaji.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return svc, cfg, first, db
}

// The settings can name a bot that is gone, as after an older copy of the database was restored. The computer gets a primary bot again, not the same error each time.
func TestAPrimaryBotThatIsGoneIsMadeAgain(t *testing.T) {
	svc, cfg, first, _ := primaryInHome(t)
	if err := svc.deps.Store.DeleteBot(first.ID); err != nil {
		t.Fatal(err)
	}
	next, err := svc.CreateBot(protocol.BotCreateRequest{EnsurePrimary: true})
	if err != nil {
		t.Fatal(err)
	}
	if next.ID == first.ID || !next.IsPrimary || cfg.Bots.PrimaryBotID != next.ID {
		t.Fatalf("got %s, primary %v, and the settings name %s", next.ID, next.IsPrimary, cfg.Bots.PrimaryBotID)
	}
	if again, err := svc.CreateBot(protocol.BotCreateRequest{EnsurePrimary: true}); err != nil || again.ID != next.ID {
		t.Fatalf("asked again: %s, %v", again.ID, err)
	}
}

// A bot that cannot be read is not gone: no other one takes its place in the settings.
func TestAPrimaryBotThatCannotBeReadStaysTheOne(t *testing.T) {
	svc, cfg, first, db := primaryInHome(t)
	ask := func(name string, close bool) {
		t.Helper()
		// A store that opens now has nothing in memory.
		st, err := store.Open(svc.deps.HomeDir)
		if err != nil {
			t.Fatal(err)
		}
		if close {
			_ = st.Close()
		} else {
			defer st.Close()
		}
		deps := svc.deps
		deps.Store = st
		if b, err := NewService(deps).CreateBot(protocol.BotCreateRequest{EnsurePrimary: true}); err == nil {
			t.Errorf("%s: bot %s came instead of an error", name, b.ID)
		}
		if cfg.Bots.PrimaryBotID != first.ID {
			t.Errorf("%s: the settings name %s, not %s", name, cfg.Bots.PrimaryBotID, first.ID)
		}
	}
	ask("no store", true)
	if _, err := db.Exec(`UPDATE bots SET data = '[' || data`); err != nil {
		t.Fatal(err)
	}
	ask("a record that does not parse", false)
	if _, err := db.Exec(`UPDATE bots SET data = substr(data, 2)`); err != nil {
		t.Fatal(err)
	}
	if b, err := svc.CreateBot(protocol.BotCreateRequest{EnsurePrimary: true}); err != nil || b.ID != first.ID {
		t.Errorf("once it can be read again: %s, %v", b.ID, err)
	}
}
