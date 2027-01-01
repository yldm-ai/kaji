//go:build !js

package server

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A command line or an app from before ChosenModes sends the mode that asks for every session, and nobody would answer what an unattended one asks.
func TestOldClientsLeaveTheModeToTheProvider(t *testing.T) {
	marked := &protocol.ClientCapabilities{ChosenModes: true}
	for _, tc := range []struct {
		name          string
		hello         protocol.Envelope
		mode, profile string
		want          string
	}{
		{"old command line", protocol.Envelope{ClientType: protocol.ClientCLI, Capabilities: &protocol.ClientCapabilities{BinaryTerminal: true}}, "default", "", ""},
		{"old command line without capabilities", protocol.Envelope{ClientType: protocol.ClientCLI}, "default", "", ""},
		{"old command line with a mode", protocol.Envelope{ClientType: protocol.ClientCLI}, "plan", "", "plan"},
		{"old command line beside a profile", protocol.Envelope{ClientType: protocol.ClientCLI}, "default", "reviewer", "default"},
		{"command line", protocol.Envelope{ClientType: protocol.ClientCLI, Capabilities: marked}, "default", "", "default"},
		{"old app", protocol.Envelope{ClientType: protocol.ClientDesktop}, "default", "", ""},
		{"old app with a mode", protocol.Envelope{ClientType: protocol.ClientDesktop}, "plan", "", "plan"},
		{"app", protocol.Envelope{ClientType: protocol.ClientDesktop, Capabilities: marked}, "default", "", "default"},
		{"old daemon", protocol.Envelope{ClientType: protocol.ClientCLI, ClientInfo: &protocol.HelloClientInfo{Name: "Kaji host link"}}, "default", "", "default"},
	} {
		c := &wsClient{}
		c.applyAdmission(ownerAdmission(), tc.hello)
		cfg := protocol.SessionConfig{Mode: tc.mode, ProfileID: tc.profile}
		c.dropUnchosenMode(&cfg)
		if cfg.Mode != tc.want {
			t.Errorf("%s: mode %q, want %q", tc.name, cfg.Mode, tc.want)
		}
		if cfg.ModeDropped != (tc.mode != tc.want) {
			t.Errorf("%s: dropped = %v", tc.name, cfg.ModeDropped)
		}
		c.dropUnchosenMode(nil)
	}
}
