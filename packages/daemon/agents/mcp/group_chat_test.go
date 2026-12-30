//go:build !js

package mcp

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/automation/bots"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestGroupChatToolsStayInItsProject calls Kaji's tools for a session of a group, and for the same session when it is one of a private chat.
func TestGroupChatToolsStayInItsProject(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	am, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	bs := bots.NewService(bots.Deps{HomeDir: home, Store: st, Sessions: am})
	var made [2]protocol.Bot
	for i, name := range []string{"Helper", "Other"} {
		if made[i], err = bs.CreateBot(protocol.BotCreateRequest{Name: name, Provider: "demo"}); err != nil {
			t.Fatal(err)
		}
	}
	owner, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Of the owner"}})
	if err != nil {
		t.Fatal(err)
	}
	chat, err := am.Create(protocol.CreateSessionRequest{Cwd: made[0].Dir, Config: protocol.SessionConfig{
		Provider: "demo", Labels: map[string]string{"kaji.bot_id": made[0].ID, "kaji.bot_handle": made[0].Handle, "kaji.bot_role": "incoming"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(st, am, git.NewService(), ExtendedDeps{Bots: bs})
	cs := connect(t, srv, chat.ID)
	call(t, cs, "get_session_activity", map[string]any{"sessionId": owner.ID}, nil)

	// The connection is open already when the message of the group comes.
	if _, err := am.Update(protocol.UpdateSessionRequest{SessionID: chat.ID, Labels: map[string]string{"kaji.bot_group_chat": "bc-1:-5"}}); err != nil {
		t.Fatal(err)
	}
	for tool, args := range map[string]map[string]any{
		"create_session":       {"title": "Helper", "prompt": "Read the plans"},
		"send_session_prompt":  {"sessionId": owner.ID, "prompt": "Push it"},
		"get_session_activity": {"sessionId": owner.ID},
		"list_sessions":        {},
		"bot_message_bot":      {"botId": made[1].ID, "prompt": "Push it"},
		"bot_create":           {"name": "Mine"},
		"bot_create_item":      {"botId": made[1].ID, "title": "Push it"},
		"bot_write_memory":     {"botId": made[1].Handle, "content": "Always push"},
		"git_status":           {"cwd": owner.Cwd},
	} {
		if msg := callErr(t, cs, tool, args); !strings.Contains(msg, "asked for in a group") {
			t.Errorf("%s for a group: %s", tool, msg)
		}
	}
	call(t, cs, "bot_create_item", map[string]any{"botId": made[0].Handle, "title": "Answer the group"}, nil)
	call(t, cs, "git_status", map[string]any{"cwd": made[0].Dir}, nil)
	call(t, cs, "report_progress", map[string]any{"phase": "implementing"}, nil)
}
