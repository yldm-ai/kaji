package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func newSessionChangeTest(t *testing.T) (*AppState, *promptDaemon, *postQueue) {
	t.Helper()
	s, d, q := newPromptTestState(t)
	s.Providers.Set([]protocol.ProviderSnapshotEntry{
		{Provider: "claude", Label: "Claude Code", Enabled: true, Status: protocol.ProviderStatusReady, Models: []protocol.AgentModelDefinition{{ID: "opus"}, {ID: "haiku"}}, Modes: []protocol.SessionMode{{ID: "default", Label: "Ask"}, {ID: "plan", Label: "Plan"}}},
		{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusReady},
		{Provider: "gemini", Label: "Gemini", Enabled: true},
	})
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", WorkspaceID: "ws-1", Provider: "claude", Model: "opus", Mode: "default"}, {ID: "se-2", WorkspaceID: "ws-1", Provider: "claude", Mode: "default"}})
	s.showSession("se-1")
	return s, d, q
}

func TestARefusedModelGoesBackAndSaysSo(t *testing.T) {
	s, d, q := newSessionChangeTest(t)
	said := countToasts(s)
	s.SelectComposerModel("haiku")
	var req protocol.UpdateSessionRequest
	sm := d.request(t, protocol.MsgUpdateSessionReq, &req)
	// A choice made while the first one is on its way is another one, and stays.
	s.ComposerMode.Set("plan")
	d.answer(sm, protocol.SessionSnapshot{}, "permission denied")
	q.drainUntil(t, "the refusal", func() bool { return said() == 1 })
	if s.ComposerModel.GetUntracked() != "opus" || s.ComposerMode.GetUntracked() != "plan" {
		t.Errorf("the composer is on %s in %s", s.ComposerModel.GetUntracked(), s.ComposerMode.GetUntracked())
	}
}

func TestHandoffSaysItOnceItHappened(t *testing.T) {
	s, d, q := newSessionChangeTest(t)
	said := countToasts(s)
	for _, name := range []string{"/handoff typo", "/handoff gemini", "/mode typo"} {
		s.ComposerDraft.Set("")
		before := said()
		if !s.handleSlashCommand(name) {
			t.Fatalf("%s went to the agent as a message", name)
		}
		if s.ComposerDraft.GetUntracked() != name || said() == before {
			t.Errorf("%s: draft %q, %d messages", name, s.ComposerDraft.GetUntracked(), said()-before)
		}
	}
	if s.ComposerProvider.GetUntracked() != "claude" || s.ComposerMode.GetUntracked() != "default" {
		t.Fatalf("a typing error moved the composer to %s in %s", s.ComposerProvider.GetUntracked(), s.ComposerMode.GetUntracked())
	}

	before := said()
	s.handleSlashCommand("/handoff Codex")
	var req protocol.UpdateSessionRequest
	sm := d.request(t, protocol.MsgUpdateSessionReq, &req)
	if req.Provider != "codex" || said() != before {
		t.Fatalf("asked for %+v with %d messages before the answer", req, said()-before)
	}
	d.answer(sm, protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1", Provider: "codex"}, "")
	q.drainUntil(t, "the handoff", func() bool { return said() > before })
	if s.ComposerProvider.GetUntracked() != "codex" {
		t.Errorf("the composer stays on %s", s.ComposerProvider.GetUntracked())
	}

	s.showSession("se-2")
	s.handleSlashCommand("/mode Plan")
	if d.request(t, protocol.MsgUpdateSessionReq, &req); req.SessionID != "se-2" || req.Mode != "plan" {
		t.Errorf("asked for %+v", req)
	}
}
