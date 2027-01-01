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

// A pairing link that is cut off or was never one says so in the language of the user, not what the decoder found in it.
func TestABrokenPairingLinkSaysSoInTheLanguageOfTheUser(t *testing.T) {
	var s *AppState
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetLocale("ja")
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.View{}
	})
	want := locales.In("ja").PairingBadLink()
	for what, link := range map[string]string{
		"without an offer":  "kaji://pair",
		"no base64":         "kaji://pair?offer=!!",
		"cut off":           "kaji://pair?offer=eyJzZXJ2ZXJJZCI6ImFi",
		"of something else": "mailto:pair@example.com",
		"with a broken key": `{"serverId":"srv","tailnetUrl":"ws://100.64.0.1:6767/relay/ws","token":"t","publicKey":"!"}`,
	} {
		if err := s.OpenPairingLink(link); err == nil || err.Error() != want {
			t.Errorf("a link %s says %v, want %q", what, err, want)
		}
	}
}
