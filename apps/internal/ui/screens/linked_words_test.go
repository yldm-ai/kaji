//go:build !js

package screens

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestTheListOfLinkedComputersSaysTheirStatusInWords lists a computer whose status the daemon calls "online", which the app calls connected.
func TestTheListOfLinkedComputersSaysTheirStatusInWords(t *testing.T) {
	var want string
	r := fakehost.Start(t, nil, func(cx *core.Scope, app *state.AppState) core.Node {
		want = locales.HostConnected(cx)
		return settingsTunnelsAndHub(cx, app)
	})
	r.State.HubHosts.Set([]protocol.ConnectedHost{{ID: "studio", Name: "Studio", URL: "ws://10.0.0.2:6767/ws", Status: "online"}})
	r.WaitFor("id:hub-host-row-Studio", 5*time.Second)
	if !r.Exists("id:hub-host-row-Studio >> text:" + want) {
		t.Errorf("the row of a connected computer does not say %q", want)
	}
	if r.Exists("id:hub-host-row-Studio >> text:online") {
		t.Error("the row shows the word of the daemon")
	}
}
