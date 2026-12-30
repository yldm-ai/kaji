//go:build !js

package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAsksWithoutAConnectionSaySo saves, removes and tries secrets and MCP servers while the host is away.
func TestAsksWithoutAConnectionSaySo(t *testing.T) {
	server := protocol.SharedMcpServer{Name: "docs", Config: protocol.McpServerConfig{Type: "http", URL: "https://docs.example/mcp"}}
	for name, ask := range map[string]func(*AppState){
		"save a secret":   func(s *AppState) { s.SaveSecret(protocol.SecretSetRequest{Name: "TOKEN"}, func() {}) },
		"delete a secret": func(s *AppState) { s.DeleteSecret("daemon", "", "TOKEN", func() {}) },
		"save a server":   func(s *AppState) { s.SaveMcpServer(server, func() {}) },
		"add a server": func(s *AppState) {
			if err := s.AddMcpServer(server, McpDraft{Target: server.Config.URL}, McpSetup{}, nil, func(protocol.SharedMcpServer) {}); err != nil {
				t.Error(err)
			}
		},
		"delete a server": func(s *AppState) { s.DeleteMcpServer(server, func() {}) },
		"sign out":        func(s *AppState) { s.SignOutMcpServer(server, func() {}) },
	} {
		t.Run(name, func(t *testing.T) {
			app, s := startAway(t)
			app.Post(func() { ask(s) })
			app.Settle()
			if !app.Exists("text:" + locales.DaemonNotConnected(s.Scope)) {
				t.Error("nothing says that the host is away")
			}
		})
	}
	// A row of the list waits for the outcome of these.
	for name, ask := range map[string]func(*AppState, func(McpOutcome)){
		"try a server": func(s *AppState, done func(McpOutcome)) { s.TestMcpServer(server, done) },
		"sign in":      func(s *AppState, done func(McpOutcome)) { s.SignInMcpServer(server, done) },
	} {
		t.Run(name, func(t *testing.T) {
			app, s := startAway(t)
			var got []McpOutcome
			app.Post(func() { ask(s, func(o McpOutcome) { got = append(got, o) }) })
			app.Settle()
			if len(got) != 1 || got[0].OK || got[0].Text != locales.DaemonNotConnected(s.Scope) {
				t.Errorf("the outcome is %+v", got)
			}
		})
	}
}

func startAway(t *testing.T) (*nsgotest.App, *AppState) {
	t.Helper()
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return ui.Toasts{Toaster: s.Toasts}
	}, nsgotest.Size(600, 400), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Storage(map[string]string{}), nsgotest.Secrets(map[string]string{}))
	app.Settle()
	app.Post(s.Toasts.DismissAll)
	app.Settle()
	return app, s
}
