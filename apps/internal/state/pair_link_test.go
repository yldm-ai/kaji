//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A pairing link works once: the first phone that opens it says that it is paired, the next one only that it has to pair again.
func TestPairingLinkSaysPairedOnlyWhenItIs(t *testing.T) {
	d, _ := startPairingDaemon(t)
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	open := func(t *testing.T) (*AppState, *nsgotest.App, string) {
		var phone *AppState
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			phone = NewAppState(cx, BootOptions{SkipFirstRun: true})
			return ui.Toasts{Toaster: phone.Toasts}
		}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{}), nsgotest.Secrets(map[string]string{}))
		app.Post(func() {
			if err := phone.OpenPairingLink(inv.Link); err != nil {
				t.Error(err)
			}
		})
		return phone, app, "text:" + core.Untracked(phone.Scope, func() string { return locales.HostPairedFromLink(phone.Scope) })
	}
	t.Run("new", func(t *testing.T) {
		_, app, paired := open(t)
		app.WaitFor(paired, 10*time.Second)
	})
	t.Run("used", func(t *testing.T) {
		phone, app, paired := open(t)
		app.WaitUntil(10*time.Second, phone.ActiveHostNeedsPairing)
		app.Settle()
		if app.Exists(paired) {
			t.Error("a refused link still says that the computer is paired")
		}
	})
}
