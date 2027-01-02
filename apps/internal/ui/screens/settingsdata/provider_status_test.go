package settingsdata

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAnInstalledAgentWithoutAnAccountIsNotCalledMissing reads what the row of a provider says.
func TestAnInstalledAgentWithoutAnAccountIsNotCalledMissing(t *testing.T) {
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		unavailable := protocol.ProviderSnapshotEntry{Provider: "claude", Status: protocol.ProviderStatusUnavailable}
		signedOut := unavailable
		signedOut.SignedOut = true
		if got := ProviderStatusBadge(cx, signedOut); got != locales.ProviderSignedOut(cx) {
			t.Errorf("signed out: %q", got)
		}
		if got := ProviderStatusBadge(cx, unavailable); got != locales.SettingsProviderUnavailable(cx) {
			t.Errorf("missing: %q", got)
		}
		return core.View{}
	})
}
