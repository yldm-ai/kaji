//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestProviderFallbackCallout(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Providers.Set([]protocol.ProviderSnapshotEntry{
			{Provider: "codex", Label: "Codex", Status: protocol.ProviderStatusReady, Enabled: true},
			{Provider: "claude", Label: "Claude Code", Status: protocol.ProviderStatusReady, Enabled: true},
		})
		s.Sessions.Set([]protocol.SessionSnapshot{{
			ID:       "se-1",
			Provider: "claude",
			Labels: map[string]string{
				protocol.LabelProviderFallbackFrom:  "codex",
				protocol.LabelProviderFallbackModel: "gpt-5",
				protocol.LabelProviderFallbackError: "exceeded retry limit, last status: 429 Too Many Requests",
			},
		}})
		s.SelectedSessionID.Set("se-1")
		return core.View{Children: []core.Node{providerFallbackCallout(cx, s)}}
	}, nsgotest.Size(760, 140), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}), nsgotest.Storage(map[string]string{"kaji.language": `{"version":1,"value":"en"}`}))
	app.Settle()

	app.WaitFor("id:provider-fallback-callout >> text:/Codex · gpt-5.*Claude Code/", 3*time.Second)
	app.WaitFor("id:provider-fallback-callout >> text:/429 Too Many Requests/", 3*time.Second)
	app.Find("id:provider-fallback-restore")
	app.Find("id:provider-fallback-dismiss")

	// Clearing the labels hides the callout.
	app.Post(func() {
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", Provider: "claude"}})
	})
	app.Settle()
	if app.Exists("id:provider-fallback-callout") {
		t.Fatal("callout remained visible after labels cleared")
	}
}
