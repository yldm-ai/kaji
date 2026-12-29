//go:build !js

package modals

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestContextWindowSpeaksTheLanguageOfTheApp opens the details of a session's context in Japanese.
func TestContextWindowSpeaksTheLanguageOfTheApp(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true, DaemonURL: "ws://127.0.0.1:1/ws"})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "s", Usage: &protocol.SessionUsage{ContextWindowUsed: 12000, ContextWindowMaxTokens: 200000}}})
		s.SelectedSessionID.Set("s")
		return contextWindowDetailsDialog(cx, s)
	}, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "ja"}))
	app.Post(func() { s.ContextWindowOpen.Set(true) })
	app.Settle()
	app.Screenshot("words/context")
	if !app.Exists("id:context-window-dialog >> text:/ トークン$/") {
		t.Error("the count has no unit in Japanese")
	}
}
