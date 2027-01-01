//go:build !js

package session

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSessionIsToldWhereToBuild(t *testing.T) {
	am, _ := newTestManager(t)
	var cfg protocol.DaemonConfig
	am.SetLimitConfig(func() protocol.DaemonConfig { return cfg })
	for _, on := range []bool{false, true} {
		cfg.Placement.BuildsElsewhere = on
		snap, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", SystemPrompt: "Be brief."}})
		if err != nil {
			t.Fatal(err)
		}
		brief, err := am.Brief(snap.ID)
		if err != nil {
			t.Fatal(err)
		}
		prompt := brief.Instructions
		if !strings.Contains(prompt, "Be brief.") || strings.Contains(prompt, "kaji sandbox run") != on {
			t.Errorf("builds elsewhere %v: the system prompt is %q", on, prompt)
		}
	}
}
