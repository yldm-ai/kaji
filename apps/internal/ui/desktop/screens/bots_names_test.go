//go:build !js && !android

package screens

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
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
