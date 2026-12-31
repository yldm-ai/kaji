//go:build !js && !android

package screens

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestBotAccessChoicesHaveNames reads the choices of a bot's connectors to a screen reader.
func TestBotAccessChoicesHaveNames(t *testing.T) {
	r, _ := startBotPages(t)
	r.State.Bots.SelectBot("luna")
	r.State.Bots.ActiveTab.Set(state.BotTabAccess)
	for _, id := range []string{"id:bot-connector-kind", "id:bot-access-source"} {
		r.WaitFor(id, 5*time.Second)
		if got := r.Find(id).Props.Label; got != "Connectors" {
			t.Errorf("%s is called %q", id, got)
		}
	}
}

// TestBotWorkChoicesHaveNames reads the choices of a bot's work items and of its workers to a screen reader.
func TestBotWorkChoicesHaveNames(t *testing.T) {
	r, _ := startBotPages(t)
	r.Host.Always(protocol.MsgBotItemListReq, map[string]any{"items": []protocol.BotItem{{ID: "i", BotID: "luna", Number: 1, Title: "Write", Status: protocol.BotItemPlanned}}})
	r.State.Bots.SelectBot("luna")
	r.State.Projects.Set([]protocol.Project{{ID: "p", Name: "Kaji"}})
	named := func(id, want string) {
		t.Helper()
		r.WaitFor(id, 5*time.Second)
		if got := r.Find(id).Props.Label; got != want {
			t.Errorf("%s is called %q, want %q", id, got, want)
		}
	}
	r.Press("id:bot-worker-toggle-btn")
	named("id:bot-worker-project", "Project")
	r.State.Bots.ActiveTab.Set(state.BotTabItems)
	named("id:bot-item-new-status", "Status")
	named("id:bot-item-handoff-i", "Hand off to bot...")
}
