//go:build !js

package mcp

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/automation/bots"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func setupGroupCatalog(tb testing.TB) (*catalog, string, string) {
	tb.Helper()
	home := tb.TempDir()
	st, err := store.Open(home)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	am, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		tb.Fatal(err)
	}
	bs := bots.NewService(bots.Deps{HomeDir: home, Store: st, Sessions: am})
	bot, err := bs.CreateBot(protocol.BotCreateRequest{Name: "Helper", Provider: "demo"})
	if err != nil {
		tb.Fatal(err)
	}
	chat, err := am.Create(protocol.CreateSessionRequest{
		Cwd: bot.Dir,
		Config: protocol.SessionConfig{
			Provider: "demo",
			Labels: map[string]string{
				"kaji.bot_id":         bot.ID,
				"kaji.bot_handle":     bot.Handle,
				"kaji.bot_role":       "incoming",
				"kaji.bot_group_chat": "bc-1:-5",
			},
		},
	})
	if err != nil {
		tb.Fatal(err)
	}
	srv := NewServer(st, am, git.NewService(), ExtendedDeps{Bots: bs})
	cat := &catalog{owner: srv, caller: chat.ID}
	return cat, bot.ID, bot.Dir
}

func BenchmarkKeepInGroupStruct(b *testing.B) {
	cat, botID, botDir := setupGroupCatalog(b)
	type gitStatusArgs struct {
		Cwd   string `json:"cwd"`
		BotID string `json:"botId,omitempty"`
	}
	args := gitStatusArgs{Cwd: botDir, BotID: botID}
	if err := cat.keepInGroup("git_status", args); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := cat.keepInGroup("git_status", args); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkKeepInGroupMap(b *testing.B) {
	cat, botID, botDir := setupGroupCatalog(b)
	args := map[string]any{"cwd": botDir, "botId": botID}
	if err := cat.keepInGroup("git_status", args); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := cat.keepInGroup("git_status", args); err != nil {
			b.Fatal(err)
		}
	}
}

type benchCustomScopeMarshaler struct {
	cwd string
}

func (m benchCustomScopeMarshaler) MarshalJSON() ([]byte, error) {
	return []byte(`{"cwd":"` + m.cwd + `"}`), nil
}

func TestKeepInGroupEdgeCases(t *testing.T) {
	cat, botID, botDir := setupGroupCatalog(t)
	otherDir := t.TempDir()

	type embedded struct {
		Cwd string `json:"cwd"`
	}
	type withEmbedded struct {
		embedded
		BotID *string `json:"botId"`
	}

	if err := cat.keepInGroup("git_status", withEmbedded{embedded: embedded{Cwd: botDir}, BotID: &botID}); err != nil {
		t.Fatalf("allowed embedded struct failed: %v", err)
	}
	if err := cat.keepInGroup("git_status", withEmbedded{embedded: embedded{Cwd: otherDir}, BotID: &botID}); err == nil {
		t.Fatal("expected foreign cwd in embedded struct to be rejected")
	}
	if err := cat.keepInGroup("git_status", (*withEmbedded)(nil)); err != nil {
		t.Fatalf("nil pointer struct should be allowed: %v", err)
	}
	if err := cat.keepInGroup("git_status", benchCustomScopeMarshaler{cwd: otherDir}); err == nil {
		t.Fatal("expected custom Marshaler with foreign cwd to be rejected")
	}
	if err := cat.keepInGroup("git_status", map[string]any{"CWD": otherDir}); err == nil {
		t.Fatal("expected case-insensitive map key with foreign cwd to be rejected")
	}
	if err := cat.keepInGroup("git_status", map[string]any{"cwd": 12345}); err == nil {
		t.Fatal("expected non-string cwd map value to fail decoding")
	}
}
