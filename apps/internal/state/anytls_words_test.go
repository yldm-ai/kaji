//go:build !js

package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// An app in a browser says in the language of the user that it cannot go through an AnyTLS server.
func TestAnyTLSNeedsTheAppInTheLanguageOfTheUser(t *testing.T) {
	supported := anyTLSSupported
	anyTLSSupported = false
	t.Cleanup(func() { anyTLSSupported = supported })
	var s *AppState
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetLocale("ja")
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.View{}
	})
	const server = "anytls://password@relay.example.com:443?daemon=10.0.0.2%3A6767"
	link, err := relay.EncodePairingURL(protocol.PairingOffer{ServerID: "far", DirectURL: server, AuthToken: "token"})
	if err != nil {
		t.Fatal(err)
	}
	want := locales.In("ja").PairingNeedsApp("AnyTLS")
	for what, err := range map[string]error{"the address of a server": s.AddAnyTLSHost(AnyTLSHost{Server: server}), "a pairing link": s.AddHostFromPairing(link, "")} {
		if err == nil || err.Error() != want {
			t.Errorf("%s says %v, want %q", what, err, want)
		}
	}
}
