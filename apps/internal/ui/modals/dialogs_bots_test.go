//go:build !js

package modals

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals/modalstest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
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

// TestNewBotShowsTheModeOfItsAgent shows what a bot gets when nobody picks a mode.
func TestNewBotShowsTheModeOfItsAgent(t *testing.T) {
	app, st, _, _ := modalstest.StartRefusing(t, core.IdiomDesktop, protocol.MsgBotCreateReq, newBotDialog)
	st.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusReady, DefaultModeID: protocol.SessionModeFullAccess}})
	st.Bots.NewBotTab.Set("scratch")
	st.Bots.NewBotOpen.Set(true)
	app.WaitFor("id:new-bot-permission", 3*time.Second)
	app.WaitFor("text:Full autonomy", 3*time.Second)
	st.DaemonConfig.Set(protocol.DaemonConfig{Bots: protocol.BotsConfig{DefaultPermissionMode: protocol.BotPermAsk}})
	app.WaitFor("text:Ask before acting", 3*time.Second)
}

// TestNewBotGroupChoicesHaveNames reads the choices of a new group of bots to a screen reader.
func TestNewBotGroupChoicesHaveNames(t *testing.T) {
	app := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{{ID: "luna", Name: "Luna", Handle: "luna"}}})
	}, newBotGroupDialog)
	app.WaitUntil(5*time.Second, func() bool { return len(app.State.Bots.Bots.GetUntracked()) == 1 })
	app.State.Bots.NewBotGroupOpen.Set(true)
	app.WaitFor("id:bot-group-member-luna", 3*time.Second)
	app.Settle()
	app.Press("id:bot-group-member-luna")
	for id, want := range map[string]string{"id:new-bot-group-routing": "Reply mode", "id:new-bot-group-lead": "Lead bot"} {
		app.WaitFor(id, 3*time.Second)
		if got := app.Find(id).Props.Label; got != want {
			t.Errorf("%s is called %q, want %q", id, got, want)
		}
	}
}

// TestANewBotNeedsAName turns the button off that would do nothing.
func TestANewBotNeedsAName(t *testing.T) {
	app, st, _, _ := modalstest.StartRefusing(t, core.IdiomDesktop, protocol.MsgBotCreateReq, newBotDialog)
	st.Bots.NewBotTab.Set("scratch")
	st.Bots.NewBotOpen.Set(true)
	app.WaitFor("id:new-bot-create-submit", 3*time.Second)
	app.Settle()
	for _, step := range []struct {
		name string
		off  bool
	}{{"", true}, {"  ", true}, {"Luna", false}} {
		app.Type("id:new-bot-name", step.name)
		app.Settle()
		if got := app.Find("id:new-bot-create-submit").Props.Disabled; got != step.off {
			t.Errorf("with the name %q the button is off: %v, want %v", step.name, got, step.off)
		}
	}
}
