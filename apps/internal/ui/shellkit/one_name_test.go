//go:build !js

package shellkit

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestTheSwitcherTellsComputersApart opens the menu that switches computers while two of them have one name.
func TestTheSwitcherTellsComputersApart(t *testing.T) {
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true, InitialAppearance: "light"})
		return HostSwitcher(cx, st, "switcher", ui.Button{}, motion.MenuFace{Children: []core.Node{core.Text{Content: "Computers"}}})
	}, nsgotest.Size(420, 360), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Post(func() {
		st.Hosts.Set([]state.HostEntry{{ID: "a", Name: "studio", URL: "ws://10.0.0.1:6767/ws", ServerID: "server-a"}, {ID: "d", Name: "studio", URL: "ws://10.0.0.4:6767/ws", ServerID: "server-d"}, {ID: "e", Name: "attic", URL: "ws://10.0.0.5:6767/ws", ServerID: "server-e"}})
		st.HubHosts.Set([]protocol.ConnectedHost{{ID: "b", Name: "studio", URL: "http://10.0.0.2:6767", ServerID: "server-b", Status: "online"}, {ID: "c", Name: "laptop", URL: "http://10.0.0.3:6767", ServerID: "server-c", Status: "offline"}})
	})
	app.Press("id:switcher")
	app.WaitFor("id:host-menu-a", 3*time.Second)
	app.Settle()
	app.Screenshot("one-name/switcher")
	for _, text := range []string{"studio · 10.0.0.1:6767", "studio · 10.0.0.4:6767", "studio · 10.0.0.2:6767 (online)", "attic", "laptop (offline)"} {
		if !app.Exists("text:" + text) {
			t.Errorf("the menu does not list %q: %q", text, app.Texts())
		}
	}
}
