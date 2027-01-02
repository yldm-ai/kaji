//go:build !js

package session

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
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

// A session that is older than the setting hears of it with its next prompt, once, and its system prompt stays, as another one would end the agent's process.
func TestOlderSessionIsToldWhereToBuild(t *testing.T) {
	p := &recordingProvider{id: "alpha"}
	mgr, _ := newRewindTestManager(t, p)
	var on atomic.Bool
	mgr.SetLimitConfig(func() protocol.DaemonConfig {
		return protocol.DaemonConfig{Placement: protocol.PlacementConfig{BuildsElsewhere: on.Load()}}
	})
	create := func() string {
		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha"}})
		if err != nil {
			t.Fatal(err)
		}
		return ag.ID
	}
	turn := func(id, text string) providers.TurnRequest {
		runToEnd(t, mgr, id, text)
		return p.lastTurn()
	}

	older := create()
	before := turn(older, "start")
	if before.Prompt != "start" {
		t.Fatalf("without the setting the prompt is %q", before.Prompt)
	}
	on.Store(true)
	if got := turn(older, "/status").Prompt; got != "/status" {
		t.Fatalf("a command of the agent became %q", got)
	}
	told := turn(older, "go on")
	if !strings.HasPrefix(told.Prompt, buildsElsewhere) || !strings.HasSuffix(told.Prompt, "go on") {
		t.Fatalf("prompt = %q", told.Prompt)
	}
	if told.SystemPrompt != before.SystemPrompt {
		t.Errorf("the system prompt changed to %q", told.SystemPrompt)
	}
	if got := turn(older, "and now").Prompt; got != "and now" {
		t.Errorf("told twice: %q", got)
	}
	// A new one has it in its system prompt.
	if got := turn(create(), "start"); got.Prompt != "start" || !strings.Contains(got.SystemPrompt, buildsElsewhere) {
		t.Errorf("a new session: prompt %q, system prompt %q", got.Prompt, got.SystemPrompt)
	}
}
