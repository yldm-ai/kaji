//go:build !js

package screens

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// Cloudflare is one of the connected accounts and nothing beside them. Its one row says how it is connected, opens its page and is the setting that a search leads to.
func TestIntegrationsListCloudflareOnce(t *testing.T) {
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.DesktopTheme(""))
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.View{Children: []core.Node{settingsIntegrations(cx, app)}}
	}, nsgotest.Size(1000, 1400), nsgotest.Idiom(core.IdiomDesktop))
	if n := len(ui.Query("text:Cloudflare")); n != 1 {
		t.Fatalf("Cloudflare is named %d times", n)
	}
	const row = "id:settings-connected-accounts >> id:settings-item-integrations.cloudflare >> id:provider-row-cloudflare"
	ui.Post(func() { app.SettingsHighlight.Set("integrations.cloudflare") })
	ui.WaitFor("id:settings-item-integrations.cloudflare >> id:settings-highlight", time.Second)
	ui.Press(row)
	ui.Settle()
	if !core.Untracked(app.Scope, app.Cloudflare.Showing) {
		t.Error("the row does not open the page of Cloudflare")
	}
}
