//go:build !js

package modals

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals/modalstest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestNewBotChoicesHaveNames reads the choices of a new bot to a screen reader.
func TestNewBotChoicesHaveNames(t *testing.T) {
	app, st, _, _ := modalstest.StartRefusing(t, core.IdiomDesktop, protocol.MsgBotCreateReq, newBotDialog)
	st.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusReady}})
	st.Bots.NewBotTab.Set("scratch")
	st.Bots.NewBotOpen.Set(true)
	for id, want := range map[string]string{"id:new-bot-provider": "Provider", "id:new-bot-permission": "Permission mode"} {
		app.WaitFor(id, 3*time.Second)
		if got := app.Find(id).Props.Label; got != want {
			t.Errorf("%s is called %q, want %q", id, got, want)
		}
	}
}
