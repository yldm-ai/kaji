//go:build !js

package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/automation/bots"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestReadOnlySideChatMayOnlyRead keeps a side chat from doing through Kaji's own tools what it may not do itself.
func TestReadOnlySideChatMayOnlyRead(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	lead, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	side, err := am.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: lead.ID})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, side.ID)
	call(t, cs, "get_session_activity", map[string]any{"sessionId": lead.ID}, nil)
	if msg := callErr(t, cs, "create_session", map[string]any{"title": "Helper"}); !strings.Contains(msg, "only reads") {
		t.Fatalf("a side chat that only reads started a session: %s", msg)
	}
	allowed := false
	if _, err := am.Update(protocol.UpdateSessionRequest{SessionID: side.ID, ReadOnly: &allowed}); err != nil {
		t.Fatal(err)
	}
	var created sessionSummary
	call(t, cs, "create_session", map[string]any{"title": "Helper", "notifyOnFinish": false}, &created)
	if created.ParentSessionID != side.ID {
		t.Fatalf("the open connection does not follow the switch: %+v", created)
	}
}

func TestReadOnlyAndLookAroundBotSuggestScope(t *testing.T) {
	for _, readTool := range []string{"bot_list", "bot_group_list", "bot_read_memory", "bot_list_items", "git_status"} {
		if !Reads(readTool) {
			t.Errorf("Reads(%q) = false, want true", readTool)
		}
	}
	for _, nonReadTool := range []string{"bot_suggest", "bot_create_item", "bot_write_memory", "create_session", "browser_read"} {
		if Reads(nonReadTool) {
			t.Errorf("Reads(%q) = true, want false", nonReadTool)
		}
	}

	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	am, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	bs := bots.NewService(bots.Deps{HomeDir: home, Store: st, Sessions: am})
	bot, err := bs.CreateBot(protocol.BotCreateRequest{Name: "Sec Bot", Handle: "sec-bot", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(st, am, git.NewService(), ExtendedDeps{Bots: bs})

	// 1. Read-only side chat can call bot_suggest and bot_read_memory, but not mutating bot or session tools.
	lead, err := am.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-1",
		Cwd:         bot.Dir,
		Config:      protocol.SessionConfig{Provider: "demo", Title: "Lead"},
	})
	if err != nil {
		t.Fatal(err)
	}
	side, err := am.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: lead.ID})
	if err != nil {
		t.Fatal(err)
	}
	sideCS := connect(t, srv, side.ID)
	call(t, sideCS, "bot_read_memory", map[string]any{"botId": bot.ID}, nil)
	var sideSug map[string]any
	call(t, sideCS, "bot_suggest", map[string]any{
		"botId":        bot.ID,
		"title":        "Upgrade vulnerable transitive dependency",
		"reason":       "Advisory affects lockfile",
		"actionPrompt": "Bump dependency and run tests",
	}, &sideSug)
	if sideSug["created"] != true {
		t.Fatalf("read-only side chat bot_suggest = %+v, want created=true", sideSug)
	}
	if msg := callErr(t, sideCS, "bot_create_item", map[string]any{"botId": bot.ID, "title": "Should fail"}); !strings.Contains(msg, "only reads") {
		t.Fatalf("read-only side chat created a bot item: %s", msg)
	}
	if msg := callErr(t, sideCS, "create_session", map[string]any{"title": "Should fail"}); !strings.Contains(msg, "only reads") {
		t.Fatalf("read-only side chat created a session: %s", msg)
	}

	// 2. Look Around session can call bot_suggest and read-only tools, but MCP refuses mutating non-bot tools too.
	laSession, err := am.Create(protocol.CreateSessionRequest{
		Cwd: bot.Dir,
		Config: protocol.SessionConfig{
			Provider: "demo",
			Mode:     protocol.SessionModePlan,
			Labels: map[string]string{
				"kaji.bot_id":     bot.ID,
				"kaji.bot_handle": bot.Handle,
				"kaji.bot_role":   "look_around",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	laCS := connect(t, srv, laSession.ID)
	call(t, laCS, "bot_read_memory", map[string]any{}, nil)
	call(t, laCS, "list_sessions", map[string]any{}, nil)
	var laSug map[string]any
	call(t, laCS, "bot_suggest", map[string]any{
		"title":        "Pin indirect crypto package",
		"reason":       "CVE found in go.sum",
		"actionPrompt": "Upgrade package and verify go test ./...",
	}, &laSug)
	if laSug["created"] != true {
		t.Fatalf("look_around bot_suggest = %+v, want created=true", laSug)
	}
	if msg := callErr(t, laCS, "create_session", map[string]any{"title": "Blocked"}); !strings.Contains(msg, "Look Around is strictly read-only") {
		t.Fatalf("look_around created a session over MCP: %s", msg)
	}
	if msg := callErr(t, laCS, "pull_request_create", map[string]any{"title": "Blocked", "body": "Blocked"}); !strings.Contains(msg, "Look Around is strictly read-only") {
		t.Fatalf("look_around called pull_request_create over MCP: %s", msg)
	}

	// 3. Outside read-only MCP principals still do not receive bot_suggest or other bot tools.
	readTools := srv.PrincipalToolNames(presetPrincipal(t, protocol.MCPClientRead))
	for _, hidden := range []string{"bot_suggest", "bot_list", "bot_read_memory", "bot_create_item"} {
		if slices.Contains(readTools, hidden) {
			t.Fatalf("outside read-only principal must not receive %s", hidden)
		}
	}
}
