//go:build !js

package mcp

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// An agent that passes the mode named default means the provider's default. Only supervised asks, and neither gives a client or a subagent more than it may have.
func TestToolsTakeTheModeDefaultForTheProvidersOwn(t *testing.T) {
	cfg := protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{"demo": {DefaultModeID: protocol.SessionModeFullAccess}}}
	srv, mgr, _ := newTestServer(t, cfg)
	mgr.SetProviders(providers.NewRegistry(cfg))
	full := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientFull))
	supervised := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientSupervised))
	dir := t.TempDir()
	for _, c := range []struct{ mode, full, supervised string }{
		{"", "full-access", "default"},
		{"default", "full-access", "default"},
		{"supervised", "default", "default"},
		{"plan", "plan", "plan"},
	} {
		var a, b struct {
			SessionID string `json:"sessionId"`
		}
		args := map[string]any{"provider": "demo", "cwd": dir, "modeId": c.mode}
		call(t, full, "create_session", args, &a)
		call(t, supervised, "create_session", args, &b)
		for id, want := range map[string]string{a.SessionID: c.full, b.SessionID: c.supervised} {
			if snap, ok := mgr.Get(id); !ok || snap.Mode != want {
				t.Errorf("create_session in %q starts in %q, want %q", c.mode, snap.Mode, want)
			}
		}
	}
	asking, err := mgr.Create(protocol.CreateSessionRequest{Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeDefault}})
	if err != nil {
		t.Fatal(err)
	}
	var child struct {
		SessionID string `json:"sessionId"`
	}
	call(t, connect(t, srv, asking.ID), "create_session", map[string]any{"provider": "demo", "cwd": dir, "modeId": "default"}, &child)
	if snap, _ := mgr.Get(child.SessionID); snap.Mode != protocol.SessionModeDefault {
		t.Errorf("the child of a session that asks starts in %q", snap.Mode)
	}
	// The mode of a session that exists is changed by its own name.
	var changed struct {
		NewMode string `json:"newMode"`
	}
	for _, mode := range []string{"default", "supervised"} {
		call(t, full, "set_session_mode", map[string]any{"sessionId": asking.ID, "modeId": mode}, &changed)
		if changed.NewMode != protocol.SessionModeDefault {
			t.Errorf("set_session_mode %q gives %q", mode, changed.NewMode)
		}
	}
}
